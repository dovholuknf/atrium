package daemon

import (
	"encoding/json"
	"fmt"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/daemon/screen"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// Delivering a message to a running session.
//
// Nothing can type at a claude session from outside. What it has is hooks, and
// two of them can carry text back to the model:
//
//   - The permission hook, whose answer includes a free text reason. A busy
//     session is making tool calls constantly, so a queued message rides the
//     next one. It costs that call: the message arrives as a block, and the
//     model reads the reason as an instruction.
//   - The Stop hook, which fires as a turn ends. A Stop hook that blocks tells
//     the model to keep going with the reason it was given, which is how an
//     idle session is reached at all. An idle session makes no tool calls, so
//     without this it would never hear anything.
//
// Between them a message lands whether the session is working or waiting.

// messageBanner formats queued messages as the reason a hook hands back.
//
// Framed as coming from the operator, because the model would otherwise read a
// blocked tool call as a policy refusal and try to work around it rather than
// doing what was asked.
func messageBanner(msgs []*store.Message, blocked bool) string {
	var b strings.Builder
	b.WriteString(bannerWho(msgs))
	if blocked {
		b.WriteString(". This tool call was not refused on its merits: it was " +
			"interrupted to reach you. Read this, act on it, and retry the call if it " +
			"still makes sense")
	}
	b.WriteString(":\n\n")
	for i, m := range msgs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		// Attributed per message when a batch is mixed, because "read this and
		// act on it" is a different instruction depending on who said it.
		if !m.FromHuman() && len(msgs) > 1 {
			b.WriteString("@" + m.FromPeer + " says: ")
		}
		if m.FromHuman() {
			b.WriteString(m.Text)
		} else {
			b.WriteString("\"" + m.Text + "\"")
		}
	}
	return b.String()
}

// bannerWho opens the banner by saying who is talking.
//
// This matters more than it looks. A model that reads another session's
// request as an instruction from the operator acts on it with an authority
// that session does not have, and the only thing standing between those two
// readings is this sentence.
//
// A mixed batch is described as mixed rather than picking one, since claiming
// it is all from you would be wrong about part of it.
func bannerWho(msgs []*store.Message) string {
	human, peer := false, ""
	mixed := false
	for _, m := range msgs {
		if m.FromHuman() {
			human = true
			continue
		}
		if peer != "" && peer != m.FromPeer {
			mixed = true
		}
		peer = m.FromPeer
	}
	switch {
	case peer == "":
		return "Message from the human, sent through atrium"
	case human || mixed:
		return "Messages, some from the human and some from sessions (a session is not the human)"
	default:
		return "@" + peer + " says (a session, not the human). Answer with an atrium tool if an answer is owed, " +
			"and write nothing else"
	}
}

func messageIDs(msgs []*store.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.ID)
	}
	return out
}

// markDelivered is how EVERY delivery path records that messages reached a session: the hooks, the typist and a
// wake. The store row is marked, then the injector forgets the ids and the card is published, so the held count,
// the envelope on the terminals row and the queued line in its peek drop at once and the board hears it over SSE.
// A path that marked the row and left the injector's held set standing is how a delivered message read as queued.
func (d *Daemon) markDelivered(taskID, via string, ids []string) error {
	if err := d.st.MarkDelivered(taskID, via, ids); err != nil {
		return err
	}
	for _, id := range ids {
		d.cycleHeld.Delete(id)
	}
	if d.pending != nil {
		d.pending.deliveredElsewhere(taskID, ids)
	}
	// An item's answer reaching its worker is a fact, and not yet a turn. See itemTurnStarted.
	for _, id := range ids {
		_, _ = d.st.ItemUnblockDelivered(id)
	}
	d.Publish(taskID)
	return nil
}

// heldForCycle is whether the operator's message asked to wait out a new-context cycle. In memory, so after a
// restart it goes like any other operator message.
func (d *Daemon) heldForCycle(msgID string) bool {
	_, ok := d.cycleHeld.Load(msgID)
	return ok
}

// takeMessages returns anything queued for a task and marks it delivered.
func (d *Daemon) takeMessages(taskID, via string) ([]*store.Message, error) {
	// HELD FOR A NEW CONTEXT. A hook delivery during the capture turn would put
	// the message into the context about to be cleared, and during the clear it
	// would be lost. It stays queued and the hooks after the wake carry it. See
	// newcontext.go.
	held := d.HoldingMessages(taskID)
	if held && d.FrozenForMove(taskID) {
		return nil, nil
	}
	msgs, err := d.st.PendingMessages(taskID)
	if err != nil || len(msgs) == 0 {
		return nil, err
	}
	if held {
		kept := msgs[:0:0]
		for _, m := range msgs {
			if m.FromHuman() && !d.heldForCycle(m.ID) {
				kept = append(kept, m)
			}
		}
		if msgs = kept; len(msgs) == 0 {
			return nil, nil
		}
	}
	// HELD FOR A DEPLOY: another agent's words wait for the wake, and the
	// operator's still go. See roomhold.go.
	if d.DeployHeld(taskID) || d.usageHeldID(taskID) {
		kept := msgs[:0:0]
		for _, m := range msgs {
			if m.FromPeer == "" {
				kept = append(kept, m)
			}
		}
		if msgs = kept; len(msgs) == 0 {
			return nil, nil
		}
	}
	// A peer message waiting to be typed stays for the typist. It waits for an
	// empty line and the end of the turn, and a hook that carried it mid-turn
	// would skip that wait. In memory, so after a restart, or once the terminal
	// is gone, the hooks deliver it as they always did. See docs/terminal/typing-race.md.
	if d.pending != nil {
		msgs = d.pending.withoutHeldPeers(taskID, msgs)
		if len(msgs) == 0 {
			return nil, nil
		}
	}
	// A message that waits for the turn is the Stop hook's. The permission hook
	// fires mid-turn, and carrying it there is the interruption `when: "done"`
	// asked not to have. See saywhen.go.
	escalated := map[string]time.Duration{}
	if via != "stop" {
		// One that has waited past escalate_held_after is carried like any other,
		// with a line in front of it. See escalate.go.
		kept := msgs[:0:0]
		for _, m := range msgs {
			if !m.WaitTurn {
				kept = append(kept, m)
			} else if d.heldAged(m.CreatedAt) {
				age := time.Since(m.CreatedAt)
				c := *m
				c.Text = escalationLine(age) + "\n" + m.Text
				kept = append(kept, &c)
				escalated[m.ID] = age
			}
		}
		if msgs = kept; len(msgs) == 0 {
			return nil, nil
		}
	}
	ids := messageIDs(msgs)
	if err := d.markDelivered(taskID, via, ids); err != nil {
		return nil, err
	}
	for _, m := range msgs {
		d.noteInContext(taskID, m.FromPeer, m.Text, "")
		if age, ok := escalated[m.ID]; ok {
			d.noteEscalated(taskID, m.ID, m.FromPeer, age)
		}
	}
	d.showHookMessages(taskID, msgs)
	log.Printf("[atrium] delivered %d message(s) to %s via the %s hook", len(msgs), taskID, via)
	return msgs, nil
}

// handleStop answers the Stop hook, which fires as a turn ends.
//
// This is the only way to reach a session sitting idle, because an idle
// session makes no tool calls for the permission hook to ride.
func (d *Daemon) handleStop(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Contract int    `json:"contract,omitempty"`
		Agent    string `json:"agent"`
		// The card the runner was launched on, which binds this report to it by
		// id. Empty from a hook older than the field, or a session atrium did
		// not launch.
		TaskID string `json:"task_id,omitempty"`
		// "dir" when Agent was made up from the directory. See
		// store.Observed.NameSource.
		NameSource string `json:"name_source,omitempty"`
		// The same two facts the permission and session hooks report. Without
		// the worktree this would register a card with no directory, and a
		// card is matched on more than its name: the session would show up
		// twice on the board under one name.
		Cwd    string `json:"cwd"`
		Resume string `json:"resume"`
		// Which runner is reporting. Register rewrites the card's runner, so
		// without this every codex card went back to claude on its first
		// turn ending. Empty from a hook older than the field, which keeps
		// the claude default it always had.
		Runner string `json:"runner,omitempty"`
		// The runner's own pid, so a Stop from a `claude` nested in the card's
		// shell is not taken for the card's. Zero from a hook older than the
		// field, which means unknown and is believed.
		PID int `json:"pid,omitempty"`
		// Whether there is a conversation behind that id yet. See the note on
		// SessionEvent.Resumable: an id with nothing written cannot be
		// resumed, and storing it loses the one that could.
		Resumable *bool `json:"resumable,omitempty"`
		// The Open Questions the turn ended on, read by the hook off the last
		// message. Only the questions travel. See docs/runtime/seen-design.md.
		Questions      []string `json:"questions,omitempty"`
		QuestionsBlock bool     `json:"questions_block,omitempty"`
		QuestionsKnown bool     `json:"questions_known,omitempty"`
		// The turn's prompt was only Claude Code's own. See store.TurnQuestions.Own.
		OwnTurn bool `json:"own_turn,omitempty"`
		// Set on the Stop that ends a turn a Stop hook continued. That turn
		// is over for good: the hook will not block on it whatever this says,
		// so nothing is taken off the queue for it. False from a hook older
		// than the field, which never posted such a Stop at all.
		StopHookActive bool `json:"stop_hook_active,omitempty"`
		// How many subagents the session left running in the background as this
		// turn ended. Zero from a hook older than the field, which is the old
		// behaviour. See turnPaused.
		SubagentsRunning int `json:"subagents_running,omitempty"`
		// How many other background tasks (shells, headless runs) were still
		// running. Unlike subagents these do not hold the card in running, but
		// they do hold the silent-stop alert. See stoppedSilently.
		BackgroundRunning int `json:"background_running,omitempty"`
	}
	w.Header().Set("Content-Type", "application/json")
	// Nothing to say. The subcommand turns this into empty output, which is
	// the documented way to let a turn end, and an empty object is the
	// smallest thing that parses on the way there.
	nothing := func() { _, _ = w.Write([]byte(`{}`)) }

	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		nothing()
		return
	}
	if strings.TrimSpace(in.Agent) == "" {
		nothing()
		return
	}

	in.Agent, in.NameSource = d.outsideName(in.Agent, in.NameSource, in.TaskID, in.Resume, in.PID)
	obs := observedFor(in.Agent)
	if in.Runner != "" {
		obs.Runner = in.Runner
	}
	if wt := observedCwd(in.Cwd); wt != "" {
		obs.Worktree = wt
	}
	// Which conversation this is, so a report with no pid knows whether the pid
	// on file is its own (r-011).
	obs.Resume = in.Resume
	obs.NameSource = in.NameSource
	var task *store.Task
	var err error
	bound := false
	if in.TaskID != "" {
		if t, gerr := d.st.Get(in.TaskID); gerr == nil {
			// A Stop from a nested session is not this card's turn ending, and
			// answering it as one would take the parent's queued message.
			if !d.ownsSession(t, in.PID) {
				log.Printf("[atrium] dropped a stop for %s from pid %s, which is not its runner "+
					"(a nested session?)", t.ID, logLine(in.PID))
				nothing()
				return
			}
			// Onto the card it was launched on, never a name lookup.
			if in.NameSource == store.NameFromDir {
				obs.WireName = ""
			}
			if task, err = d.st.Observe(t.ID, obs); err != nil {
				nothing()
				return
			}
			bound = true
		}
	}
	if task == nil {
		var created bool
		task, created, err = d.st.Register(obs)
		if err != nil {
			log.Printf("[atrium] dropped a stop from %s in %s: %v", logLine(in.Agent), logLine(in.Cwd), err)
			nothing()
			return
		}
		if created {
			d.defaultAlias(task.ID, "")
		}
	}
	// The id that lets this conversation be resumed later. Recorded here as
	// well as at session start, because a session atrium did not launch and
	// that started before the session hook was wired has no other moment where
	// it says so. Best effort: a turn must not fail over a resume id.
	// Same rule as the session hook: replaced only by an id known to name a
	// written conversation, or when there is nothing stored. See session.go.
	rejected := false
	if in.Resume != "" && in.Resume != task.ResumeID {
		written := in.Resumable != nil && *in.Resumable
		if written || task.ResumeID == "" {
			// A turn ending NEVER CHANGES a card's conversation to one no
			// SessionStart for that card announced. A `claude` nested in the
			// card's shell inherits its name and task id and ends turns of its
			// own, and its session is not the card's. The one exception is a card
			// nothing has spoken for and that holds nothing yet: a session that
			// began before the session hook was wired has no other way to say.
			announced := d.wasAnnounced(task.ID, in.Resume)
			bare := task.ResumeID == "" && !d.anyAnnounced(task.ID) && d.sup.Get(task.ID) == nil
			if !announced && !bare {
				rejected = true
				log.Printf("[atrium] a turn on %s named conversation %s, which no session start "+
					"announced for it, so the card keeps %q", task.ID, logLine(in.Resume), task.ResumeID)
			} else if err := d.claimResume(task, in.Resume, "stop hook", bound); err != nil {
				log.Printf("[atrium] could not record a resume id for %s: %v", task.ID, err)
			}
		}
	}

	// The turn ended, so it is the operator's move. This is the signal that
	// makes `needs input` mean anything: without it a session that finished
	// its turn stays in `running`, indistinguishable from one mid-build, and
	// the column that answers "which of these wants me" stays empty.
	//
	// Recorded whatever happens next, including when a message is about to send
	// the model back to work, since the message path sets it running again.
	//
	// Unless its subagents are still working, in which case the session is
	// waiting on them and not on the operator. See turnPaused.
	d.act.setBackground(task.ID, in.SubagentsRunning)
	d.act.setBackgroundWork(task.ID, in.BackgroundRunning)
	// A runner picked up from the pty host has now said what it is running, so idle parking may judge it.
	if run := d.sup.Get(task.ID); run != nil {
		run.ClearReattached()
	}
	// What the turn spent, read off its transcript once it settles. Every Stop
	// ends a row, the one a message is about to continue included. See usage.go.
	spent := *task
	if in.Resume != "" && !rejected {
		spent.ResumeID = in.Resume
	}
	d.usage.stopped(&spent)
	waitingOnSubagents := in.SubagentsRunning > 0
	if waitingOnSubagents {
		d.turnPaused(task.ID)
	} else {
		d.turnEnded(task.ID)
	}
	// This card has a Stop hook, so a message queued to it will arrive. Best
	// effort: a turn must not fail over bookkeeping.
	if task.StopHookSeenAt == nil {
		if err := d.st.SawHook(task.ID, store.HookStop); err != nil {
			log.Printf("[atrium] could not record the stop hook on %s: %v", task.ID, err)
		}
	}

	// A flagged Stop is never answered with a block, so its messages stay
	// queued for the next hook or the typist rather than being marked delivered
	// into an answer the hook throws away.
	var msgs []*store.Message
	if !in.StopHookActive {
		msgs, err = d.takeMessages(task.ID, "stop")
		if err == nil {
			d.itemCarried(task.ID, msgs)
		}
	} else {
		// The turn is over for good and the hook will not block, so what a hook was to carry is typed instead.
		d.reholdPending(task.ID)
	}
	if err != nil || len(msgs) == 0 {
		// Not over while a subagent is out. The Stop that follows its report
		// is the one that says the work ended.
		if waitingOnSubagents {
			nothing()
			return
		}
		// The turn really is over. An agent-launched card that said nothing
		// to its launcher is a silent stop, and the launcher hears about it
		// now. NEVER A BLOCK: this reports, it does not send the model back to
		// work. See a2a.go.
		d.silentStop(task.ID)
		// And it is a turn the operator has not seen. See seen.go.
		d.noteTurnForSeen(task.ID, store.TurnQuestions{
			Known: in.QuestionsKnown, Block: in.QuestionsBlock, List: in.Questions, Own: in.OwnTurn,
		}, d.launcherSeen(task.ID))
		nothing()
		return
	}
	// A Stop hook that blocks keeps the model going, with this as what it
	// should do next.
	out, err := json.Marshal(map[string]any{
		"decision": "block",
		"reason":   messageBanner(msgs, false),
	})
	if err != nil {
		nothing()
		return
	}
	// A blocked Stop sends the model back to work with the message as its
	// instruction, so the turn is not over after all.
	d.turnResumed(task.ID)
	d.clearCarriedWait(task.ID)
	d.usage.prompted(task.ID, messagesCause(msgs))
	d.Publish(task.ID)
	_, _ = w.Write(out)
}

// turnEnded moves a card to needs-input, because the agent stopped and nothing
// else will move until the operator says something.
//
// A card the operator put somewhere by hand stays put: paused, done and dead
// are all decisions, and a turn ending is not grounds to overrule one. A card
// waiting on a permission also stays, since that is a more specific answer to
// "what does this need" than needs-input is.
func (d *Daemon) turnEnded(taskID string) { d.turnEndedBecause(taskID, "") }

// turnEndedBecause is turnEnded with the KIND of ending.
//
// Two hooks land here and they do not mean the same thing, which the board
// could not previously tell:
//
//   - Stop fires when a turn ends. The agent ran out of things to do and will
//     sit there indefinitely, costing nothing.
//   - Notification fires when Claude Code is BLOCKED ON YOU. Somebody's work
//     has stopped until you answer.
//
// Both landed in `ready` and read identically, so a question asked two minutes
// ago sorted below twenty sessions that had merely finished overnight.
func (d *Daemon) turnEndedBecause(taskID, reason string) {
	// A codex card's usage limits are in its rollout, read once a turn.
	go d.codexRateLimits(taskID)
	// The late Stop a looks-idle guess was waiting for.
	d.looksIdleGone(taskID, "", "hook turn-end")
	// A peer message that waited out the turn retries about two seconds from
	// now, not at whatever interval its wait had reached. See peerMustWait.
	if d.pending != nil {
		d.pending.reset(taskID)
	}
	t, err := d.st.Get(taskID)
	if err != nil {
		return
	}
	d.usageTurnEnded(t)
	switch t.Status {
	case store.StatusRunning, store.StatusDead:
	default:
		// The column stays, but the turn still ended. The badge is a fact about
		// the process, not the card. A worker that reports done mid-turn gets
		// `thinking` back from the tool-end that follows the report, and this
		// Stop is the only thing left that can put it to idle.
		d.act.set(taskID, ActivityIdle, "")
		d.Publish(taskID)
		return
	}
	if err := d.st.SetStatusBecause(taskID, store.StatusNeedsInput, reason); err != nil {
		log.Printf("[atrium] turn ended for %s: %v", taskID, err)
		return
	}
	d.act.set(taskID, ActivityIdle, "")
	d.Publish(taskID)
}

// clearCarriedWait starts the next wait afresh, because a person or a peer gave the card new work. See store/waitcarry.go.
func (d *Daemon) clearCarriedWait(taskID string) {
	if err := d.st.ClearCarriedWait(taskID); err != nil {
		log.Printf("[atrium] clear carried wait on %s: %v", taskID, err)
	}
}

// turnPaused is a turn that ended with the session's own subagents still out.
//
// The runner is idle, so the badge says so and a peer message waiting on the
// turn may go. The CARD STAYS WHERE IT IS: each subagent's report wakes the
// session, and the Stop after the last one is the end of the work. Moving it
// to needs-input here rang the board once per reviewer in a review panel, all
// while the session was collecting the others.
func (d *Daemon) turnPaused(taskID string) {
	if d.pending != nil {
		d.pending.reset(taskID)
	}
	d.act.set(taskID, ActivityIdle, "")
	d.Publish(taskID)
}

// turnResumed moves a card back to running when the agent starts working
// again, which is what a prompt or a delivered message means.
func (d *Daemon) turnResumed(taskID string) {
	t, err := d.st.Get(taskID)
	if err != nil {
		return
	}
	// Only from waiting. A paused or finished card is where it was put, and a
	// permission request is answered through its own path.
	if t.Status != store.StatusNeedsInput {
		return
	}
	if err := d.st.SetStatus(taskID, store.StatusRunning); err != nil {
		log.Printf("[atrium] turn resumed for %s: %v", taskID, err)
		return
	}
	d.act.set(taskID, ActivityThinking, "")
	d.Publish(taskID)
}

// handleMessage queues something to say to a session.
func (d *Daemon) handleMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
		// From is the wire name of the session that sent this, when a session
		// did. Empty when the operator sent it through their own channel (the
		// board's message box). An empty From is delivered without attribution
		// rather than as a broken "from ": this endpoint carries both, and a
		// missing sender means the operator, never a failed send.
		From string `json:"from"`
		// When is `immediate` (the default) or `done`. See saywhen.go.
		When string `json:"when"`
		// Reply is a sender asking for an answer, not just a delivery. The
		// receiving card shows it owed until it answers. See saylog.go.
		Reply bool `json:"reply"`
		// Wake asks for a parked card to be resumed so this can be delivered.
		// Without it a say to a parked card is refused with nothing queued. The
		// operator's own say (no `from`) wakes it regardless.
		Wake bool `json:"wake"`
		// Kind is `fyi` or `needs`. See fyi.go.
		Kind string `json:"kind"`
		// Force types now when the typing gate cannot say the line is clear. See forcesay.go.
		Force bool `json:"force"`
		// AfterNewContext holds the operator's text through a new-context cycle as well, for the board's
		// compose box, which promises to send it when the new context is ready (u-053).
		AfterNewContext bool `json:"after_new_context"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		small.WriteJSONErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		small.WriteJSONErr(w, http.StatusBadRequest, fmt.Errorf("a message needs some text"))
		return
	}
	when, err := parseWhen(body.When)
	if err != nil {
		small.WriteJSONErr(w, http.StatusBadRequest, err)
		return
	}
	taskID := r.PathValue("id")
	from := strings.TrimSpace(body.From)
	// A RUNNING ITEM CARD SAYS NOTHING, by whichever door. See item.go.
	if d.itemSayRefused(from) {
		writeItemSayRefused(w)
		return
	}
	// A card that reports to a named card has its launcher resolved again before
	// this message can make it owe a report. See reportto.go.
	if from != "" {
		d.refreshLauncher(taskID)
	}
	// AN FYI TO A CARD THAT HOLDS ITS NOTICES waits for the end of that card's turn, and is never parked. See fyi.go.
	if parseKind(body.Kind) == KindFYI && !body.Reply {
		if target, err := d.st.Get(taskID); err == nil && fyiWaitsForTurn(from, target) {
			when = WhenDone
		}
	}
	waitTurn := d.waitsForTurn(taskID, when)
	// A PROMPT THE HUMAN TYPED AT THE BOARD RESETS WHAT IS OWED. The turn it starts is theirs, so when it ends
	// without a word to the launcher there is no nudge and no went-quiet notice. See stoppedSilently.
	if from == "" {
		if err := d.st.ClearOwed(taskID); err != nil {
			log.Printf("[atrium] could not clear what %s owes: %v", taskID, err)
		}
	}

	// A message from a session is peer traffic whichever door it came in by, so
	// it gets the peer bus's bounds. `atrium_say` arrives here rather than at
	// `/tell`, and without this a looping session could fill a queue through it.
	// The operator's own messages carry no `from` and stay unbounded.
	if from != "" {
		if !checkPeerText(w, strings.TrimSpace(body.Text), "a message needs some text") {
			return
		}
		if !d.peerLimit.allow(from) {
			small.WriteJSONErr(w, http.StatusTooManyRequests, fmt.Errorf(
				"%s has sent %d messages in the last minute, which is the limit",
				from, peerSendsPerMinute))
			return
		}
	}
	if from != "" {
		body.Text = withBoardLinkHints(body.Text)
	}

	// The say's record, for a message from a session. See saylog.go.
	trace, traced := sayTraceFrom(r.Context())
	var rec store.Say
	target, terr := d.st.Get(taskID)
	if terr == nil && from != "" {
		rec = sayRecordFor(from, target, trace, traced, "say", whenWord(waitTurn), body.Reply)
	}

	// PARKED comes before gone, see sayGate. The operator, or wake=true, resumes
	// the card and the text goes through the queue below, never typed. Anyone else
	// is refused with nothing queued.
	woke := false
	gate := sayOK
	var gated *store.Task
	if t, err := d.st.Get(taskID); err == nil {
		gated = t
		gate = d.sayGate(t)
	}
	// A CARD THAT MOVED: the words go on to where it went. See followMoved.
	if gate == sayMoved && gated != nil {
		end, err := d.followMoved(gated)
		switch {
		case err != nil:
			small.WriteJSONErr(w, http.StatusConflict, err)
			return
		case end.Live != nil:
			taskID, gated = end.Live.ID, end.Live
			gate = d.sayGate(gated)
		default:
			d.forwardMoved(r.Context(), w, from, end, body.Text, body.When, body.Kind, body.Reply, body.Wake)
			return
		}
	}
	// AN AGENT DOES NOT WAKE A CARD WHOSE ACCOUNT IS AT ITS LIMIT. The words are kept, and the reset wakes it.
	usageWhy := ""
	if from != "" && (gate == sayParked || gate == sayGone || gate == sayPaused) {
		usageWhy = d.usageHeldWhy(gated)
	}
	if usageWhy != "" {
		if gate == sayParked && (body.Wake || d.fromFamily(from, gated)) {
			d.usageWakeLater(gated)
		}
		body.Wake = false
	}
	if gate == sayParked && usageWhy == "" && (from == "" || body.Wake || d.fromFamily(from, gated)) {
		if err := d.unpark(taskID, wakeVia(from)); err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
		woke, gate = true, sayOK
	}
	// A DONE OR DEAD CARD WITH A CONVERSATION IS WOKEN BY WAKE, AND THE OPERATOR'S OWN WORDS WAKE IT TOO.
	if gate == sayGone && usageWhy == "" && gated != nil && resumable(gated) &&
		(from == "" || body.Wake || (parseKind(body.Kind) != KindFYI && d.fromFamily(from, gated))) {
		if err := d.wakeGone(taskID, wakeVia(from)); err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
		woke, gate = true, sayOK
	}
	// A PAUSED CARD IS WOKEN ONLY BY WAKE: the operator put it down, so an ordinary say does not undo that.
	if gate == sayPaused && gated != nil && body.Wake {
		if err := d.wakePaused(taskID, wakeVia(from)); err != nil {
			small.WriteJSONErr(w, http.StatusConflict, err)
			return
		}
		woke, gate = true, sayOK
	}
	// NOBODY TO READ IT NOW: KEPT ON THE CARD. Stored before the sender is answered, delivered the next time it runs.
	if gate == sayParked || gate == sayGone || gate == sayPaused {
		why := "it is parked"
		if gate == sayPaused {
			why = "it is paused. say it again with wake to resume it"
		}
		if gate == sayGone {
			why = "it has no running session"
			if body.Wake {
				why = "it has no conversation to resume"
			}
		}
		if usageWhy != "" {
			why = usageWhy
		}
		var km *store.Message
		var kerr error
		if from != "" {
			km, kerr = d.st.QueuePeerKind(taskID, body.Text, from, promptKind(body.Kind, body.Reply), false)
		} else {
			km, kerr = d.st.QueueMessage(taskID, body.Text)
		}
		if kerr != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, kerr)
			return
		}
		out := map[string]any{
			"delivered": "queued", "reachable": "kept", "id": km.ID, "warning": keptNote(gated, why),
			"when": whenWord(waitTurn),
		}
		if from != "" {
			rec.State, rec.MessageID = store.SayQueued, km.ID
			if id := d.recordSay(rec, body.Text); id != "" {
				out["say"] = id
			}
			out["via"] = rec.Via
			d.peerSaid(from, gated, body.Text, owedKind(body.Kind, body.Reply))
		}
		d.Publish(taskID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
		return
	}

	// A supervised runner has a terminal atrium owns, so the message is typed
	// straight in rather than waiting for a hook to carry it.
	//
	// UNLESS THERE IS A DIALOG ON THAT SCREEN. `Say` writes the text and then
	// writes Enter, and an Enter landing on a prompt answers it with whatever
	// option was highlighted. Nothing reports that: the operator sees a
	// message they sent, and separately a tool call approved by nobody.
	//
	// Only for a prompt atrium did not raise. While its own gate holds a
	// request the runner is blocked inside a hook and draws nothing, so there
	// is nothing on screen to hit. See `dialogRaised`.
	//
	// It falls through to the queue, which is where every message goes for an
	// unsupervised card anyway, so this is a delivery atrium already knows how
	// to make rather than a refusal.
	//
	// EVERYTHING THROUGH THE GATE, THE OPERATOR'S CHANNEL INCLUDED. This used to
	// type an operator message straight in with `Say`, on the reasoning that it
	// was the operator's own line. It is not only the operator who posts here: a
	// script, a session using the API, and `atrium_say` from something that is not
	// a session all arrive with no `from`, and one of them typed a slash command
	// into the middle of a line the operator was writing. `typeThroughGate` types only into
	// an empty, idle line under the input lock, and a closed gate falls to the
	// queue below, which retries on screen until the line clears.
	//
	// AND THROUGH THE TURN RULE, whoever sent it. Immediate is typed mid-turn.
	// Done, or a runner that does not take input mid-turn, waits for the turn to
	// end. See saywhen.go.
	//
	// NOT WHILE THE CARD IS IN A NEW-CONTEXT CYCLE: held in the queue below, and
	// delivered once the new session has read its handoff.
	//
	// NOR RIGHT AFTER A WAKE: the woken card gets its text through the ordinary
	// queued path, whose hook delivery lands after the session has started.
	//
	// NOR FROM ANOTHER AGENT WHILE THE CARD IS HELD FOR A DEPLOY. The operator's
	// words still go. See roomhold.go.
	cycleHeld := from == "" && body.AfterNewContext && d.HoldingMessages(taskID)
	holding := d.HoldingFrom(taskID, from) || cycleHeld || d.stop.stopping()
	// FORCE: types now, past the typing gate and the turn rule. Only a dialog or a new-context cycle refuses it, and
	// it says so rather than queueing, because the sender asked for now.
	if body.Force && gate == sayOK && !woke {
		var recp *store.Say
		if from != "" && terr == nil {
			recp = &rec
		}
		if d.forceSay(w, taskID, from, body.Text, promptKind(body.Kind, body.Reply), body.Kind, body.Reply, holding, waitTurn, recp, target) {
			return
		}
	}
	byHooks := d.carriedByHooks(taskID, waitTurn)
	if _, waking := d.kept.Load(taskID); waking {
		woke = true
	}
	if run := d.sup.Get(taskID); run != nil && !holding && !woke && !byHooks && !d.act.dialogOpen(taskID) && !d.turnHolds(taskID, waitTurn) {
		wrote, err := d.typeThroughGate(run, taskID, from, body.Text)
		if err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
		if wrote {
			ev := map[string]any{"text": body.Text, "via": "terminal"}
			if from != "" {
				ev["from_peer"] = from
			}
			if k := promptKind(body.Kind, body.Reply); k != "" {
				ev["kind"] = k
			}
			if err := d.st.AppendEvent(taskID, store.EventPrompted, ev); err != nil {
				small.WriteJSONErr(w, http.StatusInternalServerError, err)
				return
			}
			d.askAnswered(taskID, "the operator")
			d.noteInContext(taskID, from, body.Text, promptKind(body.Kind, body.Reply))
			if target, err := d.st.Get(taskID); err == nil {
				d.peerSaid(from, target, body.Text, owedKind(body.Kind, body.Reply))
			}
			if from == "" {
				d.seenAnswered(taskID, store.SeenMessage)
			}
			d.Publish(taskID)
			out := map[string]any{"delivered": "terminal", "when": whenWord(waitTurn)}
			if from != "" && terr == nil {
				rec.State, rec.Channel = store.SayDelivered, store.SayViaTerminal
				if id := d.recordSay(rec, body.Text); id != "" {
					out["say"] = id
				}
				out["via"] = rec.Via
				d.saySettled(from, target)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		// A part written line or a keystroke in the last two seconds: nothing
		// was written. Fall through to the queue. A message that waits for the
		// turn skips the write mid-turn and lands here too.
	}

	// A peer message carries its sender so the delivery banner can attribute it
	// to that session and not to the operator. QueueFromPeer is a separate call
	// on purpose: a message that claims the operator's authority when a peer sent
	// it is the one mistake the envelope exists to prevent. Empty from stays the
	// operator's own channel.
	var m *store.Message
	kind := promptKind(body.Kind, body.Reply)
	switch {
	case waitTurn, from != "":
		m, err = d.st.QueuePeerKind(taskID, body.Text, from, kind, waitTurn)
	default:
		m, err = d.st.QueueMessage(taskID, body.Text)
	}
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	if cycleHeld {
		d.cycleHeld.Store(m.ID, true)
	}
	// Only once the message is somewhere. The operator saying something to a
	// card that asked a question IS the answer to it, through the other
	// channel, and a card left holding an answered question makes the one
	// signal that says "somebody still owes this session something" mean
	// nothing. See askAnswered in help.go.
	//
	// EVERY outstanding question, not just the one the card is drawing. A
	// message is not addressed to a particular question, so there is no honest
	// way to pick one, and leaving the rest standing would leave the card
	// asking things the operator has already been told about. A peer's answer
	// is the opposite and settles only what that peer was asked.
	d.askAnswered(taskID, "the operator")
	// A peer's message is not the operator reading the turn. See docs/runtime/seen-design.md.
	if from == "" {
		d.seenAnswered(taskID, store.SeenMessage)
	}
	d.Publish(taskID)
	// A queued message keeps trying to type in on the same backoff as the bus,
	// whoever sent it, so it lands the moment the line clears. See
	// pendinginject.go.
	if !byHooks || cycleHeld {
		d.deferPeerInjection(taskID, m.ID, from, body.Text, kind, waitTurn)
	}

	// SAY WHETHER IT WILL EVER ARRIVE. A queued message is only as good as the
	// hook that drains it, and a card whose runner has none (a gemini session
	// atrium does not own, a claude session with no hooks installed) holds the
	// message forever while the sender is told `queued`. It is still queued,
	// because the card may be relaunched under atrium, but the sender hears
	// the truth and what to do instead. See docs/runtime/a2a-reliability-design.md.
	out := map[string]any{"delivered": "queued", "id": m.ID, "when": whenWord(waitTurn)}
	if from != "" && terr == nil {
		rec.State, rec.MessageID = store.SayQueued, m.ID
		if id := d.recordSay(rec, body.Text); id != "" {
			out["say"] = id
		}
		out["via"] = rec.Via
		d.saySettled(from, target)
	}
	if target, err := d.st.Get(taskID); err == nil {
		d.peerSaid(from, target, body.Text, owedKind(body.Kind, body.Reply))
		reach, why := d.reachability(target)
		if byHooks && reach == ReachTyped {
			// Not typed and not going to be: the hook that carries it is the route, so say that.
			reach = ReachHook
		}
		out["delivered"] = deliveredWord(reach)
		out["reachable"] = reach
		if why != "" {
			out["warning"] = why
		} else if waitTurn {
			if why := d.turnReachWarning(target); why != "" {
				out["warning"] = why
			}
		}
	}
	if _, has := out["warning"]; !has && d.sup.Get(taskID) == nil && !d.act.midTurn(taskID) {
		out["warning"] = idleUnownedNote
	}
	if woke {
		out["resumed"] = true
		out["warning"] = wokeNote
	}
	if holding {
		// Queued, never typed, whatever the hooks report about reach.
		out["delivered"] = "queued"
		out["warning"] = cycle.NewContextHoldNote
		if !d.HoldingMessages(taskID) {
			out["warning"] = d.DeployHoldNote()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// handleSendNote turns a card's note into one message and clears it.
//
// One message rather than one per line, because the whole reason a note exists
// is that three things thought of during a long turn should arrive as one
// instruction rather than three interruptions.
//
// Cleared only after it is safely somewhere else, so a failure leaves what you
// wrote where you can still see it. Losing a paragraph you typed because a
// send failed is the one outcome this must not have.
func (d *Daemon) handleSendNote(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("id")
	task, err := d.st.Get(taskID)
	if err != nil {
		small.WriteJSONErr(w, http.StatusNotFound, err)
		return
	}
	note := strings.TrimSpace(task.Note)
	if note == "" {
		small.WriteJSONErr(w, http.StatusBadRequest, small.ErrString("there is nothing written down to send"))
		return
	}

	// An optional body naming `when`, the same as a message. No body is the
	// default, immediate.
	var body struct {
		When string `json:"when"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil && err != io.EOF {
			small.WriteJSONErr(w, http.StatusBadRequest, err)
			return
		}
	}
	when, err := parseWhen(body.When)
	if err != nil {
		small.WriteJSONErr(w, http.StatusBadRequest, err)
		return
	}
	waitTurn := d.waitsForTurn(taskID, when)

	delivered := "queued"
	// Queued rather than typed while a dialog is on that screen, or while the
	// operator's line is part written, or mid-turn for a note that waits for
	// the turn. Same gate as `handleMessage` above.
	typed := false
	if run := d.sup.Get(taskID); run != nil && !d.act.dialogOpen(taskID) && !d.turnHolds(taskID, waitTurn) {
		var err error
		if typed, err = d.typeThroughGate(run, taskID, "", note); err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if typed {
		if err := d.st.AppendEvent(taskID, store.EventPrompted, map[string]any{
			"text": note, "via": "terminal", "from": "note",
		}); err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
		delivered = "terminal"
	} else {
		queue := d.st.QueueMessage
		if waitTurn {
			queue = func(id, text string) (*store.Message, error) { return d.st.QueueAfterTurn(id, text, "") }
		}
		m, err := queue(taskID, note)
		if err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
		d.deferPeerInjection(taskID, m.ID, "", note, "", waitTurn)
	}

	// The note reached the session, so a question it had outstanding has been
	// answered through the operator's channel. Same rule as handleMessage.
	d.askAnswered(taskID, "the operator")
	d.seenAnswered(taskID, store.SeenMessage)

	// Only now.
	if err := d.st.SetNote(taskID, ""); err != nil {
		// The message went. Saying so and leaving the note behind is better
		// than reporting a failure for something that already happened, and
		// the worst case is sending it twice, which you can see.
		log.Printf("[atrium] sent the note on %s but could not clear it: %v", taskID, err)
	}
	d.Publish(taskID)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"delivered": delivered, "when": whenWord(waitTurn)})
}

// typeThroughGate types text into a runner's terminal and submits it, but only
// when the operator's line is empty and the keyboard has been quiet for
// `peerGateIdle`. It reports whether it wrote anything. A closed gate writes
// nothing and the caller queues.
//
// ONE GATE FOR EVERY AUTOMATED WRITE. A peer's text carries its banner. The
// operator's channel, a note and an action carry none, so a slash command still
// reaches the runner as one.
func (d *Daemon) typeThroughGate(run Runner, taskID, from, text string) (bool, error) {
	banner := ""
	if from != "" {
		banner = peerBanner(from)
	}
	wrote, err := d.typeLabelledGuardedAs(run, taskID, banner, text, nil, "")
	// The operator's own is seen as a prompt, where it is recorded. A peer's is recorded here.
	if wrote && err == nil && from != "" {
		d.noteDelivery(taskID, from, store.DeliveryKind(from, ""))
	}
	return wrote, err
}

// typeLabelledThroughGate is typeThroughGate with the label given whole, for
// text that is not a peer's but is not the operator's either. See atriumLabel.
func (d *Daemon) typeLabelledThroughGate(run Runner, taskID, banner, text string) (bool, error) {
	return d.typeLabelledGuarded(run, taskID, banner, text, nil)
}

// typeLabelledGuarded is typeLabelledThroughGate with one more check, run under
// the input lock at the moment of writing. See `runner.injectPeerIf`.
func (d *Daemon) typeLabelledGuarded(run Runner, taskID, banner, text string, ok func() bool) (bool, error) {
	return d.typeLabelledGuardedAs(run, taskID, banner, text, ok, bannerKind(banner))
}

// typeLabelledGuardedAs is typeLabelledGuarded that records the delivery under kind when it wrote, and records
// nothing for an empty one. See turncost.go.
func (d *Daemon) typeLabelledGuardedAs(run Runner, taskID, banner, text string, ok func() bool, kind string) (bool, error) {
	wrote, err := d.typePayload(run, taskID, banner, text, ok)
	if wrote && err == nil && kind != "" && kind != store.DeliveryOperator {
		d.noteDelivery(taskID, "atrium", kind)
	}
	return wrote, err
}

func (d *Daemon) typePayload(run Runner, taskID, banner, text string, ok func() bool) (bool, error) {
	payload := text
	if d.bracketedPasteFor(taskID, false) {
		payload = screen.BracketedPaste(text)
	}
	return run.InjectPeerIf(banner, payload, ok)
}

// observedCwd is a hook's cwd as a card's worktree, in forward slashes. A share is never one, because every later Stat
// of it would open SMB to that host, and neither is a path that climbs with "..", which no runner reports.
func observedCwd(cwd string) string {
	if cwd == "" || safepath.Network(cwd) {
		return ""
	}
	if strings.Contains(cwd, "..") {
		return ""
	}
	return strings.ReplaceAll(cwd, `\`, "/")
}
