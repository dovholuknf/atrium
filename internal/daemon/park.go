package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/dovholuknf/atrium/internal/base/edge"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// Parking, and the human touch that decides what is worth keeping up.
//
// A PARKED CARD IS A FLAG, NOT A STATUS. `parked_at` is set, the status it had
// is kept, its resume id is kept and no process runs. It sits in its column and
// wakes by `unpark`, which is the one function everything that resumes goes
// through.

// The vias a human touch can carry.
const (
	ViaTyped      = "typed"
	ViaPrompt     = "prompt"
	ViaPermission = "permission"
	ViaMessage    = "message"
	ViaAction     = "action"
	ViaEnable     = "enable"
	ViaResume     = "resume"
)

// humanTouchEvery is how often one card's touch is written. A person typing
// costs one store write a minute, against windows measured in hours.
const humanTouchEvery = time.Minute

type touchMark struct {
	at  time.Time
	via string
}

// touchWrites counts the store writes humanTouch has made, for the throttle's
// test to read.
var touchWrites atomic.Int64

// humanTouch records that a person just did something to a card.
//
// ON THE KEYSTROKE PATH, so a call inside the minute for the same via returns
// after one map lookup. The write happens off the calling path and every failure
// is swallowed, the hook posture: a keystroke must never fail because a
// timestamp could not be saved. It does NOT publish the card, since the board
// does not draw the touch on the face and a keystroke must not cost a frame.
//
// Called from the places design section 1 names and nowhere else. Each of them
// already had to tell a person from a machine for another reason.
func (d *Daemon) humanTouch(taskID, via string) {
	if taskID == "" {
		return
	}
	now := time.Now()
	if v, ok := d.humanTouched.Load(taskID); ok {
		if m := v.(touchMark); m.via == via && now.Sub(m.at) < humanTouchEvery {
			return
		}
	}
	d.humanTouched.Store(taskID, touchMark{at: now, via: via})
	touchWrites.Add(1)
	go func() {
		if err := d.st.TouchHuman(taskID, via, now); err != nil {
			log.Printf("[atrium] could not record a human touch on %s: %v", taskID, err)
		}
	}()
}

// parkCard marks a card parked, with the status it had put back. One
// `status-changed` event says so. Published once, with no toast: the board draws
// a mark on the card.
func (d *Daemon) parkCard(taskID, was string, extra map[string]any) error {
	parked, err := d.st.Park(taskID, was, extra)
	if err != nil {
		return err
	}
	if parked {
		d.act.forget(taskID)
		d.Publish(taskID)
	}
	return nil
}

// reopenRequest is the launch a card describes: the same harness, directory,
// conversation, model and extras. Shared by a reopen after a restart, a restart
// of one runner and an unpark, so the three cannot drift.
//
// THE MODEL COMES BACK TOO. This rebuilds a launch out of the card, so anything
// not named here reverts to the runner's default, and a session started on one
// model would move back on the next resume.
func (d *Daemon) reopenRequest(t *store.Task) shared.LaunchRequest {
	return shared.LaunchRequest{
		Harness: t.Runner,
		Cwd:     t.Worktree,
		TaskID:  t.ID,
		Respawn: true,
		Resume:  d.reopenResume(t),
		Model:   t.Model,
		Effort:  t.Effort,
		Args:    t.LaunchArgs,
		Env:     t.LaunchEnv,
	}
}

// unpark brings a parked card back: the launch lock, the same launch a reopen
// makes, the flag cleared and one event. Idempotent: two triggers at once launch
// one runner, because the second finds the card no longer parked.
//
// `via` is what woke it. A human's cause stamps the human touch too, which puts
// the card back inside the keep-alive window. A peer's say and a report do not,
// since neither is a person.
//
// NEVER TYPES ANYTHING. A message that woke the card is queued by the caller
// through the ordinary path, after this returns. See peers.go for why.
func (d *Daemon) unpark(taskID, via string) error {
	t, err := d.st.Get(taskID)
	if err != nil {
		return err
	}
	unlock := d.launching.Lock(small.LaunchKeys(taskID, t.ResumeID)...)
	defer unlock()

	// Read again inside the lock: whoever held it first has done the work.
	t, err = d.st.Get(taskID)
	if err != nil {
		return err
	}
	if !small.IsParked(t) {
		return nil
	}
	if via == "report" && d.usageHeld(t) {
		d.usageWakeLater(t)
		return nil
	}
	if d.sup.Get(taskID) == nil {
		if t.Runner == "" || t.Worktree == "" {
			return fmt.Errorf("%s cannot be resumed: nothing records which runner or directory it used",
				t.DisplayTitle())
		}
		launch := d.launchLocked
		if d.wakeLaunch != nil {
			launch = d.wakeLaunch
		}
		if _, err := launch(d.reopenRequest(t)); err != nil {
			return fmt.Errorf("could not resume %s: %w", t.DisplayTitle(), err)
		}
		d.startedAt.Store(taskID, time.Now())
	}
	// A card that took a handoff is told to read it, and this is queued BEFORE the
	// caller queues whatever woke it, so the message follows the wake prompt.
	d.queueHandoffWake(taskID)
	if _, err := d.st.Unpark(taskID, via); err != nil {
		return err
	}
	// What was kept for it while it slept. See keep.go.
	d.injectKept(taskID)
	if via == ViaResume || via == ViaMessage || via == ViaAction || via == ViaTyped {
		d.humanTouch(taskID, ViaResume)
	}
	log.Printf("[atrium] %s was parked and is resumed (%s)", t.DisplayTitle(), via)
	d.Publish(taskID)
	return nil
}

// Answers a say to a card gets when it cannot simply be delivered.
const (
	sayOK     = ""
	sayGone   = "gone"
	sayParked = "parked"
	// sayPaused is a card the operator put down: no process, and woken only by an explicit wake.
	sayPaused = "paused"
)

// sayGate is the one question both say paths ask before delivering: is there
// somebody to read it. PARKED IS CHECKED BEFORE GONE, because a parked `done`
// card would otherwise read as ended, and the two answers differ in their last
// step: gone needs the sender's own hands, parked can be woken by asking.
func (d *Daemon) sayGate(t *store.Task) string {
	if t.MovedTo != "" {
		return sayMoved
	}
	// A frozen card is not woken: its says wait in the freeze queue.
	if d.FrozenForMove(t.ID) {
		return sayOK
	}
	// Paused before parked: a parked card the operator then paused is put down, and only wakePaused can launch it.
	if t.Status == store.StatusPaused && d.sup.get(t.ID) == nil {
		return sayPaused
	}
	if small.IsParked(t) {
		return sayParked
	}
	if d.sessionGone(t) {
		return sayGone
	}
	return sayOK
}

// attachParked is an attach to a card with no process. The socket is accepted so
// the board can show it, and NOTHING RESUMES until a real key arrives: focus
// reports, clicks and terminal answers are not keys, which is what
// `typedLine.feed` decides, and a card opened to look at must stay asleep.
//
// The first key resumes it. That frame is held, written to the runner once it is
// up, and the socket closes as a restart so the board reattaches to the runner
// the ordinary way rather than this function growing a second copy of attach.
func (d *Daemon) attachParked(w http.ResponseWriter, r *http.Request, t *store.Task) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: edge.ViaLink(r)})
	if err != nil {
		log.Printf("[atrium] attach parked %s: %v", t.ID, err)
		return
	}
	defer func() { _ = c.CloseNow() }()
	c.SetReadLimit(4 << 20)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()

	_ = c.Write(ctx, websocket.MessageBinary, []byte("\r\n\x1b[38;5;244m[atrium] "+t.DisplayTitle()+
		" is parked: idle, no process. press any key to resume it.\x1b[0m\r\n"))

	var line typedLine
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var in attachIn
		if json.Unmarshal(data, &in) != nil || in.T != "in" || !line.feed([]byte(in.D)) {
			continue
		}
		_ = c.Write(ctx, websocket.MessageBinary, []byte("\x1b[38;5;244m[atrium] resuming...\x1b[0m\r\n"))
		if err := d.unpark(t.ID, ViaTyped); err != nil {
			_ = c.Write(ctx, websocket.MessageBinary, []byte("\x1b[31m[atrium] "+err.Error()+"\x1b[0m\r\n"))
			continue
		}
		if run := d.sup.Get(t.ID); run != nil {
			_ = run.WriteOperatorInput([]byte(in.D))
		}
		_ = c.Close(websocket.StatusNormalClosure, "restarting")
		return
	}
}

// handleResume is `POST /v1/tasks/{id}/resume`: the board's Resume entry. A card
// that is not parked answers ok and does nothing, so a double press is harmless.
func (d *Daemon) handleResume(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, err := d.st.Get(id)
	if err != nil {
		small.WriteJSONErr(w, http.StatusNotFound, err)
		return
	}
	if d.sup.Get(id) == nil {
		// `quit=1` is the board's "resume here", which promises there is one copy of the session.
		if r.URL.Query().Get("quit") == "1" && d.runnerIsLive(t) {
			small.WriteJSONErr(w, http.StatusConflict, quitThereFirst(t))
			return
		}
		if t.ResumeID != "" && d.transcriptGone(t.Runner, t.Worktree, t.ResumeID) {
			small.WriteJSONErr(w, http.StatusConflict, fmt.Errorf("nothing is saved on this machine for the conversation "+
				"of %s, so there is nothing to resume. a session saves its conversation at its first message. to begin a "+
				"new one, start a new agent in %s", t.DisplayTitle(), t.Worktree))
			return
		}
	}
	// A card with no runner is started even when it is not parked, such as one a restart failed to bring back.
	if !small.IsParked(t) && d.sup.Get(id) == nil {
		if t.Runner == "" || t.Worktree == "" {
			small.WriteJSONErr(w, http.StatusConflict, fmt.Errorf("%s cannot be resumed: nothing records which "+
				"runner or directory it used", t.DisplayTitle()))
			return
		}
		req := d.reopenRequest(t)
		if _, err := d.Launch(req); err != nil {
			// Mapped the way `api.launch` maps it: a conversation held by another
			// card is a 409, anything else is the request's problem, never a 500.
			code := http.StatusBadRequest
			if _, busy := err.(interface{ ResumeConflict() map[string]any }); busy {
				code = http.StatusConflict
			}
			small.WriteJSONErr(w, code, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if req.Resume == "" {
			_, _ = w.Write([]byte(`{"ok":true,"started":true,"fresh":true,"note":"no conversation to resume: this is a new one"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"started":true}`))
		return
	}
	if err := d.unpark(id, ViaResume); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// handlePark is `POST /v1/tasks/{id}/park`: the operator parks one card now. It runs the idle park's wind-down and mark
// with no handoff and no clock. A card that is parked answers ok and does nothing. A busy one is refused, because the
// wind-down would cut the work short.
func (d *Daemon) handlePark(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, err := d.st.Get(id)
	if err != nil {
		small.WriteJSONErr(w, http.StatusNotFound, err)
		return
	}
	if !small.IsParked(t) && (t.Status == store.StatusPaused || t.Status == store.StatusDone) && d.sup.get(id) == nil {
		// A paused or done card has no runner to wind down: the mark is the whole park, and the status is kept, so a
		// say to a paused one still waits for an explicit wake and an exited one shows dormant.
		if err := d.parkCard(id, "", map[string]any{"by": "operator"}); err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
	} else if !small.IsParked(t) {
		if why := d.parkRefusal(t); why != "" {
			small.WriteJSONErr(w, http.StatusConflict, fmt.Errorf("%s cannot be parked: %s", t.DisplayTitle(), why))
			return
		}
		if !d.windDownPark(t, map[string]any{"by": "operator"}, nil, store.CauseParked) {
			small.WriteJSONErr(w, http.StatusConflict, fmt.Errorf("%s cannot be parked: it is already going down",
				t.DisplayTitle()))
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// parkRefusal is why a card may not be parked by hand now, or "". The idle park's own conditions, less the clock and
// less the rule that only agent cards are subject: the operator chose this one.
func (d *Daemon) parkRefusal(t *store.Task) string {
	id := t.ID
	switch {
	case d.sup.get(id) == nil:
		return "nothing is running"
	case t.Throwaway || d.fixtureCards()[id] || d.Guests.Get(id) != nil:
		return "it is a fixture or a lent session"
	case !d.orchestratorMayPark(t):
		return "it is the orchestrator and other cards are running"
	case t.Status != store.StatusNeedsInput && t.Status != store.StatusDone:
		return "it is working, wait for it to stop"
	case d.Nctx.Holding(id) || d.FrozenForMove(id) || d.DeployHeld(id) || d.act.midTurn(id) || d.act.dialogOpen(id) ||
		d.act.onSubagents(id):
		return "it is in the middle of something"
	}
	if n, _ := d.act.backgroundWork(id); n > 0 {
		return "it has background work running"
	}
	if perms, err := d.st.PendingForTask(id); err != nil || len(perms) > 0 {
		return "it has a permission waiting"
	}
	return ""
}

// fromFamily is whether a say's sender is the target's launcher or one of the
// target's own workers (work_item.launcher_id, so a report_to child counts too).
// Such a sender is the one the parked card is waiting on or working for, so its
// say resumes the card as if wake=true. Anyone else still gets `parked`.
func (d *Daemon) fromFamily(from string, target *store.Task) bool {
	if from == "" || target == nil {
		return false
	}
	sender, err := d.st.GetByWireName(from)
	if err != nil {
		if sender, err = d.st.GetByWireName(d.st.Qualify(from)); err != nil {
			if sender, err = d.st.GetByAlias(from); err != nil {
				return false
			}
		}
	}
	if w, err := d.st.WorkItem(target.ID); err == nil && w.LauncherID == sender.ID {
		return true
	}
	if w, err := d.st.WorkItem(sender.ID); err == nil && w.LauncherID == target.ID {
		return true
	}
	// A card launched with lineage but no work item yet is family the same way.
	if l := d.launcherOf(target); l != nil && l.ID == sender.ID {
		return true
	}
	if l := d.launcherOf(sender); l != nil && l.ID == target.ID {
		return true
	}
	return false
}

// wakeVia is what woke a parked card by a say: the operator's own channel has no
// sender, a session does.
func wakeVia(from string) string {
	if from == "" {
		return ViaMessage
	}
	return "say"
}

// parkedNote is what the sender of a say to a parked card is told, with nothing
// queued.
func parkedNote(t *store.Task) string {
	since := ""
	if t.ParkedAt != nil {
		since = " since " + t.ParkedAt.Local().Format("15:04")
	}
	return fmt.Sprintf("not sent: this card is parked, send again with wake=true to resume it. %s is idle%s "+
		"with no process, and its cache is probably cold, so waking it runs a turn on a full context.",
		t.WireName, since)
}
