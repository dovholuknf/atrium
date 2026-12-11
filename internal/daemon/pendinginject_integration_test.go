//go:build integration

package daemon

import (
	"fmt"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"strings"
	"sync"
	"testing"
	"time"
)

// held reads the number of entries waiting for a card, under the lock.
func heldCount(pi *pendingInjector, taskID string) int {
	pi.mu.Lock()
	defer pi.mu.Unlock()
	if ht := pi.by[taskID]; ht != nil {
		return len(ht.entries)
	}
	return 0
}

func heldStep(pi *pendingInjector, taskID string) int {
	pi.mu.Lock()
	defer pi.mu.Unlock()
	if ht := pi.by[taskID]; ht != nil {
		return ht.step
	}
	return -1
}

// A deferred message is registered, raises the live board signal, and does not
// touch the terminal while the gate is shut.
func TestADeferredMessageIsHeldAndNotTyped(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	// The operator is mid-line, so the gate is shut.
	r.noteOperatorTyped([]byte("half a command"))

	m, err := d.st.QueueFromPeer(target.ID, "the migration is ready", "room-e/doer")
	if err != nil {
		t.Fatal(err)
	}
	d.deferPeerInjection(target.ID, m.ID, "room-e/doer", "the migration is ready", "", false)
	t.Cleanup(func() { d.pending.stopAll() })

	if got := heldCount(d.pending, target.ID); got != 1 {
		t.Fatalf("the message was not held for retry: %d entries", got)
	}
	a := d.act.get(target.ID)
	if a == nil || a.HeldPeer != "room-e/doer" {
		t.Fatalf("the held-message board signal is not set: %+v", a)
	}
	if f.written() != "" {
		t.Fatalf("typed into a mid-line terminal instead of holding: %q", f.written())
	}
}

// A retry into a still-shut gate types nothing, warns by widening the backoff,
// and keeps the message.
func TestARetryIntoAShutGateWidensTheBackoff(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	t.Cleanup(func() { d.pending.stopAll() })
	r.noteOperatorTyped([]byte("half a command"))

	m, _ := d.st.QueueFromPeer(target.ID, "look at the redo", "room-e/doer")
	d.deferPeerInjection(target.ID, m.ID, "room-e/doer", "look at the redo", "", false)
	if heldStep(d.pending, target.ID) != 0 {
		t.Fatalf("a fresh hold should start at the front of the backoff")
	}

	d.pending.attempt(target.ID)

	if f.written() != "" {
		t.Fatalf("a shut gate still typed into the terminal: %q", f.written())
	}
	if got := heldStep(d.pending, target.ID); got != 1 {
		t.Fatalf("a blocked retry did not widen the backoff: step %d", got)
	}
	if got := heldCount(d.pending, target.ID); got != 1 {
		t.Fatalf("a blocked retry dropped the message: %d entries", got)
	}
}

// A retry into an open gate types the message, submits it, marks it delivered
// so the hooks do not send it twice, and clears the hold.
func TestARetryIntoAnOpenGateLandsAndClears(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	// Emptied and quiet past the idle window: the gate is open.
	r.noteOperatorTyped([]byte("ls\r"))
	r.typeMu.Lock()
	r.lastTyped = time.Now().Add(-peerGateIdle - time.Second)
	r.typeMu.Unlock()

	m, _ := d.st.QueueFromPeer(target.ID, "the build is green", "ci-green")
	d.deferPeerInjection(target.ID, m.ID, "ci-green", "the build is green", "", false)

	d.pending.attempt(target.ID)

	got := f.written()
	if !strings.Contains(got, "the build is green") {
		t.Fatalf("the retry never reached the terminal: %q", got)
	}
	if !strings.HasSuffix(got, "\r") {
		t.Fatalf("the retry did not submit: %q", got)
	}
	if heldCount(d.pending, target.ID) != 0 {
		t.Fatal("the hold was not cleared after landing")
	}
	pending, err := d.st.PendingMessages(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("the landed message was not marked delivered: %d still pending", len(pending))
	}
	if a := d.act.get(target.ID); a != nil && a.HeldPeer != "" {
		t.Fatalf("the board signal still says a message is held: %+v", a)
	}
}

// A retry that fires while another is still typing must not type the same messages again. Typing takes
// sayThenEnter per message and marks each delivered after, so two attempts at once both found them pending.
func TestTwoRetriesAtOnceTypeEachMessageOnce(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	r.noteOperatorTyped([]byte("ls\r"))
	r.typeMu.Lock()
	r.lastTyped = time.Now().Add(-peerGateIdle - time.Second)
	r.typeMu.Unlock()

	words := []string{"ONEONE", "TWOTWO", "THREETHREE"}
	for _, w := range words {
		m, _ := d.st.QueueFromPeer(target.ID, w, "ci-green")
		d.deferPeerInjection(target.ID, m.ID, "ci-green", w, "", false)
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); d.pending.attempt(target.ID) }()
		time.Sleep(sayThenEnter / 2) // wait: overlaps the two attempts inside one say, the race under test
	}
	wg.Wait()
	got := f.written()
	for _, w := range words {
		if n := strings.Count(got, w); n != 1 {
			t.Fatalf("%s was typed %d times: %q", w, n, got)
		}
	}
}

// A message the hooks delivered another way is dropped on the next retry rather
// than typed on top.
func TestARetryDropsAMessageTheHooksAlreadyDelivered(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, f := peerPair(t, d)
	// Open gate, so the only thing that can stop a type is the reconcile.
	r.typeMu.Lock()
	r.lastTyped = time.Now().Add(-peerGateIdle - time.Second)
	r.line = typedLine{}
	r.typeMu.Unlock()

	m, _ := d.st.QueueFromPeer(target.ID, "handled already", "room-e/doer")
	d.deferPeerInjection(target.ID, m.ID, "room-e/doer", "handled already", "", false)
	// The Stop hook drains it before the retry fires.
	if err := d.st.MarkDelivered(target.ID, "stop", []string{m.ID}); err != nil {
		t.Fatal(err)
	}

	d.pending.attempt(target.ID)

	if f.written() != "" {
		t.Fatalf("typed a message the hooks had already delivered: %q", f.written())
	}
	if heldCount(d.pending, target.ID) != 0 {
		t.Fatal("the hold was not cleared after the hook delivered it")
	}
}

// The hooks draining the queue clears the held set and the board signal at
// once, rather than leaving the chip lit until the next backoff tick. The
// operator's own text, because a held peer message is left to the typist.
func TestHookDeliveryClearsTheHeldSignal(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, _ := peerPair(t, d)
	t.Cleanup(func() { d.pending.stopAll() })
	// The operator is mid-line, so the message is held on a widening backoff and
	// no retry will fire for a long time.
	r.noteOperatorTyped([]byte("half a command"))

	m, err := d.st.QueueMessage(target.ID, "handled by the hook")
	if err != nil {
		t.Fatal(err)
	}
	d.deferPeerInjection(target.ID, m.ID, "", "handled by the hook", "", false)

	if heldCount(d.pending, target.ID) != 1 {
		t.Fatal("the message was not held for retry")
	}
	if a := d.act.get(target.ID); a == nil || a.HeldPeer == "" {
		t.Fatalf("the held-message board signal is not set: %+v", a)
	}

	// The Stop hook drains the durable queue.
	if _, err := d.takeMessages(target.ID, "stop"); err != nil {
		t.Fatal(err)
	}

	if got := heldCount(d.pending, target.ID); got != 0 {
		t.Fatalf("the held set was not cleared when the hook drained the queue: %d entries", got)
	}
	if a := d.act.get(target.ID); a != nil && a.HeldPeer != "" {
		t.Fatalf("the board signal still says a message is held after delivery: %+v", a)
	}
}

// u-018: says the PreToolUse hook carried mid-turn must leave the card's mail badge, not read as still waiting.
func TestSaysCarriedByThePreToolUseHookClearTheMailBadge(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, _ := peerPair(t, d)
	t.Cleanup(func() { d.pending.stopAll() })
	r.noteOperatorTyped([]byte("half a thou"))
	for i := 0; i < 10; i++ {
		sayViaMessage(t, d, "room-e/orchestrator", target.ID, fmt.Sprintf("say %d", i))
	}
	d.act.set(target.ID, ActivityTool, "Bash")
	if a := d.act.get(target.ID); a == nil || a.HeldCount != 10 {
		t.Fatalf("the badge does not count the 10 waiting says: %+v", a)
	}

	_, auto, err := d.onPermRequest(PermissionRequest{
		Agent: target.WireName, TaskID: target.ID, Tool: "Bash", Command: "ls", Cwd: target.Worktree,
	})
	if err != nil {
		t.Fatal(err)
	}
	if auto == nil || !strings.Contains(auto.Reason, "say 9") {
		t.Fatalf("the PreToolUse hook did not carry the says: %+v", auto)
	}

	if a := d.act.get(target.ID); a != nil && (a.HeldPeer != "" || a.HeldCount != 0) {
		t.Fatalf("the badge still counts says the hook delivered: %+v", a)
	}
	if n, _ := d.st.UndeliveredCount(target.ID); n != 0 {
		t.Fatalf("%d says still read as undelivered after the hook carried them", n)
	}
}

// An operator keystroke re-arms the backoff to the front, so a message that had
// slid out to a long interval gets an early retry once he is back.
func TestAKeystrokeReArmsTheBackoff(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, r, _ := peerPair(t, d)
	t.Cleanup(func() { d.pending.stopAll() })
	r.noteOperatorTyped([]byte("half a command"))

	m, _ := d.st.QueueFromPeer(target.ID, "still waiting", "room-e/doer")
	d.deferPeerInjection(target.ID, m.ID, "room-e/doer", "still waiting", "", false)

	// Slide it out to a multi-hour interval.
	d.pending.mu.Lock()
	d.pending.by[target.ID].step = 6
	d.pending.mu.Unlock()

	// A keystroke on this terminal fires the reset through runner.onKey.
	r.noteOperatorTyped([]byte("x"))

	if got := heldStep(d.pending, target.ID); got != 0 {
		t.Fatalf("a keystroke did not re-arm the backoff to the front: step %d", got)
	}
}

// A card that refuses peer typing is not held at all: there is nothing to retry
// on screen, and the queue plus the hooks carry it.
func TestACardThatRefusesPeerTypingIsNotHeld(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	target, _, _ := peerPair(t, d)
	if err := d.st.SetPeerTyping(target.ID, false); err != nil {
		t.Fatal(err)
	}

	m, _ := d.st.QueueFromPeer(target.ID, "anything", "room-e/doer")
	d.deferPeerInjection(target.ID, m.ID, "room-e/doer", "anything", "", false)

	if heldCount(d.pending, target.ID) != 0 {
		t.Fatal("held a message for a card that refuses peer typing")
	}
	if a := d.act.get(target.ID); a != nil && a.HeldPeer != "" {
		t.Fatalf("raised the held signal for a card that refuses peer typing: %+v", a)
	}
}

func TestStillBlockedNoteUsesTheEntryHeldUnderTheLock(t *testing.T) {
	d := testDaemon(t)
	task, _, _ := ncCard(t, d)
	id := task.ID
	peerCard(t, d, "alice")
	if err := d.st.SetPeerTyping(id, true); err != nil {
		t.Fatal(err)
	}
	d.Nctx.By[id] = &cycle.NewContext{Step: cycle.NewContextLimit, Since: time.Now(), Prompted: 1, Armed: true}
	sayViaMessage(t, d, "alice", id, "HELDTEXT")
	d.pending.mu.Lock()
	if ht := d.pending.by[id]; ht != nil && ht.timer != nil {
		ht.timer.Stop()
	}
	d.pending.mu.Unlock()
	if heldCount(d.pending, id) != 1 {
		t.Fatalf("the message should be held, got %d", heldCount(d.pending, id))
	}
	d.pending.betweenHoldChecks = func() {
		d.Nctx.Mu.Lock()
		delete(d.Nctx.By, id)
		d.Nctx.Mu.Unlock()
	}
	d.pending.try(id)
	if heldCount(d.pending, id) != 1 {
		t.Fatalf("the held message should still wait, got %d", heldCount(d.pending, id))
	}
}
