//go:build integration

package daemon

import (
	"strings"
	"testing"
)

// A human message queued mid-turn is carried by a hook. When the turn's last Stop is flagged (an earlier Stop already
// blocked to relay a session's message) it takes nothing, so the typist has to type the message into the idle runner.
func TestAHumanMessageQueuedMidTurnIsTypedWhenAFlaggedStopEndsTheTurn(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, _, f := peerPair(t, d)
	t.Cleanup(func() { d.pending.stopAll() })
	d.act.set(target.ID, ActivityTool, "Bash")

	if out := sayViaMessage(t, d, "", target.ID, "we need more"); out["delivered"] != "queued" {
		t.Fatalf("not queued mid-turn: %v", out)
	}
	if got := flaggedStop(t, d, "listener"); got != "{}" {
		t.Fatalf("a flagged Stop answered %s", got)
	}
	d.pending.attempt(target.ID)
	if !strings.Contains(f.written(), "we need more") {
		t.Fatalf("the queued message was not typed once the turn ended: %q", f.written())
	}
	if n := len(pendingFrom(t, d, target.ID)); n != 0 {
		t.Fatalf("%d messages still queued", n)
	}
}
