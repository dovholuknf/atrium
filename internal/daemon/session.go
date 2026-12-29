package daemon

import (
	"encoding/json"
	"errors"
	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/cardurl"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"github.com/dovholuknf/atrium/internal/daemon/home"
	"github.com/dovholuknf/atrium/internal/daemon/roomconf"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/store"
)

// Sessions announce themselves through hooks rather than through the model.
//
// Waiting for the first gated tool call means a session sitting at its prompt
// is invisible, and telling the model to "register with atrium" would spend a
// turn on something the harness already knows. SessionStart and SessionEnd are
// hook events, so both are free and both fire at exactly the right moment.
//
// SessionEnd is the more valuable half: it is the only reliable signal that a
// session is over, so a card goes dead on its own rather than sitting in
// running forever.

// SessionEvent is what a session hook posts.
type SessionEvent struct {
	// Contract is the runner contract version the sender speaks. Absent means 1.
	Contract int `json:"contract,omitempty"`
	// Features are the contract calls the adapter says it makes: session, activity, permission, stop, finish.
	Features []string `json:"features,omitempty"`
	Agent    string   `json:"agent"`
	// Event is "start" or "end".
	Event  string `json:"event"`
	Runner string `json:"runner,omitempty"`
	Cwd    string `json:"cwd,omitempty"`
	PID    int    `json:"pid,omitempty"`
	// TaskID binds a launched runner to the card that launched it.
	TaskID string `json:"task_id,omitempty"`
	// Resume is the runner's own session id, so a card can be picked back up.
	Resume string `json:"resume,omitempty"`
	// Resumable is whether there is a conversation behind that id yet.
	//
	// A pointer, so "the hook did not say" is distinguishable from "the hook
	// said no". An older hook binary sends neither and is trusted, which is
	// what it was before this existed.
	Resumable *bool `json:"resumable,omitempty"`
	// Source is the harness's own word for why the session started, such as
	// startup, resume or clear. Recorded, not interpreted.
	Source string `json:"source,omitempty"`
	// Reason is the harness's word for why a session ENDED. `clear` and
	// `resume` both mean another session is starting immediately in the same
	// place, so the card should not die and come back a second later.
	//
	// The hook already declines to post those, and this is checked again here
	// anyway: the daemon cannot assume which version of the hook binary is
	// installed, and an old one posting an end for a clear would flicker a
	// card out of the column somebody was reading.
	Reason string `json:"reason,omitempty"`
	// Trigger is why a compaction happened: `auto` or `manual`. Recorded and
	// not acted on. The interesting part is that it happened at all.
	Trigger string `json:"trigger,omitempty"`
	// Title and Why are supplied when a session joins by hand, since that is
	// the one moment someone can say what the session is for.
	Title string `json:"title,omitempty"`
	Why   string `json:"why,omitempty"`
	// NameSource is "dir" when the hook made Agent up from its directory. See
	// store.Observed.NameSource.
	NameSource string `json:"name_source,omitempty"`
}

// EndsTheSession reports whether a SessionEnd reason is really the end.
//
// `clear` and `resume` are both followed immediately by a SessionStart in the
// same directory, so treating either as a death makes the card go to finished
// and come straight back, which on the board is a card flickering out of the
// column you were reading.
//
// Everything else, including an unset reason, IS an ending. A runner that says
// nothing has not claimed the session is continuing, and a card left in
// running forever is the worse mistake of the two.
//
// Exported and used by the hook as well as by the daemon, so the two cannot
// disagree about what an ending is.
func EndsTheSession(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "clear", "resume":
		return false
	}
	return true
}

// defaultAlias gives a card new to the board its alias: the title's prefix, or
// else the one its git branch makes. A title the board made itself is passed as
// "", since it says nothing about what anybody calls the card. A card with an
// alias keeps it, and one that cannot have its default starts without, which is
// logged and never an error. See store.GiveDefaultAliasFor.
func (d *Daemon) defaultAlias(id, title string) {
	t, err := d.st.Get(id)
	if err != nil {
		return
	}
	if _, err := d.st.GiveDefaultAliasFor(id, title, t.Branch); err != nil {
		log.Printf("[atrium] %s starts with no alias: %v", id, logLine(err))
	}
}

// handleGate answers the permission hook's question: should this session be
// gated right now?
//
// The hook used to decide from its own environment, which fixed the answer for
// the life of the session. Asking here is what makes join and leave take
// effect immediately. It is one loopback call on a tool the hook was about to
// gate anyway, and an unreachable daemon means no gating, which is the same
// fail-open posture the rest of the hook has.
func (d *Daemon) handleGate(w http.ResponseWriter, r *http.Request) {
	agent := r.URL.Query().Get("agent")
	gated := false
	if agent != "" {
		if on, err := d.st.GatedByWireName(agent); err == nil {
			gated = on
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if gated {
		_, _ = w.Write([]byte(`{"gate":true}`))
		return
	}
	_, _ = w.Write([]byte(`{"gate":false}`))
}

func (d *Daemon) handleSession(w http.ResponseWriter, r *http.Request) {
	var in SessionEvent
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(in.Agent) == "" && in.TaskID == "" {
		http.Error(w, "agent or task_id required", http.StatusBadRequest)
		return
	}
	if err := d.onSession(in); err != nil {
		// Registration is best effort. A session must never fail to start
		// because atrium could not record it.
		log.Printf("[atrium] session %s from %s: %v", logLine(in.Event), logLine(in.Agent), err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	out := map[string]any{"ok": true}
	if in.Event == "start" || in.Event == "join" {
		if line := d.sessionScratchLine(in); line != "" {
			out["context"] = line
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

// sessionScratchLine is the line that tells a session that has just started where its throwaway files go. Best effort:
// a session atrium cannot find gets nothing, and a nested session carrying a card's task id gets nothing either.
func (d *Daemon) sessionScratchLine(in SessionEvent) string {
	var t *store.Task
	if in.TaskID != "" {
		got, err := d.st.Get(in.TaskID)
		if err != nil || !d.ownsSession(got, in.PID) {
			return ""
		}
		t = got
	} else if got, err := d.st.GetByWireName(in.Agent); err == nil {
		t = got
	}
	if t == nil {
		return ""
	}
	return strings.TrimSpace(d.scratchLine(t) + "\n" + d.roomLines(t))
}

// roomLines are what every session on the room is told at its start: where to read code that is not in its
// directory, where the machines are listed, and its tools. gh is left out on a room with a hub, which has no forge
// access.
func (d *Daemon) roomLines(t *store.Task) string {
	var lines []string
	if !home.IsOutsideCode(shared.LaunchRequest{}, t) {
		lines = append(lines, gitURLLine)
		if l := d.walkLinkLine(t); l != "" {
			lines = append(lines, l)
		}
	}
	lines = append(lines, resourcesLine, fetchLine)
	var refused []string
	if d.HubForge() != nil {
		refused = append(refused, "gh")
	}
	if tools := toolsLine(os.Getenv("PATH"), refused...); tools != "" {
		lines = append(lines, tools)
	}
	return strings.Join(lines, "\n")
}

// walkLinkLine tells a session how to print the link that opens a review of a checkout in its own card's pane. The
// review sentences are left out when the review switch is off.
func (d *Daemon) walkLinkLine(t *store.Task) string {
	board := roomconf.AddressOf(d.opts.HumanAddr)
	if t == nil || t.ID == "" || board == "" || strings.TrimSpace(d.opts.HumanAddr) == "-" {
		return ""
	}
	board = seenhost.Base(board)
	card, walkCard := t.ID, t.ID
	if n := cardurl.Name(t.WireName, t.Alias); n != "" {
		if v, _ := d.st.Setting(api.SettingNameLinks); strings.TrimSpace(v) == "on" {
			card, walkCard = url.PathEscape(n), url.PathEscape(n)+"@"+url.PathEscape(d.opts.Room)
		}
	}
	review := d.reviewOn()
	line := "Links for the human come from atrium with the host they reach the board on. When they ask for a rendering, mock, " +
		"preview or example, or to see a file, hand the url atrium_link answers, never one made by hand: no localhost, other port, file:///, a zrok share, " +
		"a new ziti service or a new server. Call atrium_link with the path of the file in your card and send the url it answers: " +
		board + "/room/" + d.opts.Room + "/" + card + "/files/<path of the html file, relative to your working directory, no work/ prefix>\n"
	if review {
		line += "When you finish changes someone should read or sign, print the review link on its own line: " +
			board + "/#card=" + walkCard + "&walk=<absolute path of the checkout in your own card's folder, forward slashes, spaces as %20>\n"
	}
	line += "To link a card, call atrium_link with card set to its id or handle@room and send the url it answers."
	if review {
		line += " Never send #card= without &walk=."
	}
	return line
}

func (d *Daemon) onSession(in SessionEvent) error {
	runner := in.Runner
	if runner == "" {
		runner = "claude"
	}
	obs := observedFor(in.Agent)
	obs.Runner = runner
	obs.PID = in.PID
	obs.Resume = in.Resume
	obs.NameSource = in.NameSource
	if wt := observedCwd(in.Cwd); wt != "" {
		obs.Worktree = wt
	}

	// A launched runner already has a card waiting for it.
	var task *store.Task
	if in.TaskID != "" {
		t, err := d.st.Get(in.TaskID)
		if err == nil {
			task = t
		}
	}
	if task == nil && in.TaskID == "" {
		task = d.heldConversation(in)
	}
	bound := task != nil
	if bound {
		// A report that did not come from the card's own runner is a `claude`
		// nested in its shell, carrying the inherited task id. It is dropped
		// whole, whatever it says: a nested end would set the parent done, a
		// nested compact would move it, and taking a pid or a conversation
		// would hand the parent somebody else's session. An operator's own
		// join or leave carries no pid and no task id, so it is unaffected.
		if !d.ownsSession(task, in.PID) {
			log.Printf("[atrium] dropped a session %s for %s from pid %s, which is not its runner "+
				"(a nested session?), resume %s", logLine(orWord(in.Event, "start")), task.ID, logLine(in.PID), logLine(in.Resume))
			return nil
		}
		// A name the hook guessed from its directory says nothing about which
		// card this is, and must not rename the one it was bound to.
		if in.NameSource == store.NameFromDir {
			obs.WireName = ""
		}
	}
	created := false
	if !bound {
		obs.NoCreate = in.Event == "" || in.Event == "start" || in.Event == "join"
		obs.NoCreate = obs.NoCreate && d.hubDraining()
		t, made, err := d.st.Register(obs)
		if errors.Is(err, store.ErrNoCreate) {
			log.Printf("[atrium] this room is draining: the session started outside atrium in %s gets no card", logLine(obs.Worktree))
			return nil
		}
		if errors.Is(err, store.ErrStaleName) {
			// A directory name that only a finished card holds says nothing about which session this is, so a start
			// gets a card of its own. Dropped, a session started by hand ran with no card on the board at all.
			if in.Event != "" && in.Event != "start" {
				log.Printf("[atrium] session %s from %q dropped: %v", logLine(in.Event), in.Agent, err)
				return nil
			}
			obs.WireName, obs.NameSource = obs.WireName+"-"+outsideSuffix(in), ""
			if t, made, err = d.st.Register(obs); err == nil {
				log.Printf("[atrium] a session started outside atrium in %s is on its own card %s", logLine(obs.Worktree),
					logLine(t.WireName))
			}
		}
		if err != nil {
			return err
		}
		created = made
		task = t
		// A session atrium had never heard of is adopted onto a new card. A join names it from its own title below.
		if created && in.Event != "join" {
			d.defaultAlias(t.ID, "")
		}
	} else if _, err := d.st.Observe(task.ID, obs); err != nil {
		// ONTO THE CARD IT WAS LAUNCHED ON, never `Register`.
		//
		// This called Register here, which matches on the wire name, falls
		// back to the pid, and CREATES a card when neither matches. For a
		// session atrium launched that is a coin toss on a name atrium already
		// knows: the card id came in on the request, so the answer is not in
		// doubt and nothing should be able to make a second card out of it.
		// `Observe` binds the report to that id and cannot create anything.
		return err
	}

	// The runner's own session hook has spoken: it is past its launch prompts.
	// See launchStuck.
	d.act.sessionSpoke(task.ID)

	// A supervised runner dies with the daemon, which owns its pseudo terminal.
	// The id the harness resumes from turns that into a restart rather than a
	// loss.
	//
	// An id is stored only when there is a conversation behind it.
	//
	// A session that opened and was never typed into has no transcript, and
	// resuming its id answers "no conversation found". Storing it anyway
	// replaced a real conversation with one that can never work, so the next
	// start failed, began again empty, and recorded another dud. The thread
	// was lost a little more every restart.
	//
	// "Which event" was tried first and is not enough: a fresh session that
	// does nothing still ends, and its end carried the same useless id. The
	// hook answers the real question, because the transcript is a file it can
	// look at. A hook that says nothing is trusted, which is what every hook
	// did before this existed.
	// One rule: a stored resume id is replaced only by one that is KNOWN to
	// name a written conversation.
	//
	// The failure this closes took several attempts because it has several
	// doors. An id is reported at session start, at session end, on join, and
	// by the Stop hook, and a session that opened and was never typed into
	// reports the same useless id through all of them. Guarding one door moved
	// the leak to the next. Resuming that id answers "no conversation found",
	// atrium starts fresh, the fresh session reports its own equally useless
	// id, and the thread is a little further away every restart.
	//
	// So the test is not which event, and not whether the id looks new. It is
	// whether anybody has confirmed there is something behind it. The hooks
	// answer that by looking for the transcript, which is a file on the
	// machine the session is running on.
	//
	// A card with nothing stored takes whatever it is offered, because an id
	// that might not work still beats no id at all.
	if in.Resume != "" && in.Resume != task.ResumeID {
		written := in.Resumable != nil && *in.Resumable
		if written || task.ResumeID == "" {
			// Bound by task id outranks a name. See Store.ClaimResumeID.
			if err := d.claimResume(task, in.Resume, "session hook", bound); err != nil {
				return err
			}
		} else {
			log.Printf("[atrium] %s offered a resume id with nothing written behind it, keeping %s",
				logLine(in.Agent), task.ResumeID)
		}
	}

	switch in.Event {
	case "join":
		// Opting in while running. Gating is state from here on, so the very
		// next tool call is gated without the session restarting.
		if err := d.st.SetGated(task.ID, true); err != nil {
			return err
		}
		if in.Why != "" {
			if err := d.st.SetWhy(task.ID, in.Why); err != nil {
				return err
			}
		}
		if in.Title != "" {
			if err := d.st.SetOverrides(task.ID, map[string]string{"title": in.Title}); err != nil {
				return err
			}
		}
		// Joining is how a session already running comes onto the board, so
		// it takes the default a new card would: the title's, else the
		// branch's. Only a card this join created: a card that was already
		// there keeps its alias, or the lack of one a person chose.
		if created {
			d.defaultAlias(task.ID, in.Title)
		}
		// A join is a launch too: somebody is running it again.
		if err := d.st.ClearExitAsked(task.ID); err != nil {
			return err
		}
		if err := d.st.AppendEvent(task.ID, store.EventLaunched, map[string]any{
			"by": "join", "pid": in.PID,
		}); err != nil {
			return err
		}
		// Joining is an explicit statement that this session is active now, so
		// it revives the card from any resting state. Done included: leaving
		// marks a card done, and rejoining after that has to bring it back or
		// the gate would stay off for a session that just asked to be gated.
		if task.Status != store.StatusRunning && task.Status != store.StatusNeedsInput &&
			task.Status != store.StatusNeedsPermission {
			if err := d.st.SetStatus(task.ID, store.StatusRunning); err != nil {
				return err
			}
		}
		log.Printf("[atrium] %s joined", logLine(in.Agent))

	case "leave":
		// Handing the session back to itself. The card is kept, because the
		// history of what it did is worth having, but nothing is gated and
		// nothing is waiting on a human.
		if err := d.st.SetGated(task.ID, false); err != nil {
			return err
		}
		if _, err := d.CancelPending(task.ID, "this session left atrium"); err != nil {
			return err
		}
		if err := d.st.AppendEvent(task.ID, store.EventExited, map[string]any{
			"by": "leave",
		}); err != nil {
			return err
		}
		if task.Status != store.StatusPaused && task.Status != store.StatusDone {
			if err := d.st.SetStatus(task.ID, store.StatusDone); err != nil {
				return err
			}
		}
		log.Printf("[atrium] %s left", logLine(in.Agent))

	case "compact":
		// A moment, not a state. The card records that this session forgot
		// something. Nothing here puts it in a `compacting` status, because it
		// is not one: the session is working before, during and after.
		if err := d.st.AppendEvent(task.ID, store.EventCompacted, map[string]any{
			"trigger": in.Trigger,
		}); err != nil {
			return err
		}
		// BUT IT IS WORK, so a card that was waiting is not any more.
		//
		// This used to say the card stays exactly where it was, on the
		// reasoning that compacting says nothing about whether a human is
		// wanted. That is wrong in the one direction that matters. Compaction
		// happens because a session is busy: automatically, mid-turn, or
		// because somebody typed `/compact` at it. Neither is a session
		// sitting waiting for you.
		//
		// So a card in `needs-input` that compacts was left sitting in the
		// column that means "answer me" while the agent worked, and it stayed
		// there until the next tool call happened to move it. Between a long
		// compaction and a turn that starts by thinking, that is a real
		// stretch of the board being wrong.
		//
		// `turnResumed` only lifts from `needs-input`, so a paused, done or
		// dead card is untouched and nothing is dragged back out of a column
		// somebody put it in.
		d.turnResumed(task.ID)
		d.sayReset(task.ID, "compact")
		// ITS CONTEXT JUST WENT, and so did anything typed into it. See listOwed.
		d.listOwed(task)
		// Set compacting after turnResumed, which sets thinking and would overwrite
		// it. See ActivityCompacting for how it clears without a completion hook.
		d.act.set(task.ID, ActivityCompacting, "")
		if a := d.act.get(task.ID); a != nil {
			d.ap.Broadcast("activity", map[string]any{"task_id": task.ID, "activity": a})
		}
		log.Printf("[atrium] %s compacted its context (%s)", logLine(in.Agent), logLine(orWord(in.Trigger, "unsaid")))

	case "end":
		// A clear or a resume is not an ending. Another session starts in the
		// same place immediately, so treating it as a death makes the card go
		// to finished and come straight back.
		//
		// Checked here as well as in the hook because the daemon cannot assume
		// which version of the hook binary is installed.
		if !EndsTheSession(in.Reason) {
			if in.Reason == "clear" {
				d.sayReset(task.ID, "clear")
			}
			log.Printf("[atrium] %s is %sing rather than ending, so its card stays",
				logLine(in.Agent), logLine(in.Reason))
			break
		}
		// Left behind, the last activity would have the card claiming to run a
		// tool inside a process that has exited.
		d.recordUsage(task.ID)
		d.act.forget(task.ID)
		// And a message held for its line. Forgetting the chip was not enough: a
		// runner that outlives its session kept the retry going, and the next
		// tick set `held_for: line` again on a card with nobody at that line.
		if d.pending != nil {
			d.pending.drop(task.ID)
		}
		exited := map[string]any{"by": "session hook", "source": in.Source, "reason": in.Reason}
		// WHY ATRIUM ENDED IT, when it did: the hook often lands before the runner's own exit does.
		ck, cb := d.sup.get(task.ID).endCause()
		if ck == "" && d.windingDown.Load() {
			ck = store.CauseShutdown
		}
		if ck != "" {
			exited["cause"], exited["cause_by"] = ck, cb
		}
		if err := d.st.AppendEvent(task.ID, store.EventExited, exited); err != nil {
			return err
		}
		// /exit TYPED IN A SUPERVISED CARD'S OWN TERMINAL is somebody deciding, and
		// stays down across a restart like an asked exit. A wind-down ends every
		// session the same way, so only an ending outside one counts.
		if run := d.sup.Get(task.ID); in.Reason == "prompt_input_exit" && !d.windingDown.Load() &&
			run != nil && !run.Leaving() {
			if err := d.st.SetExitAsked(task.ID); err != nil {
				return err
			}
		}
		// A card put down by hand stays where it was put.
		if task.Status != store.StatusPaused && task.Status != store.StatusDone {
			if err := d.st.SetStatus(task.ID, endedAs(task)); err != nil {
				return err
			}
		}
		d.sayLapsed(task.ID)
		if in.TaskID == "" && in.Resumable != nil && !*in.Resumable {
			if err := d.dropUnused(task.ID, in.Resume); err != nil {
				return err
			}
		}
	default:
		if err := d.st.AppendEvent(task.ID, store.EventLaunched, map[string]any{
			"by": "session hook", "source": in.Source, "pid": in.PID,
		}); err != nil {
			return err
		}
		// The runner is up and its hooks are posting, which is what an
		// after-restart wake waits for. See restartwake.go.
		d.noteAnnounced(task.ID, in.Resume)
		d.WakeSawSession(task.ID, in.Resume)
		// A NEW CONVERSATION (`/clear`, an automatic new context, a resume) lost whatever was typed
		// into the last one. One line lists what its workers still owe. See listOwed.
		d.listOwed(task)
		// The session its context is read from from now on, which after a
		// `/clear` is not the resume id yet. See contextSizes.started.
		if d.ctx != nil {
			d.ctx.started(task.ID, in.Resume)
		}
		// A session that has just started is READY, not running.
		//
		// SessionStart fires before the session has done anything: it is
		// sitting at its prompt with the cursor blinking, which is the
		// definition of the ready column and the opposite of running. Landing
		// in running meant every terminal opened all morning claimed to be
		// working, and the one column that says "these want you" was missing
		// exactly the sessions that most obviously did.
		//
		// Nothing has to undo this. The first prompt or the first tool call
		// both call turnResumed, so the card moves to running the moment the
		// session actually does something. See activity.go.
		//
		// A card put down by hand stays put: shelving is an answer, and a
		// session starting inside a paused worktree does not overrule it.
		switch {
		case task.Status == store.StatusPaused:
		case task.Status == store.StatusRunning && strings.HasPrefix(runner, "codex") && d.act.quietFor(task.ID) < time.Minute:
			// codex fires SessionStart with its first turn, after the opening prompt already moved the card to running.
		default:
			// Ready because it has not started, which is the opposite of the
			// other way into this column. Without the reason the board told
			// you a session had "finished its turn and wants your next
			// instruction" seconds after you launched it, announcing work it
			// had not begun.
			if err := d.st.SetStatusBecause(task.ID, store.StatusNeedsInput,
				store.WaitingStarted); err != nil {
				return err
			}
		}
	}
	d.Publish(task.ID)
	return nil
}

// endedAs is where a card goes when its session is over.
//
// ONLY FOR A REAL SESSION END, which means the SessionEnd hook fired and the
// session said so itself. The reaper must keep using `dead` and does.
//
// Tried the other way for an hour and it was wrong twice over. The reaper is a
// GUESS: no contact, or a pid that has gone, neither of which proves the work
// is finished. `done` is a claim only a person makes, and `done` is never
// swept, so a wrong guess files a card permanently and nothing takes it back.
// Worse, `turnResumed` only revives a card from a waiting state, so a session
// the reaper was wrong about kept working under a card marked done, showing a
// live `thinking` badge in the finished column.
//
// The difference between `done` and `dead` is whether there is anything left to
// come back to, and the directory is the evidence:
//
//   - The worktree is still on disk: DONE. The conversation can be resumed, the
//     files are there, and this is a session that finished rather than one that
//     vanished. `done` is never swept, so the card waits.
//   - The worktree is gone: DEAD. The process is gone AND the place is gone,
//     which is the only case where there is provably nothing to return to.
//     `dead` is archived on a timer, and that is right for exactly this.
//
// It used to be `dead` for both, so a session exited on purpose left the board
// a minute later still carrying a resume id nobody could reach.
//
// A card with no worktree at all is `dead`: there is no directory to judge and
// nothing to resume into.
func endedAs(task *store.Task) string {
	dir := strings.TrimSpace(task.Worktree)
	if dir == "" {
		return store.StatusDead
	}
	// A stat, and nothing cleverer. The question is "is this still a place",
	// and a directory that cannot be read is not one.
	fi, err := os.Stat(safepath.NoNUL(filepath.FromSlash(dir)))
	if err != nil || !fi.IsDir() {
		return store.StatusDead
	}
	return store.StatusDone
}

// heldConversation is the card on this room that holds a session's conversation, for a session started by hand with
// no task id: `claude --resume <id>` of a card's conversation lands back on that card. Nil when no card holds it, or
// when the card has a live runner of its own, which makes this a second copy and not the card's session.
func (d *Daemon) heldConversation(in SessionEvent) *store.Task {
	t := d.conversationCard(in.Resume)
	if t != nil {
		log.Printf("[atrium] a session started outside atrium resumed %s, adopted onto its card %s", logLine(in.Resume), t.ID)
	}
	return t
}

func (d *Daemon) conversationCard(resume string) *store.Task {
	t, err := d.st.GetByResumeID(resume)
	if err != nil || t.ArchivedAt != nil || t.MovedTo != "" || d.sup.Get(t.ID) != nil {
		return nil
	}
	return t
}

// outsideName is the name a hook's report goes under. A name made up from the directory may be another card's, so a
// session atrium did not launch is found by its conversation, then by its process.
func (d *Daemon) outsideName(agent, nameSource, taskID, resume string, pid int) (string, string) {
	if nameSource != store.NameFromDir || taskID != "" {
		return agent, nameSource
	}
	t := d.conversationCard(resume)
	if t == nil {
		if got, err := d.st.GetLiveByPID(pid); err == nil && d.sup.Get(got.ID) == nil {
			t = got
		}
	}
	if t == nil || t.WireName == "" {
		return agent, nameSource
	}
	return t.WireName, ""
}

// outsideSuffix tells apart the card of a session started outside atrium from the finished card holding its name.
func outsideSuffix(in SessionEvent) string {
	if len(in.Resume) >= 8 {
		return in.Resume[:8]
	}
	return strconv.Itoa(in.PID)
}
