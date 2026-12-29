package daemon

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"github.com/dovholuknf/atrium/internal/daemon/screen"
	"github.com/dovholuknf/atrium/internal/runnersetup"
	"github.com/dovholuknf/atrium/internal/store"
)

// A session whose login time ran out. Claude Code answers every prompt with `Login reached its time limit · Please
// run /login` while it holds a stale token, even after the credentials file was refreshed, and the card looks idle.
// A new process reads the file afresh, so when the file is newer than the session the room restarts it and says
// again what was pending. When it is not newer only a person can log in, and the card says so.

// NoticeLoginExpired is the escalation for a card showing the line that no restart can fix.
const NoticeLoginExpired = "login-expired"

// notSignedInSay is what a launch is told on a room that has no claude login at all.
const notSignedInSay = "claude is not signed in for the account this room runs as. sign in as that account: run `claude` " +
	"and /login in a terminal opened as it, or paste a token from `claude setup-token` into the room's settings on the board, " +
	"under Claude sign-in token (or store it with scripts/room-auth.ps1), then launch again"

// loginRestartBy labels what the room says again after the restart.
const loginRestartBy = "login-restart"

type expiredMemo struct {
	out  int64
	line string
}

// expiredLogin returns the line of a rendered screen that says the session's login timed out, or "".
func expiredLogin(text string) string {
	for _, ln := range strings.Split(text, "\n") {
		low := strings.ToLower(stripGlyphPrefix(strings.TrimSpace(ln)))
		if strings.HasPrefix(low, "login reached its time limit") && strings.Contains(low, "please run /login") {
			return strings.TrimSpace(ln)
		}
	}
	return ""
}

// credentialsFile is the file claude keeps its login in.
func (d *Daemon) credentialsFile() string {
	if d.login.credsPath != "" {
		return d.login.credsPath
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".claude")
	}
	return filepath.ToSlash(filepath.Join(dir, ".credentials.json"))
}

// roomAuthSignedIn is whether the room-auth file the launch passes on holds a claude token. Only yes or no leaves here.
func (d *Daemon) roomAuthSignedIn() bool {
	home, err := d.login.home, error(nil)
	if home == "" {
		home, err = os.UserHomeDir()
	}
	return err == nil && runnersetup.RoomAuthEnv(home)["CLAUDE_CODE_OAUTH_TOKEN"] != ""
}

// claudeSignedOut is whether this machine plainly holds no claude login. Conservative: macOS keeps it in the
// keychain and a key in the environment is a login, so both read as signed in.
func (d *Daemon) claudeSignedOut() bool {
	if d.login.signedOut != nil {
		return d.login.signedOut()
	}
	if runtime.GOOS == "darwin" {
		return false
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "ANTHROPIC_") || strings.HasPrefix(kv, "CLAUDE_CODE_") {
			return false
		}
	}
	if d.roomAuthSignedIn() {
		return false
	}
	p := d.credentialsFile()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return os.IsNotExist(err)
}

// expiredLine is the timed-out line on the card's screen now, rendered once per distinct last-output stamp.
func (d *Daemon) expiredLine(id string, run *runner) string {
	if run == nil || run.buf == nil {
		return ""
	}
	stamp := run.lastOut.Load()
	d.login.mu.Lock()
	m, ok := d.login.expired[id]
	d.login.mu.Unlock()
	if ok && m.out == stamp {
		return m.line
	}
	cols, rows := run.buf.CurrentSize()
	sc := screen.NewScreenSized(cols, rows)
	sc.Apply(run.buf.Tail(screen.FrameTailBytes))
	m = expiredMemo{out: stamp, line: expiredLogin(screen.FrameText(sc))}
	d.login.mu.Lock()
	if d.login.expired == nil {
		d.login.expired = map[string]expiredMemo{}
	}
	d.login.expired[id] = m
	d.login.mu.Unlock()
	return m.line
}

// watchExpiredLogin is one pass over the claude runners, on the reaper's tick.
func (d *Daemon) watchExpiredLogin() {
	live := map[string]bool{}
	for _, run := range d.sup.all() {
		t, err := d.st.Get(run.taskID)
		if err != nil {
			continue
		}
		if h, err := d.st.Harness(t.Runner); err != nil || !api.IsClaudeHarness(h) {
			continue
		}
		live[run.taskID] = true
		line := d.expiredLine(run.taskID, run)
		if line == "" {
			continue
		}
		fresh := false
		if fi, err := os.Stat(d.credentialsFile()); err == nil && fi.ModTime().After(run.started) {
			fresh = true
		}
		d.login.mu.Lock()
		busy := d.login.restarting[run.taskID]
		if fresh && !busy {
			if d.login.restarting == nil {
				d.login.restarting = map[string]bool{}
			}
			d.login.restarting[run.taskID] = true
		}
		d.login.mu.Unlock()
		switch {
		case fresh && !busy:
			go d.restartForLogin(t, run.started)
		case !fresh:
			why := fmt.Sprintf("the login on this machine timed out (%q) and its credentials are not newer than the "+
				"session, so run /login here, then start the new context again", line)
			if d.Nctx.Expire(run.taskID, why) {
				log.Printf("[atrium] new context on %s ended, %s", run.taskID, why)
			}
		}
	}
	d.login.mu.Lock()
	for id := range d.login.expired {
		if !live[id] {
			delete(d.login.expired, id)
		}
	}
	d.login.mu.Unlock()
}

// restartForLogin starts the card's session again so it reads the fresh credentials, and says again what was
// pending: a new-context prompt the cycle asks for itself, and the last prompt that got only the login line.
func (d *Daemon) restartForLogin(t *store.Task, started time.Time) {
	defer func() {
		d.login.mu.Lock()
		delete(d.login.restarting, t.ID)
		d.login.mu.Unlock()
	}()
	pending := d.pendingPrompt(t, started)
	held := d.Nctx.Restarting(t.ID, true)
	restart := d.login.restart
	if restart == nil {
		restart = d.RestartRunner
	}
	log.Printf("[atrium] %s shows an expired login and the credentials are newer than its session, restarting it", t.ID)
	_, err := restart(t.ID)
	if held {
		d.Nctx.Restarting(t.ID, false)
	}
	if err != nil {
		log.Printf("[atrium] could not restart %s for its login: %v", t.ID, err)
		return
	}
	if pending != "" {
		if _, _, err := d.QueueWake(t.ID, pending, loginRestartBy); err != nil {
			log.Printf("[atrium] could not queue the prompt for %s again: %v", t.ID, err)
		}
	}
}

// pendingPrompt is the last prompt typed into the card after its last turn began, which only got the login line.
func (d *Daemon) pendingPrompt(t *store.Task, started time.Time) string {
	since := started
	for _, at := range []*time.Time{t.ToolHookSeenAt, t.StopHookSeenAt} {
		if at != nil && at.After(since) {
			since = *at
		}
	}
	evs, err := d.st.Events(t.ID, 50)
	if err != nil {
		return ""
	}
	for i := len(evs) - 1; i >= 0; i-- {
		e := evs[i]
		if e.Kind != store.EventPrompted || !e.At.After(since) {
			continue
		}
		var p struct {
			Text string `json:"text"`
			From string `json:"from"`
		}
		if json.Unmarshal(e.Payload, &p) != nil || p.Text == "" || p.From == loginRestartBy || p.From == cycle.NewContextBy {
			continue
		}
		return p.Text
	}
	return ""
}
