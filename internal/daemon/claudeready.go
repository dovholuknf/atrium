package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

// Whether claude on this room can take a prompt: signed in, and past its first-run setup. A claude that is neither
// starts on a login or setup screen, swallows the first prompt and sits idle with nobody told.
//
// A room that passes is trusted for readyFor. One that fails is asked again on every launch and every capability
// tick, so the fix is noticed as soon as it is made. No credential is read into anything: only whether one exists.

// readyFor is how long a pass is trusted.
const readyFor = 10 * time.Minute

// claudeNotReady is why claude cannot take a prompt on this room, "" when it can. It runs the check at most once per
// readyFor while the room is ready.
func (d *Daemon) claudeNotReady(h *store.Harness) string {
	if d.readyFresh() {
		return ""
	}
	// Two checks at once contend for claude's credential store and one reads signed out while the room is signed in.
	d.login.checking.Lock()
	defer d.login.checking.Unlock()
	if d.readyFresh() {
		return ""
	}
	why := d.checkClaudeReady(h)
	if why == "" {
		d.login.mu.Lock()
		d.login.readyAt = time.Now()
		d.login.mu.Unlock()
	}
	return why
}

func (d *Daemon) readyFresh() bool {
	d.login.mu.Lock()
	defer d.login.mu.Unlock()
	return !d.login.readyAt.IsZero() && time.Since(d.login.readyAt) < readyFor
}

// checkClaudeReady runs the check now.
func (d *Daemon) checkClaudeReady(h *store.Harness) string {
	exe := h.Exe()
	state := ""
	if d.login.probe != nil {
		state = d.login.probe(exe)
	} else {
		state = d.signedInState(exe)
	}
	if state == "out" {
		return "runner " + h.ID + " is not signed in. run `" + exe +
			" auth login` as the user the room runs as, or paste a `claude setup-token` token into the room's settings on the board, " +
			"under Claude sign-in token (or store it in ~/.atrium/room-auth/env), then launch again"
	}
	if state == "in" && !d.claudeOnboarded() {
		return "runner " + h.ID + " has not finished its first-run setup. run `" + exe +
			"` once as the user the room runs as and finish the setup, then launch again"
	}
	return ""
}

// signedInState is in when a token is in the environment or the credentials file exists, else claude's own check.
func (d *Daemon) signedInState(exe string) string {
	for _, n := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		if os.Getenv(n) != "" {
			return "in"
		}
	}
	if d.roomAuthSignedIn() {
		return "in"
	}
	if p := d.credentialsFile(); p != "" {
		if _, err := os.Stat(p); err == nil {
			return "in"
		}
	}
	return d.claudeLoginState(exe)
}

// claudeOnboarded is whether claude's config says its first-run setup is done.
func (d *Daemon) claudeOnboarded() bool {
	if d.login.onboarded != nil {
		return d.login.onboarded()
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	cfg := ""
	if dir != "" {
		cfg = filepath.Join(dir, ".claude.json")
	} else if home, err := os.UserHomeDir(); err == nil {
		cfg = filepath.Join(home, ".claude.json")
	} else {
		return true
	}
	return onboardedAt(cfg)
}

// onboardedAt reads one config file. A missing file is unknown and counts as done: the daemon's home is not always
// the runner's, so only a file that is there and says otherwise refuses.
func onboardedAt(cfg string) bool {
	b, err := os.ReadFile(cfg)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil {
		return false
	}
	var c struct {
		Done bool `json:"hasCompletedOnboarding"`
	}
	return json.Unmarshal(b, &c) == nil && c.Done
}

// checkClaudeReadyOnTick is the capability timer's look at claude, for a room that has a claude row.
func (d *Daemon) checkClaudeReadyOnTick() {
	if h, err := d.st.Harness("claude"); err == nil && h != nil && claudeHarness(h) && strings.TrimSpace(h.Exe()) != "" {
		d.claudeNotReady(h)
	}
}
