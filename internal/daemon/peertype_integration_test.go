//go:build integration

package daemon

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

// A say to a claude runner that is mid-turn is not typed: Claude Code would park the line in its own queued-message
// box, unread, and the sender was told `terminal`. It is queued for the PreToolUse hook, nothing is written to the
// terminal, and no retry is held to type it later.
func TestAMidTurnSayToClaudeIsLeftForTheHooks(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, _, f := peerPair(t, d)
	t.Cleanup(func() { d.pending.stopAll() })
	if err := d.st.SawHook(target.ID, store.HookTool); err != nil {
		t.Fatal(err)
	}
	target, _ = d.st.Get(target.ID)
	d.act.set(target.ID, ActivityTool, "Bash")

	typed, id, err := d.deliverPeerWhenID(target, "room-e/doer", "stop now", "", false)
	if err != nil || typed || id == "" {
		t.Fatalf("typed %v id %q err %v, want queued", typed, id, err)
	}
	if got := f.written(); strings.Contains(got, "stop now") {
		t.Fatalf("typed into a mid-turn claude: %q", got)
	}
	if a := d.act.get(target.ID); a != nil && a.HeldCount != 0 {
		t.Fatalf("a retry is held to type it later: %+v", a)
	}
	msgs, err := d.takeMessages(target.ID, "permission")
	if err != nil || len(msgs) != 1 || msgs[0].Text != "stop now" {
		t.Fatalf("the PreToolUse hook carried %+v, err %v", msgs, err)
	}
}

// typedRunner is a supervised runner with a terminal that records what was
// written to it. A real pseudo terminal would make this a test of ConPTY.
func typedRunner(t *testing.T, d *Daemon, taskID string) (*runner, *fakePTY) {
	t.Helper()
	f := newFakePTY()
	r := &runner{
		taskID:   taskID,
		pty:      f,
		started:  time.Now(),
		buf:      newRing(1<<16, 80),
		watchers: map[chan []byte]struct{}{},
		done:     make(chan struct{}),
	}
	d.sup.add(r)
	t.Cleanup(func() { _ = f.Close() })
	return r, f
}

// A card with a terminal, ready to be told something.
func peerPair(t *testing.T, d *Daemon) (*store.Task, *runner, *fakePTY) {
	t.Helper()
	target := cardFor(t, d, "listener")
	r, f := typedRunner(t, d, target.ID)
	fresh, err := d.st.Get(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	return fresh, r, f
}

// NOBODY AT THE KEYBOARD, which is the case this feature exists for: an agent
// talking to an agent while the operator is asleep. Typed AND submitted,
// because a message that does not submit does nothing.
func TestAPeerMessageIsTypedAndSentWhenNobodyIsTyping(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, _, f := peerPair(t, d)

	typed, how := d.tellByTyping(target, "room-e/builder", "the migration is ready", "", false)
	if !typed {
		t.Fatal("queued it when the terminal was free")
	}
	got := f.written()
	if !strings.Contains(got, "the migration is ready") {
		t.Fatalf("the message never reached the terminal: %q", got)
	}
	if !strings.Contains(got, "room-e/builder") {
		t.Fatalf("nothing said who it was from, so it reads as the operator: %q", got)
	}
	if !strings.Contains(got, "\r") {
		t.Fatalf("never pressed Enter, so it sits in the prompt doing nothing: %q", got)
	}
	if !strings.Contains(how, "sent") {
		t.Fatalf("the answer does not say it was sent: %q", how)
	}
}

// THE CASE THE OLD REFUSAL PROTECTED, and it stays protected. There is no way
// to insert into a line somebody is halfway through without wrecking it.
func TestAPeerMessageIsNeverTypedIntoAPartWrittenLine(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	r.noteOperatorTyped([]byte("git comm"))

	typed, _ := d.tellByTyping(target, "room-e/builder", "stop what you are doing", "", false)
	if typed {
		t.Fatalf("typed into a half written command: %q", f.written())
	}
	if strings.Contains(f.written(), "stop what you are doing") {
		t.Fatalf("wrote it anyway: %q", f.written())
	}
	// And nothing at all reached the terminal, so the operator's part written
	// line was neither added to nor submitted. A single carriage return here
	// would be an Enter pressed under his hands.
	if f.written() != "" {
		t.Fatalf("wrote into a part written line: %q", f.written())
	}
}

// THE BANNER CAN NEVER PRESS ENTER. It is written into the operator's prompt,
// so a carriage return in it submits whatever he had already typed. That is
// what split his line: the banner used to open and close with `\r\n`.
func TestThePeerBannerNeverSubmitsALine(t *testing.T) {
	t.Parallel()
	if strings.ContainsAny(peerBanner("room-e/builder"), "\r\n") {
		t.Fatalf("the banner carries a line ending, so it can submit the operator's line: %q",
			peerBanner("room-e/builder"))
	}
}

// THE BUG THE OPERATOR HIT, end to end through the peer bus. They were composing a line
// in a supervised session when a peer `atrium_say` arrived. It must not reach
// the pty at all, and it must fall to the queue so nothing is lost.
func TestAPeerTellWhileTypingQueuesAndLeavesThePtyAlone(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	peerCard(t, d, "sender")
	target, r, f := peerPair(t, d) // wire name "listener", with a fakePTY

	// A part written line, the moment the peer message lands.
	r.noteOperatorTyped([]byte("make peer message a bit"))

	out, code := tell(t, d, "sender", "listener", "make progress on the redo")
	if code != http.StatusOK {
		t.Fatalf("the peer bus answered %d: %v", code, out)
	}
	if f.written() != "" {
		t.Fatalf("a peer message reached the terminal while the operator was typing: %q", f.written())
	}
	if out["queued"] != true {
		t.Fatalf("the message was not queued for later delivery: %v", out)
	}
	pending, err := d.st.PendingMessages(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("the deferred message was not queued: %d pending", len(pending))
	}
	if !strings.Contains(pending[0].FromPeer, "sender") {
		t.Fatalf("the queued message lost its sender: %q", pending[0].FromPeer)
	}
}

// THE RELAY PATH IS PEER TEXT TOO. A message posted with a `from`, as the hub's
// atrium_say queues one, must not type into a line the operator is composing any
// more than the bus may. Same guard, same fallback to the queue.
func TestARelayPeerMessageWhileTypingQueuesAndLeavesThePtyAlone(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	r.noteOperatorTyped([]byte("git comm"))

	if code := message(t, d, target.ID, map[string]string{
		"text": "look at the redo", "from": "expose-board-redo",
	}); code != http.StatusOK {
		t.Fatalf("the relay message answered %d", code)
	}
	if f.written() != "" {
		t.Fatalf("a relay peer message typed into a part written line: %q", f.written())
	}
	pending, err := d.st.PendingMessages(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("the deferred relay message was not queued: %d pending", len(pending))
	}
	if pending[0].FromHuman() || !strings.Contains(pending[0].FromPeer, "expose-board-redo") {
		t.Fatalf("the queued relay message lost its peer sender: from %q", pending[0].FromPeer)
	}
}

// And into a clear terminal the relay path still types, so the guard is a defer
// and not a refusal.
func TestARelayPeerMessageTypesIntoAFreeTerminal(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, _, f := peerPair(t, d)

	if code := message(t, d, target.ID, map[string]string{
		"text": "the build is green", "from": "ci-green",
	}); code != http.StatusOK {
		t.Fatalf("the relay message answered %d", code)
	}
	if !strings.Contains(f.written(), "the build is green") {
		t.Fatalf("a relay peer message never reached a free terminal: %q", f.written())
	}
	if !strings.Contains(f.written(), "ci-green") {
		t.Fatalf("the banner did not name the sender: %q", f.written())
	}
	pending, err := d.st.PendingMessages(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("a typed relay message was also queued: %d pending", len(pending))
	}
}

// And the line ending releases it. Submitting or abandoning a line both end
// it, which is what makes the deferral temporary rather than a session that
// can never be told anything again.
func TestSubmittingTheLineMakesTheTerminalAvailableAgain(t *testing.T) {
	t.Parallel()
	for _, end := range []struct {
		name string
		key  []byte
	}{
		{"enter", []byte("\r")},
		{"control-c", []byte{0x03}},
		{"control-u", []byte{0x15}},
	} {
		t.Run(end.name, func(t *testing.T) {
			d := testDaemon(t)
			target, r, _ := peerPair(t, d)
			r.noteOperatorTyped([]byte("git comm"))
			if r.howBusy() != peerMidLine {
				t.Fatal("a part written line was not noticed")
			}
			r.noteOperatorTyped(end.key)
			if r.howBusy() == peerMidLine {
				t.Fatalf("%s did not end the line", end.name)
			}
			_ = target
		})
	}
}

// OPERATOR JUST TYPED, EMPTY LINE. The line ended a moment ago, so the gate is
// closed on the idle rule alone, and the message is DEFERRED rather than typed.
//
// This replaces the old "type it but do not press Enter" behaviour. Leaving
// unsent peer text sitting in the operator's prompt is exactly what the operator
// wanted gone, so an operator who is clearly at the keyboard now gets nothing
// dropped into their line: the message waits and is retried once the line is
// empty and the keyboard has been quiet for peerGateIdle.
func TestAPeerMessageIsNotTypedWhileTheOperatorIsActive(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	// A line finished this instant. Nothing is part written, but the keyboard
	// was touched inside peerGateIdle, so the gate stays shut.
	r.noteOperatorTyped([]byte("ls\r"))

	typed, _ := d.tellByTyping(target, "room-e/builder", "have a look at this", "", false)
	if typed {
		t.Fatalf("typed into a terminal the operator just touched: %q", f.written())
	}
	if f.written() != "" {
		t.Fatalf("left text in the prompt while the operator was active: %q", f.written())
	}
}

// AND ONCE THE KEYBOARD GOES QUIET the same empty line takes the message. The
// gate is the idle rule plus the empty line, so a finished line past
// peerGateIdle is open.
func TestAPeerMessageIsTypedOnceTheOperatorGoesQuiet(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	r.noteOperatorTyped([]byte("ls\r"))
	// Wind the last keystroke back past the idle gate, line still empty.
	r.typeMu.Lock()
	r.lastTyped = time.Now().Add(-peerGateIdle - time.Second)
	r.typeMu.Unlock()

	typed, how := d.tellByTyping(target, "room-e/builder", "have a look at this", "", false)
	if !typed {
		t.Fatalf("refused an empty, idle line: %q", f.written())
	}
	got := f.written()
	if !strings.Contains(got, "have a look at this") {
		t.Fatalf("the message never reached the terminal: %q", got)
	}
	if !strings.HasSuffix(got, "\r") {
		t.Fatalf("did not submit into an open gate: %q", got)
	}
	if !strings.Contains(how, "sent") {
		t.Fatalf("the answer does not say it was sent: %q", how)
	}
}

// A card can refuse on its own account. A lent card is the case: the guest
// holds that terminal and was handed exactly one session.
func TestACardCanRefusePeerTyping(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, _, f := peerPair(t, d)
	if err := d.st.SetPeerTyping(target.ID, false); err != nil {
		t.Fatal(err)
	}
	off, err := d.st.Get(target.ID)
	if err != nil {
		t.Fatal(err)
	}

	if typed, _ := d.tellByTyping(off, "room-e/builder", "anything", "", false); typed {
		t.Fatalf("typed into a card that refuses it: %q", f.written())
	}
}

// A card with no terminal atrium owns cannot be typed into at all, and that is
// the ordinary case for a window mode runner rather than an error.
func TestACardWithNoTerminalFallsBackToTheQueue(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target := cardFor(t, d, "elsewhere")
	if typed, _ := d.tellByTyping(target, "room-e/builder", "anything", "", false); typed {
		t.Fatal("claimed to type into a card with no runner")
	}
}

// ONLY THE OPERATOR'S KEYSTROKES COUNT. `Say` and this very feature also reach
// `Write`, and counting those would have atrium reading its own typing as the
// person being busy, so a second message would always defer behind the first.
func TestAtriumTypingDoesNotCountAsTheOperatorTyping(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	target, r, _ := peerPair(t, d)

	if typed, _ := d.tellByTyping(target, "room-e/builder", "first", "", false); !typed {
		t.Fatal("the first message did not go")
	}
	if r.howBusy() == peerMidLine {
		t.Fatal("atrium's own typing left the terminal looking mid-line")
	}
	if typed, how := d.tellByTyping(target, "room-e/builder", "second", "", false); !typed {
		t.Fatalf("the second message deferred behind the first: %q", how)
	}
}

// The window is what separates "watching" from "away", so it has to expire.
func TestTheTerminalIsFreeAgainOnceTheOperatorHasStopped(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	_, r, _ := peerPair(t, d)
	r.noteOperatorTyped([]byte("ls\r"))
	if r.howBusy() != peerWatching {
		t.Fatal("somebody who just typed is not being treated as present")
	}
	r.mu.Lock()
	r.lastTyped = time.Now().Add(-peerQuiet - time.Second)
	r.mu.Unlock()
	if r.howBusy() != peerFree {
		t.Fatal("the terminal never becomes free again")
	}
}
