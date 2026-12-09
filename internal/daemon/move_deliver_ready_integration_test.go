//go:build integration

package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testwait"
)

// A move's note is typed only after the runner's session hook, a dropped first Enter is pressed once more, and a note
// that still starts no turn is recorded as typed, not sent.
func TestAMoveNoteWaitsForTheRunnerAndRetriesADroppedEnter(t *testing.T) {
	for _, retryTakes := range []bool{true, false} {
		t.Run(map[bool]string{true: "retry takes", false: "retry dropped too"}[retryTakes], func(t *testing.T) {
			moveNoteCase(t, retryTakes)
		})
	}
}

func moveNoteCase(t *testing.T, retryTakes bool) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d := testDaemon(t)
	d.hk.keptTick, d.hk.keptSettle, d.hk.keptConfirm = 20*time.Millisecond, 50*time.Millisecond, 300*time.Millisecond
	target := cardFor(t, d, "moved")
	_, f := typedRunner(t, d, target.ID)
	t.Cleanup(func() { d.pending.stopAll() })

	mvOK(t, d, "deliver", map[string]any{"id": target.ID, "msg_id": "mv-1-note", "from": "atrium", "text": "MOVENOTE"})
	time.Sleep(5 * d.hk.keptTick) // wait: nothing may be typed before the session hook
	if got := f.written(); strings.Contains(got, "MOVENOTE") {
		t.Fatalf("typed before the runner was ready: %q", got)
	}

	d.WakeSawSession(target.ID, "")
	testwait.Poll(5*time.Second, func() bool { return strings.Count(f.written(), "\r") >= 2 })
	if got := f.written(); !strings.Contains(got, "MOVENOTE") || strings.Count(got, "\r") != 2 {
		t.Fatalf("want the note typed once and Enter pressed twice: %q", got)
	}
	if retryTakes {
		d.act.set(target.ID, "working", "")
	}
	var noted, notSent bool
	testwait.Poll(5*time.Second, func() bool {
		evs, _ := d.st.Events(target.ID, 20)
		for _, e := range evs {
			noted = noted || strings.Contains(string(e.Payload), "typed and sent")
			notSent = notSent || strings.Contains(string(e.Payload), "typed, not sent")
		}
		noted = noted || notSent
		return noted
	})
	if !noted || notSent == retryTakes {
		t.Fatalf("noted %v, typed not sent %v, with the retry taking %v", noted, notSent, retryTakes)
	}
}
