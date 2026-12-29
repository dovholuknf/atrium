package daemon

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/daemon/screen"
	"github.com/dovholuknf/atrium/internal/store"
)

// A peer message that could not be typed in right away, kept trying.
//
// The gate (see injectPeer) types a peer message into a terminal only when the
// operator's line is empty and the keyboard has been quiet. When it is not, the
// message is queued for the ordinary hook delivery AND handed here, so atrium
// keeps trying to put it on screen the way the operator reads their sessions rather than
// only ever behind a tool call.
//
// NEVER LOST AND NEVER DROPPED. The durable copy is the message row in the
// store, which the permission and Stop hooks drain whatever this does. This
// retries the ON-SCREEN delivery on a widening backoff, so a doer's words land
// in the terminal the moment the operator's line clears, and until then they
// wait rather than tangling into what he is typing.
//
// THE BACKOFF IS THE RATE LIMITER. Each time the gate is still shut, one
// warning goes to the board and the next retry is scheduled further out. The
// intervals grow, so the warnings thin out on their own without any separate
// throttle. A keystroke on that terminal means the operator is back, so the
// backoff resets to the front and the message gets an early retry again: the
// long intervals only accrue during genuine absence.
//
// IN MEMORY, like the activity it drives. The retry schedule dies with the
// daemon, and that is right: the message itself is durable in the store and the
// hooks still deliver it, so a restart costs the on-screen retry and nothing
// that was said. The board signal it raises is a fact about now, which
// docs/runtime/activity-design.md says is never written down.

// heldStuckAfter is how long a say may stay held before the card is flagged and its sender told, once.
const heldStuckAfter = 5 * time.Minute

// backoffSteps is how long to wait before each retry, widening so the warnings
// that ride them thin out. Past the last it holds at four hours, so a message is
// never abandoned, only asked about less and less often.
//
// THE FRONT IS SECONDS, NOT MINUTES. The gate opens after `peerGateIdle` of
// quiet on an empty line, so a first retry a minute out left a message sitting
// for most of that minute on a terminal that was already free. A keystroke
// resets to the front, so the first retry after the operator stops typing lands
// just past the gate's own idle window.
var backoffSteps = []time.Duration{
	2 * time.Second,
	5 * time.Second,
	10 * time.Second,
	30 * time.Second,
	1 * time.Minute,
	2 * time.Minute,
	5 * time.Minute,
	10 * time.Minute,
	30 * time.Minute,
	1 * time.Hour,
	2 * time.Hour,
	4 * time.Hour,
}

// pendingMsg is one deferred peer message: the store row that is the source of
// truth, who sent it, and the bytes to type.
type pendingMsg struct {
	msgID string
	from  string
	text  string // the clean text, for the timeline record
	// kind is store.PromptFYI for a launcher's fyi, so typing it late makes no
	// report owed either. See promptKind.
	kind   string
	banner string
	body   string // text plus any bracketed-paste markers, what actually types
	// waitTurn holds it while the runner is mid-turn. See saywhen.go.
	waitTurn bool
	// at is when it was held, for escalate_held_after. See escalate.go.
	at time.Time
	// byRunner is a turn wait the runner imposed, because it does not take
	// input mid-turn, as opposed to one the sender asked for. Read once when
	// the message is held, for the chip's reason. See HeldTurnRunner.
	byRunner bool
}

// keep drops the entries whose message id keep refuses. The caller holds pi.mu.
func (ht *heldTell) keep(keep func(msgID string) bool) {
	kept := ht.entries[:0]
	for _, e := range ht.entries {
		if keep(e.msgID) {
			kept = append(kept, e)
		}
	}
	ht.entries = kept
}

// heldTell is everything waiting to be typed into one card's terminal, and
// where it is in the backoff.
type heldTell struct {
	entries []pendingMsg
	step    int
	timer   *time.Timer
	stuck   *time.Timer
	since   time.Time
}

// pendingInjector retries the on-screen delivery of deferred peer messages.
type pendingInjector struct {
	d  *Daemon
	mu sync.Mutex
	by map[string]*heldTell
	// running is the cards with an attempt in flight, and whether something asked for another meanwhile. See attempt.
	running map[string]*attemptRun
	// betweenHoldChecks is a test seam between the two reads of the new-context hold in try.
	betweenHoldChecks func()
}

// attemptRun is one card's attempt in flight. again is set by a retry that fired while it ran.
type attemptRun struct{ again bool }

func newPendingInjector(d *Daemon) *pendingInjector {
	return &pendingInjector{d: d, by: map[string]*heldTell{}, running: map[string]*attemptRun{}}
}

// deferPeerInjection hands a just-queued peer message to the injector to retry
// on screen. The banner and body are rebuilt the same way tellByTyping does, so
// a retry types exactly what an immediate injection would have.
func (d *Daemon) deferPeerInjection(taskID, msgID, from, text, kind string, waitTurn bool) {
	// A card a wake is delivering to gets everything pending in one turn once its runner is ready: a message queued
	// meanwhile is carried by that, not typed alone onto a startup screen. See injectKept.
	// A stop holds new says in the store for the next room to retype, so its gate waits only on those already held.
	if _, waking := d.kept.Load(taskID); waking || d.pending == nil || d.FrozenForMove(taskID) || d.stop.stopping() {
		// A frozen card's message is in the freeze queue, not in message. It is
		// replayed with its id when the move is undone.
		return
	}
	// A card that refuses peer typing is never going to take a PEER'S text on
	// screen, so there is nothing to retry. The queue and the hooks still deliver
	// it. Same refusal tellByTyping makes before it tries the first time. The
	// operator's own text (empty from) is not a peer's and is always retried.
	if from != "" {
		if t, err := d.st.Get(taskID); err != nil || !t.PeerTyping {
			return
		}
	}
	body := text
	if d.bracketedPasteFor(taskID, false) {
		body = screen.BracketedPaste(text)
	}
	banner := ""
	if from != "" {
		banner = peerBanner(from)
	}
	d.pending.hold(taskID, pendingMsg{
		msgID:    msgID,
		from:     from,
		text:     text,
		kind:     kind,
		banner:   banner,
		body:     body,
		waitTurn: waitTurn,
		at:       time.Now(),
		byRunner: waitTurn && !d.midTurnInputFor(taskID),
	})
}

// reholdPending puts back in the injector what a restart took out of it. The held set is in memory, so a runner
// reattached after a restart has queued rows and nobody typing them, and an idle one makes no hook call to carry them.
// A card an after-restart wake is delivering to is left to that wake, which types every pending row in one turn.
func (d *Daemon) reholdPending(taskID string) {
	if d.pending == nil {
		return
	}
	if wakes, err := d.st.RestartWakes(); err == nil {
		for _, w := range wakes {
			if w.TaskID == taskID {
				return
			}
		}
	}
	pending, err := d.st.PendingMessages(taskID)
	if err != nil {
		return
	}
	held := map[string]bool{}
	d.pending.mu.Lock()
	if ht := d.pending.by[taskID]; ht != nil {
		for _, e := range ht.entries {
			held[e.msgID] = true
		}
	}
	d.pending.mu.Unlock()
	for _, m := range pending {
		if !held[m.ID] {
			d.deferPeerInjection(taskID, m.ID, m.FromPeer, m.Text, "", m.WaitTurn)
		}
	}
}

// hold registers a peer message that the gate would not take right now, and
// starts it retrying.
//
// A card with no runner is left to the queue and the hooks: there is no
// terminal to type into, so there is nothing to retry. The message is still
// safe in the store.
func (pi *pendingInjector) hold(taskID string, m pendingMsg) {
	run := pi.d.sup.Get(taskID)
	if run == nil {
		return
	}
	if t, err := pi.d.st.Get(taskID); err != nil || pi.d.sessionGone(t) {
		return
	}
	pi.mu.Lock()
	ht := pi.by[taskID]
	first := ht == nil
	if first {
		ht = &heldTell{since: time.Now()}
		pi.by[taskID] = ht
	}
	ht.entries = append(ht.entries, m)
	// An attempt that already took its snapshot would widen the backoff past this entry.
	if cur := pi.running[taskID]; cur != nil {
		cur.again = true
	}
	oldest := ht.entries[0]
	if first {
		// A keystroke on this terminal re-arms the backoff to the front, so an
		// operator who is back gets an early retry. Cleared in drop.
		reset := func() { pi.reset(taskID) }
		run.SetOnKey(reset)
		ht.timer = time.AfterFunc(pi.d.hk.backoffSteps[0], func() { pi.attempt(taskID) })
		ht.stuck = time.AfterFunc(pi.d.hk.stuckAfter, func() { pi.flagStuck(taskID) })
	}
	pi.mu.Unlock()
	// The live board signal: this card is holding a message. Named by the first
	// sender, aged from when the first message was held. See activityTracker.
	pi.noteHeld(taskID, pi.heldFor(taskID, oldest))
}

// heldFor says which condition is holding a message right now. Checked in the
// order the retry checks them (the new-context cycle, a dialog, the turn, then
// the line), so the chip names the one that has to clear first.
//
// It answers HeldForLine only when the typed-line gate is shut, the same gate
// /typing reports. It is never the fallback: a message held with the gate open
// and nothing else identifiable (a retry that lost a race and will succeed on
// the next tick) answers "", which the board draws as a waiting message with
// no reason named rather than blaming a line that is empty.
func (pi *pendingInjector) heldFor(taskID string, m pendingMsg) string {
	switch {
	case pi.d.HoldingMessages(taskID):
		return HeldForNewContext
	case m.from != "" && pi.d.usageHeldID(taskID):
		return HeldForUsage
	case pi.d.HoldingFrom(taskID, m.from):
		return HeldForDeploy
	case pi.d.act.dialogOpen(taskID):
		return HeldForDialog
	case pi.d.turnHoldsAged(taskID, m.waitTurn, m.at):
		return HeldForTurn
	}
	if run := pi.d.sup.Get(taskID); run != nil && !run.PeerGateOpen() {
		return HeldForLine
	}
	return ""
}

// noteHeld sets the board signal when a message is held and after each retry
// that left messages held, and publishes only when what the board shows moved.
//
// THE ONE PLACE THE CHIP'S KIND AND REASON ARE DECIDED. `why` is what holds the
// oldest message. On a turn wait this adds whose rule it is, and whether the
// whole hold is intended: every held message waits for the turn, so none is
// held against its sender. The board draws what this says. See HeldQuiet.
func (pi *pendingInjector) noteHeld(taskID string, why string) {
	pi.mu.Lock()
	ht := pi.by[taskID]
	if ht == nil || len(ht.entries) == 0 {
		pi.mu.Unlock()
		return
	}
	r := heldPeer{from: ht.entries[0].from, why: why, count: len(ht.entries)}
	if why == HeldForTurn {
		r.turn = HeldTurnAsked
		if ht.entries[0].byRunner {
			r.turn = HeldTurnRunner
		}
		r.intended = true
		for _, e := range ht.entries {
			if !e.waitTurn {
				r.intended = false
				break
			}
		}
	}
	if r.from == "" {
		r.from = "you"
	}
	// Set under the same lock that drop clears under. Set after unlocking, a retry that read the entries
	// just before a hook delivered them would set the chip AFTER drop cleared it, with nothing left pending.
	changed := pi.d.act.setHeld(taskID, r)
	pi.mu.Unlock()
	if changed {
		pi.d.Publish(taskID)
	}
}

// reconcile recomputes a card's held chip from what is actually still pending, and is what every reader of the
// chip calls rather than trusting the last write. The injector's entries are pruned to the pending set, a card
// with none left (or no injector entry at all, which is a restart or a stopAll) loses the chip, and otherwise
// the count and reason are redone. Without it a chip outlived any message that left the queue by a path that
// did not tell the injector, until a retry tick that can be hours away.
func (pi *pendingInjector) reconcile(taskID string) {
	pending, err := pi.d.st.PendingMessages(taskID)
	if err != nil {
		return
	}
	live := map[string]bool{}
	for _, m := range pending {
		live[m.ID] = true
	}
	pi.mu.Lock()
	ht := pi.by[taskID]
	var oldest pendingMsg
	if ht != nil {
		ht.keep(func(id string) bool { return live[id] })
		if len(ht.entries) > 0 {
			oldest = ht.entries[0]
		}
	}
	empty := ht == nil || len(ht.entries) == 0
	pi.mu.Unlock()
	if empty {
		pi.drop(taskID)
		return
	}
	pi.noteHeld(taskID, pi.heldFor(taskID, oldest))
}

// attempt is one retry: reconcile against the store, try to drain what is still
// waiting into an open gate, and either finish or warn and reschedule.
//
// ONE ATTEMPT PER CARD AT A TIME. Draining waits sayThenEnter after every message, and a turn ending, a key, a
// released cycle or a message all re-arm the timer, so a second attempt could start while the first was still typing
// and take the messages it had not yet marked delivered for undelivered, typing each one twice. A retry that fires
// meanwhile only leaves a note, and the attempt in flight re-arms the timer to the front when it is done.
func (pi *pendingInjector) attempt(taskID string) {
	pi.mu.Lock()
	if cur := pi.running[taskID]; cur != nil {
		cur.again = true
		pi.mu.Unlock()
		return
	}
	mine := &attemptRun{}
	pi.running[taskID] = mine
	pi.mu.Unlock()
	defer func() {
		pi.mu.Lock()
		delete(pi.running, taskID)
		if ht := pi.by[taskID]; mine.again && ht != nil && ht.timer != nil {
			ht.timer.Reset(pi.d.hk.backoffSteps[0])
		}
		pi.mu.Unlock()
	}()
	pi.try(taskID)
}

// holdFor re-arms the retry timer at the backoff step and shows the card held for why.
func (pi *pendingInjector) holdFor(taskID string, step int, why string) {
	pi.mu.Lock()
	if ht := pi.by[taskID]; ht != nil && ht.timer != nil {
		ht.timer.Reset(pi.d.hk.backoffSteps[step])
	}
	pi.mu.Unlock()
	pi.noteHeld(taskID, why)
}

// try is the body of an attempt.
func (pi *pendingInjector) try(taskID string) {
	run := pi.d.sup.Get(taskID)
	if run == nil {
		// The terminal went away. The hooks still deliver from the queue, so the
		// message is not lost, but there is nothing here to type into.
		pi.drop(taskID)
		return
	}

	// Drop anything the hooks already delivered, so a message that reached the
	// session another way is never typed on top.
	if pending, err := pi.d.st.PendingMessages(taskID); err == nil {
		live := map[string]bool{}
		for _, msg := range pending {
			live[msg.ID] = true
		}
		pi.mu.Lock()
		if ht := pi.by[taskID]; ht != nil {
			ht.keep(func(id string) bool { return live[id] })
		}
		pi.mu.Unlock()
	}

	pi.mu.Lock()
	ht := pi.by[taskID]
	if ht == nil {
		pi.mu.Unlock()
		return
	}
	if len(ht.entries) == 0 {
		pi.mu.Unlock()
		pi.drop(taskID)
		return
	}
	entries := append([]pendingMsg(nil), ht.entries...)
	step := ht.step
	pi.mu.Unlock()

	// A card that has since refused peer typing gives up the retry for PEER text.
	// The queue and the hooks still deliver it. The operator's own text keeps
	// retrying.
	// A card deleted, or finished with no session left, has nothing to type
	// into, however long this waits. The message stays in the store for the
	// hooks of a session resumed on that card.
	t, err := pi.d.st.Get(taskID)
	if err != nil || pi.d.sessionGone(t) {
		pi.drop(taskID)
		return
	}
	if !t.PeerTyping {
		kept := entries[:0]
		for _, e := range entries {
			if e.from == "" {
				kept = append(kept, e)
			}
		}
		entries = kept
		if len(entries) == 0 {
			pi.drop(taskID)
			return
		}
	}
	// A card in a new-context cycle holds everything until its wake prompt has
	// been typed. Reschedule quietly at the same interval: releaseHeld re-arms
	// the retry to the front when the cycle ends.
	holding := pi.d.HoldingMessages(taskID)
	if holding {
		if !pi.d.FrozenForMove(taskID) {
			kept := entries[:0:0]
			for _, e := range entries {
				if e.from == "" && !pi.d.heldForCycle(e.msgID) {
					kept = append(kept, e)
				}
			}
			entries = kept
		}
	}
	if pi.betweenHoldChecks != nil {
		pi.betweenHoldChecks()
	}
	// One read of the hold: a second that saw it lift would drain the emptied list and widen the backoff past the release.
	if holding && len(entries) == 0 || pi.d.FrozenForMove(taskID) {
		pi.holdFor(taskID, step, HeldForNewContext)
		return
	}
	// A card held for a room deploy holds everything retried here the same way,
	// the operator's own text included, which the hooks still carry. The
	// retry is re-armed when the hold lifts.
	if pi.d.DeployHeld(taskID) {
		pi.holdFor(taskID, step, HeldForDeploy)
		return
	}
	if pi.d.usageHeldID(taskID) {
		pi.holdFor(taskID, step, HeldForUsage)
		return
	}
	// A dialog the runner put up itself must not be answered by a peer message's
	// Enter, exactly as tellByTyping refuses one. This is not the operator's line
	// being dirty, so it is a silent wait: reschedule at the same interval and do
	// not warn about a line the operator has not touched.
	if pi.d.act.dialogOpen(taskID) {
		pi.holdFor(taskID, step, HeldForDialog)
		return
	}

	// Text left on the line long enough is cleared and kept, so the say goes on. See clearStaleLine.
	pi.d.clearStaleLine(taskID)
	// A tracked line the quiet empty prompt on screen contradicts is read here too, not only on the reaper's tick.
	if r := pi.d.sup.get(taskID); r != nil {
		pi.d.trustEmptyPrompt(r, time.Now())
	}
	if pi.sayThroughDraft(taskID) {
		pi.mu.Lock()
		empty := pi.by[taskID] == nil || len(pi.by[taskID].entries) == 0
		pi.mu.Unlock()
		if empty {
			pi.drop(taskID)
			pi.d.Publish(taskID)
			return
		}
		entries = pi.snapshot(taskID)
	}

	// Drain oldest first while the gate stays open. injectPeer submits each on
	// its own line, so several waiting messages arrive as several turns. The
	// gate only shuts here if the operator starts typing between two of them,
	// which leaves the rest for the next tick.
	//
	// An entry that waits for the turn (`when: "done"`, or a runner that does not
	// take input mid-turn) waits for the runner's turn to end. That is not the
	// operator's line either, so it is a silent wait at the same interval, and the
	// turn ending re-arms the retry. See saywhen.go.
	delivered := map[string]bool{}
	turnWait := false
	for _, e := range entries {
		if pi.d.turnHoldsAged(taskID, e.waitTurn, e.at) {
			turnWait = true
			break
		}
		// A runner that queues a mid-turn line is not typed into mid-turn, the retry included: the line would sit in its
		// queued box and be called delivered. The hooks carry it (withoutHeldPeers lets them), and the turn ending
		// re-arms this retry for whatever is still held. See saywhen.go.
		if !e.waitTurn && pi.d.typedWouldQueue(taskID) {
			turnWait = true
			break
		}
		escalated := pi.d.escalatesByTyping(taskID, e.waitTurn, e.at)
		body := e.body
		if escalated {
			body = pi.d.escalatedBody(taskID, e)
		}
		wrote, err := run.InjectPeer(e.banner, body)
		if err != nil {
			log.Printf("[atrium] retrying a held message into %s failed: %v", taskID, err)
			break
		}
		if !wrote {
			break
		}
		if err := pi.d.markDelivered(taskID, "terminal", []string{e.msgID}); err != nil {
			log.Printf("[atrium] typed a held message into %s but could not mark it delivered: %v", taskID, err)
		}
		pi.d.notePeerTyped(taskID, e.from, e.text, e.kind, "typed and sent after waiting for your line to clear")
		if escalated {
			pi.d.noteEscalated(taskID, e.msgID, e.from, time.Since(e.at))
		}
		delivered[e.msgID] = true
	}

	pi.mu.Lock()
	ht = pi.by[taskID]
	if ht == nil {
		pi.mu.Unlock()
		return
	}
	if len(delivered) > 0 {
		kept := ht.entries[:0]
		for _, e := range ht.entries {
			if !delivered[e.msgID] {
				kept = append(kept, e)
			}
		}
		ht.entries = kept
	}
	if len(ht.entries) == 0 {
		pi.mu.Unlock()
		pi.drop(taskID)
		pi.d.Publish(taskID)
		return
	}
	if turnWait {
		if ht.timer != nil {
			ht.timer.Reset(pi.d.hk.backoffSteps[ht.step])
		}
		pi.mu.Unlock()
		pi.noteHeld(taskID, HeldForTurn)
		return
	}
	// Still blocked. Widen the backoff, warn once for this tick, and reschedule.
	front := ht.entries[0]
	from := front.from
	waited := time.Since(ht.since)
	final := ht.step >= len(pi.d.hk.backoffSteps)-1
	if !final {
		ht.step++
	}
	next := pi.d.hk.backoffSteps[ht.step]
	if ht.timer != nil {
		ht.timer.Reset(next)
	}
	pi.mu.Unlock()
	pi.noteHeld(taskID, pi.heldFor(taskID, front))

	// Not in the first minute. The front of the backoff is seconds apart, and a
	// message held that briefly is the gate working, not something to announce.
	if waited >= time.Minute {
		pi.warn(taskID, from, waited, final)
	}
}

// reset re-arms the backoff to the front, because a keystroke means the
// operator is at this terminal now and the message should get an early retry
// rather than languish at a multi-hour interval.
//
// Called off the operator keystroke path (runner.onKey), so it is short and
// takes only this lock. See noteOperatorTyped.
func (pi *pendingInjector) reset(taskID string) {
	pi.mu.Lock()
	defer pi.mu.Unlock()
	ht := pi.by[taskID]
	if ht == nil || ht.timer == nil {
		return
	}
	ht.step = 0
	ht.timer.Reset(pi.d.hk.backoffSteps[0])
}

// drop forgets a card's held messages, because they all landed, were delivered
// another way, or the terminal went away. It disarms the keystroke reset and
// clears the board signal.
func (pi *pendingInjector) drop(taskID string) {
	pi.mu.Lock()
	ht := pi.by[taskID]
	if ht != nil {
		if ht.timer != nil {
			ht.timer.Stop()
		}
		if ht.stuck != nil {
			ht.stuck.Stop()
		}
		delete(pi.by, taskID)
	}
	pi.d.act.clearHeld(taskID)
	pi.mu.Unlock()
	if run := pi.d.sup.Get(taskID); run != nil {
		run.SetOnKey(nil)
	}
	pi.d.Publish(taskID)
}

// withoutHeldPeers drops from a hook's batch the peer messages this card is
// holding for the terminal, so the hook leaves them to be typed. The operator's
// own held text still rides the hooks.
//
// An aged message the typist may not type mid-turn leaves the held set: on a
// runner that does not take input mid-turn the typist waits for the turn, so the
// hook is the only route that escalates it. See escalate.go.
func (pi *pendingInjector) withoutHeldPeers(taskID string, msgs []*store.Message) []*store.Message {
	pi.mu.Lock()
	var peers []pendingMsg
	if ht := pi.by[taskID]; ht != nil {
		for _, e := range ht.entries {
			if e.from != "" {
				peers = append(peers, e)
			}
		}
	}
	pi.mu.Unlock()
	held := map[string]bool{}
	queues := pi.d.queuesMidTurnFor(taskID)
	wouldQueue := queues && pi.d.act.midTurn(taskID)
	for _, e := range peers {
		if e.waitTurn && (!pi.d.midTurnInputFor(taskID) || queues) && pi.d.heldAged(e.at) {
			continue
		}
		// Typing it now would only fill the runner's queued box, so the hook that is running is the route.
		if !e.waitTurn && wouldQueue {
			continue
		}
		held[e.msgID] = true
	}
	if len(held) == 0 {
		return msgs
	}
	out := make([]*store.Message, 0, len(msgs))
	for _, m := range msgs {
		if !held[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

// deliveredElsewhere reconciles a card's held set after the hooks drained its
// queue another way, so the board signal clears the moment the last pending
// message is gone.
//
// WITHOUT THIS THE CHIP LATCHES ON. The permission and Stop hooks empty the
// durable queue and mark the rows delivered, but the injector only learns of it
// on its next backoff `attempt`, and that interval widens out to a day. So the
// held badge stayed lit for hours after the message had already landed. Told
// the ids just marked delivered, this forgets them and drops the card when
// nothing is left to type, on the delivery itself rather than on the next tick.
func (pi *pendingInjector) deliveredElsewhere(taskID string, ids []string) {
	gone := make(map[string]bool, len(ids))
	for _, id := range ids {
		gone[id] = true
	}
	pi.mu.Lock()
	ht := pi.by[taskID]
	if ht == nil {
		pi.mu.Unlock()
		return
	}
	ht.keep(func(id string) bool { return !gone[id] })
	empty := len(ht.entries) == 0
	var oldest pendingMsg
	if !empty {
		oldest = ht.entries[0]
	}
	pi.mu.Unlock()
	if empty {
		pi.drop(taskID)
		return
	}
	// A partial delivery leaves the count on the chip stale until the next retry.
	pi.noteHeld(taskID, pi.heldFor(taskID, oldest))
}

// releaseSentBy settles what a closed card sent that is still held for another card, which no one is left to answer
// and which would otherwise stay held for as long as that card runs.
func (d *Daemon) releaseSentBy(t *store.Task) {
	if t.WireName == "" {
		return
	}
	tasks, err := d.st.ReleaseFromPeer(t.WireName)
	if err != nil {
		log.Printf("[atrium] could not release what %s sent: %v", t.ID, err)
		return
	}
	if d.pending == nil {
		return
	}
	for _, id := range tasks {
		d.pending.reconcile(id)
	}
}

// waitingCard names a card with a say still to type, or is empty. Nil-safe for a daemon without the injector.
func (pi *pendingInjector) waitingCard() string {
	if pi == nil {
		return ""
	}
	pi.mu.Lock()
	defer pi.mu.Unlock()
	for id, ht := range pi.by {
		if len(ht.entries) > 0 {
			return id
		}
	}
	return ""
}

// stopAll halts every backoff timer, for shutdown. The held messages stay in
// the store and the next daemon's hooks deliver them, so nothing is lost by
// giving up the on-screen retry here.
func (pi *pendingInjector) stopAll() {
	pi.mu.Lock()
	defer pi.mu.Unlock()
	for id, ht := range pi.by {
		if ht.timer != nil {
			ht.timer.Stop()
		}
		delete(pi.by, id)
	}
}

// flagStuck is the one notice for a hold that has gone past stuckAfter: the card is marked, the timeline says so, and
// each local sender with a message still held is told once. The message stays queued and every retry goes on.
func (pi *pendingInjector) flagStuck(taskID string) {
	pi.mu.Lock()
	ht := pi.by[taskID]
	if ht == nil || len(ht.entries) == 0 {
		pi.mu.Unlock()
		return
	}
	entries := append([]pendingMsg(nil), ht.entries...)
	pi.mu.Unlock()
	if !pi.d.act.markHeldStuck(taskID) {
		return
	}
	t, err := pi.d.st.Get(taskID)
	if err != nil {
		return
	}
	who := orDefault(t.WireName, t.ID)
	why := pi.heldFor(taskID, entries[0])
	if err := pi.d.st.AppendEvent(taskID, store.EventNotified, map[string]any{
		"by": "held-stuck", "text": "a say has been held for over " + pi.d.hk.stuckAfter.String() + " (" + why + ")",
	}); err != nil {
		log.Printf("[atrium] could not record a stuck hold on %s: %v", taskID, err)
	}
	log.Printf("[atrium] %s: a say has been held over %s, held for %q", who, pi.d.hk.stuckAfter, why)
	pi.d.Publish(taskID)
	told := map[string]bool{}
	for _, e := range entries {
		if e.from == "" || told[e.from] || strings.Contains(e.from, "@") {
			continue
		}
		told[e.from] = true
		sender, err := pi.d.st.GetByWireName(pi.d.st.Qualify(e.from))
		if err != nil {
			continue
		}
		text := fmt.Sprintf("your say to %s has not been typed after %s and is still queued: %s. It is delivered at "+
			"that session's next tool call or turn end. If you launched it, say it again with force=true.",
			who, pi.d.hk.stuckAfter, heldReason(why))
		if _, _, err := pi.d.deliverPeerWhenID(sender, "atrium", text, store.PromptFYI, true); err != nil {
			log.Printf("[atrium] could not tell %s that its say to %s is stuck: %v", e.from, who, err)
		}
	}
}

func heldReason(why string) string {
	switch why {
	case HeldForLine:
		return "atrium cannot tell the line is empty"
	case HeldForTurn:
		return "it is waiting for the turn to end"
	case HeldForDialog:
		return "a dialog is open"
	case HeldForNewContext:
		return "a new-context cycle owns the terminal"
	case HeldForDeploy:
		return "a room deploy is holding it"
	case HeldForUsage:
		return "the account is at its usage limit"
	}
	return "the terminal is not taking it"
}

// warn tells the board a held message is still waiting and why, once per tick.
// The board turns it into an alert. The growing backoff is what keeps this from
// repeating too often, so there is no separate throttle here.
func (pi *pendingInjector) warn(taskID, from string, waited time.Duration, final bool) {
	pi.d.ap.Broadcast("peer-waiting", map[string]any{
		"task_id": taskID,
		"from":    from,
		"seconds": int64(waited.Seconds()),
		"final":   final,
	})
	// Refresh the held badge so its age advances even between board polls.
	pi.d.Publish(taskID)
}

// snapshot is the messages still held for a card.
func (pi *pendingInjector) snapshot(taskID string) []pendingMsg {
	pi.mu.Lock()
	defer pi.mu.Unlock()
	if ht := pi.by[taskID]; ht != nil {
		return append([]pendingMsg(nil), ht.entries...)
	}
	return nil
}
