package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	detachpkg "github.com/dovholuknf/atrium/internal/base/detach"
	"github.com/dovholuknf/atrium/internal/base/oslog"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dovholuknf/atrium/internal/base/rolebin"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/link/wire"
	"github.com/dovholuknf/atrium/internal/store"
)

// Restarting a room because its hub asked it to.
//
// The hub spawns NOTHING on this machine. It sends the instruction over the link
// and this is the whole of the room's part: park the other agents so nothing is
// interrupted mid-tool, spawn a detached restarter that outlives this process,
// and wind down the way ctrl-c does. The restarter waits for this room to
// release its ports, then starts `atrium room` again on the same database.
//
// A room started by hand and asked to restart therefore comes back, which is the
// difference from an upgrade: an upgrade relies on a supervisor to start the new
// binary, and a restart brings itself back because a hub asked and there may be
// no supervisor.

const (
	// roomRestartDelay is how long the detached restarter waits before touching
	// anything, long enough for this process to begin winding down.
	roomRestartDelay = 4 * time.Second
	// roomStopGrace bounds how long the restarter waits for this room's ports to
	// come free before it starts the new one. The stop first holds for work in
	// progress up to the daemon's StopGateGiveUp, then a wind-down gives every
	// runner ten seconds, a stuck one two more to die, and the listeners five.
	// A minute past the gate leaves room for that.
	roomStopGrace = daemon.StopGateGiveUp + 60*time.Second
	// restartLogName is the restarter's own record, kept beside the room's keys.
	// See restartLog.
	restartLogName = "restart.log"
	// roomParkWait is how long a busy agent gets to reach a stopping point.
	roomParkWait = 90 * time.Second
	// roomParkPoll is how often to ask whether they have settled.
	roomParkPoll = 2 * time.Second
)

// roomLaunch is everything that decides WHICH room `atrium room` becomes. The
// restarter has to pass all of it on. Leaving one out starts a different room:
// without --dir it reads the default key directory, which on a machine joined
// more than once holds some other room's name and hub.
type roomLaunch struct {
	dir, db, human, agent string
	isolated, upgrades    bool
	// root and name are the room's layout, which also gives it its card root. See roomlayout.go.
	root, name string
	// swapIn is a new build the restarter swaps in before it starts the room. See restartinto.go.
	swapIn string
}

// restartArgs is the command line the detached restarter runs.
func (l roomLaunch) restartArgs() []string {
	if l.swapIn != "" {
		return l.args("--restart-after", roomRestartDelay.String(),
			"--swap-in", l.swapIn, "--swap-pid", strconv.Itoa(os.Getpid()))
	}
	return l.args("--restart-after", roomRestartDelay.String())
}

// startArgs is the command line `atrium run` starts a room with: the same
// launch, with no wait, because there is no old room to wait for.
func (l roomLaunch) startArgs() []string { return l.args() }

func (l roomLaunch) args(extra ...string) []string {
	args := append([]string{"room"}, extra...)
	args = append(args,
		"--dir", l.dir,
		"--http", l.human, "--agent", l.agent)
	if strings.TrimSpace(l.db) != "" {
		args = append(args, "--db", l.db)
	}
	if l.isolated {
		args = append(args, "--isolated")
	}
	if l.upgrades {
		args = append(args, "--accept-upgrades")
	}
	if l.name != "" {
		args = append(args, "--root", l.root, "--name", l.name)
	}
	return args
}

// restartLog appends one line to restart.log in the room's key directory, and
// says it on the log as well.
//
// THE RESTARTER IS OTHERWISE SILENT. It is detached, so nobody is reading its
// output, and the process that spawned it is gone by the time it matters. A
// restart that dies on the way back leaves nothing behind unless it writes it
// somewhere itself, and this file is that somewhere. Best effort: failing to
// write it never stops a restart.
func restartLog(dir, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Printf("[atrium] %s", msg)
	f, err := os.OpenFile(filepath.Join(dir, restartLogName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  pid %d  %s\n", time.Now().Format(time.RFC3339), os.Getpid(), msg)
}

// roomRestarting is set once a restart is going ahead, and rides the link so the hub can say restarting and not gone.
var roomRestarting atomic.Bool

// onHubRestart is the room's OnRestart handler: park, schedule, wind down.
func onHubRestart(boardURL string, l roomLaunch, stop func()) func(wire.RestartAsk) {
	return func(ask wire.RestartAsk) {
		why := strings.TrimSpace(ask.Why)
		oslog.Event("room", "restart", os.Getpid(), why, "hub")
		if ask.PtyHost {
			restartLog(l.dir, "the hub asked this room to restart its pty host, for: %q", why)
			rep, err := restartPtyHost(boardURL, "", why, time.Duration(ask.WaitSeconds)*time.Second, ask.Immediate)
			if err != nil {
				restartLog(l.dir, "the pty host restart failed: %v", err)
				return
			}
			restartLog(l.dir, "pty host restarted: %d ended, %d of %d reopened, %d woken",
				rep.Ended, rep.Reopened, rep.Wanted, len(rep.Wrap.Woken))
			return
		}
		if why != "" {
			log.Printf("[atrium] the hub asked this room to restart, for: %s", why)
		} else {
			log.Printf("[atrium] the hub asked this room to restart")
		}

		wait := roomParkWait
		if ask.WaitSeconds > 0 {
			wait = time.Duration(ask.WaitSeconds) * time.Second
		}
		// GRACEFUL BY DEFAULT: the working cards are asked to wrap up and each gets a restart wake, then the
		// restart goes ahead whoever never answered, named in the log. Immediate keeps the old park and refuse.
		wrapped := false
		if !ask.Immediate {
			rep, err := wrapRoomAgents(boardURL, why, time.Duration(ask.WaitSeconds)*time.Second, l.dir)
			wrapped = err == nil
			if err != nil {
				restartLog(l.dir, "the wrap-up did not run (%v), parking the working cards instead", err)
			} else {
				restartLog(l.dir, "wrap-up done: %d asked, %d ready, %d idle, %d never answered %s, %d woken",
					len(rep.Asked), len(rep.Ready), len(rep.Idle), len(rep.Unanswered),
					strings.Join(rep.Unanswered, ", "), len(rep.Woken))
			}
		} else {
			restartLog(l.dir, "immediate restart asked, no wrap-up")
		}
		if !wrapped {
			busy := parkRoomAgents(boardURL, why, wait)
			if len(busy) > 0 && !ask.Force {
				restartLog(l.dir, "NOT restarting: still working: %s. pass force to interrupt them",
					strings.Join(busy, ", "))
				return
			}
		}

		if err := scheduleRoomRestart(l, serviceRestart); err != nil {
			restartLog(l.dir, "could not schedule the restart: %v", err)
			return
		}
		roomRestarting.Store(true)
		log.Printf("[atrium] restart scheduled in %s, winding this room down", roomRestartDelay)
		stop()
	}
}

// serviceRestart is set when the SCM started this room, and marks its exit as a restart. Nil everywhere else.
var serviceRestart func()

// serviceRestartExit is the code a service room exits with to be restarted: the recovery action set at install
// restarts a non-zero exit, and a respawn the SCM does not know would fight the next `net start` for the ports.
const serviceRestartExit = 1

// scheduleRoomRestart brings the room back after it winds down: through the SCM when viaSCM is set, else through
// a detached restarter.
func scheduleRoomRestart(l roomLaunch, viaSCM func()) error {
	if viaSCM != nil {
		viaSCM()
		restartLog(l.dir, "running as a service: exiting %d so the service manager restarts this room", serviceRestartExit)
		return nil
	}
	return spawnRoomRestart(l)
}

// serviceExitCode is what a service room reports to the SCM: a clean exit asked as a restart becomes non-zero.
func serviceExitCode(code int, restart bool) int {
	if restart && code == 0 {
		return serviceRestartExit
	}
	return code
}

func spawnRoomRestart(l roomLaunch) error {
	self, err := rolebin.Executable()
	if err != nil {
		return err
	}
	args := l.restartArgs()
	p, err := startDetached(self, args, restarterLog(l.dir))
	if err != nil {
		return err
	}
	restartLog(l.dir, "spawned restarter pid %d: %s %s", p.Pid, self, strings.Join(args, " "))
	return p.Release()
}

// A stderr that is a file is handed on so a scripted room keeps one log, and a console or pipe is not: it dies or blocks.
// Nor is one another process holds: cmd's `>>` for a room started through WMI shares it for reading only.
func restarterLog(dir string) string {
	if out, ok := detachpkg.PathOf(os.Stderr); ok && canAppend(out) {
		return out
	}
	if out := filepath.Join(dir, restartLogName); canAppend(out) {
		return out
	}
	return ""
}

func canAppend(p string) bool {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// waitForRoomRestart is what `--restart-after` does: give the old room time to
// let go of its address, then return so startup can bind it. It reports whether
// the address came free inside the grace.
//
// A LISTEN, NOT A CONNECT. The question is whether this process can take the
// port, and the only honest test of that is trying to. Starting while the old
// one still holds it produces a second room that cannot bind and exits, which
// looks exactly like the restart having done nothing.
//
// BINDING THE PORT IS TAKEN AS PROOF THE OLD ROOM'S DATABASE IS GONE TOO. That
// coupling is real because the old room closes its store on the way down, in the
// daemon's shutdown before Run returns, and only then does the process exit and
// free this port. See internal/daemon/daemon.go shutdown, which closes the store
// explicitly so this is a guarantee rather than a side effect of process exit.
func waitForRoomRestart(after time.Duration, human string) bool {
	return waitForRoomPort(after, human, roomStopGrace)
}

func waitForRoomPort(after time.Duration, human string, grace time.Duration) bool {
	time.Sleep(after)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		ln, err := net.Listen("tcp", human)
		if err == nil {
			_ = ln.Close()
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

// ── parking the other agents ──────────────────────────────

// parkCard is one supervised session as the room's board reports it.
type parkCard struct {
	ID           string `json:"id"`
	DisplayTitle string `json:"display_title"`
	Status       string `json:"status"`
	Supervised   bool   `json:"supervised"`
	Idle         int    `json:"idle_seconds"`
	Activity     *struct {
		What string `json:"what"`
	} `json:"activity"`
}

// parkRoomAgents tells everything working on this room to stop, then waits for
// it, and returns whoever was still busy when the wait ran out.
//
// A compact port of the CLI control server's parkAgents, against this room's own
// loopback board. The rules are the same and the header there carries the
// reasoning: a session waiting on a human is safe, a session that said it was
// over is not working, and stale activity is not activity.
func parkRoomAgents(boardURL, why string, wait time.Duration) []string {
	busy := busyRoomAgents(boardURL)
	if len(busy) == 0 {
		return nil
	}
	for id := range busy {
		_ = tellRoomToPark(boardURL, id, why)
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		time.Sleep(roomParkPoll)
		busy = busyRoomAgents(boardURL)
		if len(busy) == 0 {
			return nil
		}
	}
	titles := make([]string, 0, len(busy))
	for _, title := range busy {
		titles = append(titles, title)
	}
	sort.Strings(titles)
	return titles
}

// busyRoomAgents maps card id to title for every supervised session that looks
// like it is working right now.
func busyRoomAgents(boardURL string) map[string]string {
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(boardURL + "/v1/tasks")
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var body struct {
		Tasks []parkCard `json:"tasks"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil
	}
	busy := map[string]string{}
	for _, t := range body.Tasks {
		what := ""
		if t.Activity != nil {
			what = t.Activity.What
		}
		// The room's one rule, which the deploy hold's wait also asks.
		if daemon.BusyCard(t.Supervised, t.Status, time.Duration(t.Idle)*time.Second, what) {
			busy[t.ID] = t.DisplayTitle
		}
	}
	return busy
}

// tellRoomToPark queues the stop-now message on a session, delivered as a block
// on its next tool call. Best effort: a session that cannot be told is one that
// gets interrupted, which is the situation without any of this.
func tellRoomToPark(boardURL, id, why string) error {
	text := "atrium is about to restart, so this terminal is going to close. " +
		"Stop at a safe point NOW: finish or abandon the edit you are in the middle of, " +
		"do not start anything new, and do not run another tool. " +
		"Your conversation is kept and you will be resumed."
	if why != "" {
		text += " The restart is for: " + why + "."
	}
	payload, _ := json.Marshal(map[string]string{"text": text})
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Post(boardURL+"/v1/tasks/"+id+"/message",
		"application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// wrapMargin is what the wrap-up call is given over the wait the room keeps.
const wrapMargin = time.Minute

// wrapCallLimit bounds the wrap-up call: the wait the room keeps, capped as the room caps it, plus a margin.
func wrapCallLimit(wait time.Duration) time.Duration {
	if max := store.MaxRestartWrapWaitS * time.Second; wait > max {
		wait = max
	}
	return wait + wrapMargin
}

// roomWrapWait reads the wait the room is configured with. When it cannot be read the longest the room allows is
// assumed, so the call is still bounded.
func roomWrapWait(boardURL string) time.Duration {
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(boardURL + "/v1/settings")
	if err == nil {
		defer res.Body.Close()
		var v struct {
			Secs int `json:"restart_wrap_wait_s"`
		}
		if res.StatusCode < 300 && json.NewDecoder(res.Body).Decode(&v) == nil && v.Secs > 0 {
			return time.Duration(v.Secs) * time.Second
		}
	}
	return store.MaxRestartWrapWaitS * time.Second
}

// wrapRoomAgents asks this room to wrap its working cards up and waits for the answer. A zero wait takes the
// room's own setting. The call is bounded by that wait, which the room keeps, plus a margin.
func wrapRoomAgents(boardURL, why string, wait time.Duration, dir string) (daemon.WrapReport, error) {
	var rep daemon.WrapReport
	q := url.Values{"why": {why}}
	if wait > 0 {
		q.Set("wait", strconv.Itoa(int(wait/time.Second)))
	} else {
		wait = roomWrapWait(boardURL)
	}
	limit := wrapCallLimit(wait)
	restartLog(dir, "asking the working cards to wrap up before the restart")
	client := &http.Client{Timeout: limit}
	res, err := client.Post(boardURL+"/v1/restart-wrap?"+q.Encode(), "application/json", nil)
	if err != nil {
		return rep, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return rep, fmt.Errorf("the room answered %s", res.Status)
	}
	return rep, json.NewDecoder(res.Body).Decode(&rep)
}
