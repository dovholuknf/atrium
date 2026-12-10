package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/guard"
	"github.com/spf13/cobra"
)

// A turn ending, reported to the board.
//
// This is Claude Code's Stop hook, and it is the only way to reach a session
// that is sitting idle. A message queued for a busy session rides its next
// tool call, because a busy session makes them constantly. An idle session
// makes none at all, which is exactly when you most want to reach it.
//
// It is also what makes the `needs input` column mean anything. Without it a
// session that finished its turn stays in `running`, indistinguishable from
// one halfway through a build, and the column that answers "which of these
// wants me" stays empty.
//
// Unlike every other atrium hook this one WRITES to stdout, because that is
// how a Stop hook says anything. Which makes it the one hook that can do real
// damage, and the reason it was left unwired for so long: a Stop hook that
// blocks tells the model to keep going, so a broken one is a session that will
// not stop. Three things hold that line, and none of them may be removed:
//
//   - Every failure prints `{"continue":true}` and exits 0. Unreachable
//     daemon, timeout, garbage response, unparseable stdin: all of them end
//     the turn normally. Silence or a non-zero exit is the failure mode that
//     hangs a session. An unreachable daemon also says so in a systemMessage,
//     which never blocks.
//   - `stop_hook_active` is honored. Claude Code sets it when the turn is
//     already running because a Stop hook blocked it. Blocking again on that
//     pass is an infinite loop, so this refuses to. That Stop is still
//     posted, flagged, so the room hears the turn end.
//   - The daemon's answer is passed through only when it parses and only when
//     it is one of the two shapes a Stop hook may return. Anything else is
//     treated as nothing to say.

// turnInput is the part of Claude Code's Stop payload this reads.
type turnInput struct {
	CWD       string `json:"cwd"`
	SessionID string `json:"session_id"`
	// StopHookActive is set when this turn is only still running because a
	// Stop hook blocked the last one. Blocking again would never terminate.
	StopHookActive bool `json:"stop_hook_active"`
	// LoopCount is cursor's stop_hook_active: how many stops in a row a hook has already continued.
	LoopCount int `json:"loop_count"`
	// TranscriptPath is where this conversation is being written, which is
	// what makes its id worth storing. See hasTranscript in session.go.
	TranscriptPath string `json:"transcript_path"`
	// HookEventName is which hook this payload came from.
	//
	// A SUBAGENT ENDING IS NOT A TURN ENDING, and without this they are the
	// same event. A subagent is a session of its own: it runs under the same
	// settings, in the same directory, under the same `ATRIUM_AGENT_NAME`, and
	// the name is how every hook here says which card it belongs to. So the
	// end of a subagent arrives looking exactly like the end of the turn that
	// spawned it, the card goes to `ready`, and the board rings to say an
	// agent wants you while the agent is still working.
	//
	// The count of running subagents is kept by its own pair of hooks and is
	// unaffected. This only decides whether a card is reported as finished.
	//
	// Empty is treated as a turn ending, because a runner that does not send
	// the field is every runner this was written for.
	HookEventName string `json:"hook_event_name"`
	// LastAssistantMessage is the text of the turn's last message, which recent
	// Claude Code puts in the Stop payload. Read for its Open Questions block
	// and nothing else. See turnquestions.go.
	LastAssistantMessage string `json:"last_assistant_message"`
	// BackgroundTasks is what this session still has running as its turn ends.
	//
	// A SUBAGENT STARTED IN THE BACKGROUND OUTLIVES THE TURN THAT STARTED IT. The
	// parent launches three reviewers, says "waiting on them", and its own Stop
	// fires with all three still working. Each one's report then wakes the
	// parent, which reads it and stops again. Every one of those Stops is the
	// parent's, named `Stop`, so HookEventName lets them through, and each used
	// to ring the board to say the card wanted you. Claude Code lists the ones
	// still going here, which is the only place that says the turn is not the
	// end of the work.
	BackgroundTasks []backgroundTask `json:"background_tasks"`
}

// backgroundTask is one entry of a Stop payload's `background_tasks`.
type backgroundTask struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

// runningSubagents counts the subagents a turn ended with still at work.
//
// Subagents only. A background shell is a dev server as often as a build, and a
// session that left one up and stopped is waiting on you. A subagent is going
// to report back to this session, which is going to carry on.
func runningSubagents(tasks []backgroundTask) int {
	n := 0
	for _, t := range tasks {
		if strings.EqualFold(t.Type, "subagent") && strings.EqualFold(t.Status, "running") {
			n++
		}
	}
	return n
}

// runningOther counts the running background tasks that are not subagents.
//
// These do not keep the card in running: a shell may be a dev server, and a
// session that left one up and stopped is waiting on you. They only hold the
// daemon's STUCK alert, because a worker that ended its turn on five test runs
// is waiting on them and not silent. The type names are Claude Code's and not
// listed here, so anything running that is not a subagent counts.
func runningOther(tasks []backgroundTask) int {
	n := 0
	for _, t := range tasks {
		if !strings.EqualFold(t.Type, "subagent") && strings.EqualFold(t.Status, "running") {
			n++
		}
	}
	return n
}

// keepGoing is what a Stop hook says when it has nothing to say: NOTHING.
//
// Empty output with exit 0 is the documented way to let a turn end. This used
// to print `{"continue":true}`, which is not documented for a Stop hook and
// was inferred from the shape of the other hooks. It appeared to work, which
// is the problem with inferring: the failure mode of a Stop hook getting this
// wrong is a session that will not stop, and that is not a thing to be
// approximately right about.
//
// Written on every path that is not a deliberate block, including every error
// path.
const keepGoing = ``

func newTurn() *cobra.Command {
	var event, name, hubURL, runner string
	c := &cobra.Command{
		Use:   "turn",
		Short: "Report that a turn ended. Run by a harness, not by hand.",
		Long: "Claude Code's Stop hook. Posts to the daemon and writes the answer to stdout, " +
			"which is how a queued message reaches a session that is sitting idle.\n\n" +
			"It never fails a session: whatever goes wrong, it prints a plain continue and exits 0.\n\n" +
			"Register it as a Stop hook in settings.json. The board does not offer to install this " +
			"one, because a Stop hook that blocks makes a session keep working and a wrong one is a " +
			"session that will not stop.",
		SilenceUsage:  true,
		SilenceErrors: true,
		// See newHook: an unknown flag is not a reason to fail a session.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		Annotations:        map[string]string{runnerHook: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if borrowedByCursor(runner) {
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), turnEnded(hubURL, event, name, runner))
			return nil
		},
	}
	c.Flags().StringVar(&event, "event", "end", "end (the only event today)")
	c.Flags().StringVar(&name, "name", "", "what this session calls itself (default: the directory name)")
	c.Flags().StringVar(&hubURL, "url", "", "atrium agent address (default: $ATRIUM_HUB_URL or localhost:7777)")
	// Codex's Stop line carries it. Sent, because the daemon re-registers the
	// card on a turn ending, and a card that said nothing went back to claude.
	c.Flags().StringVar(&runner, "runner", "",
		"which harness is reporting (default: $ATRIUM_RUNNER, then claude)")
	return c
}

// turnEnded posts the end of a turn and returns exactly what should go to
// stdout. It has no error return on purpose: there is no failure this may
// report, only one it must absorb.
func turnEnded(hubURL, event, name, runner string) string {
	start := time.Now()
	if strings.EqualFold(os.Getenv("ATRIUM_PERM_GATE"), "off") {
		return keepGoing
	}
	switch strings.ToLower(strings.TrimSpace(event)) {
	case "end", "stop", "turn-end":
	default:
		return keepGoing
	}

	var in turnInput
	if raw := readStdin(); len(raw) > 0 {
		// Unparseable stdin is not fatal for the other hooks, which still know
		// which event fired. Here it is: without the payload there is no way
		// to know whether this pass is already inside a blocked turn, and
		// guessing wrong is the loop.
		if err := json.Unmarshal(raw, &in); err != nil {
			return keepGoing
		}
	}
	in.StopHookActive = in.StopHookActive || in.LoopCount > 0
	// A subagent finishing is not this session finishing. See HookEventName.
	// Anything that names itself and does not name `Stop` is left alone, which
	// covers `SubagentStop` and anything a future runner adds, and `keepGoing`
	// is the right answer for all of them: it is what a Stop hook says when it
	// has nothing to say.
	if in.HookEventName != "" && !strings.EqualFold(in.HookEventName, "Stop") && !strings.EqualFold(in.HookEventName, "AfterAgent") {
		return keepGoing
	}

	// The reply guard, checked here where the message is, so the message never
	// leaves this process. A block is answered without posting: the turn is
	// going on, so the room is not told it ended.
	if out := replyGuard(in, guard.OSEnv{}); out != keepGoing {
		return out
	}
	if out := cardLinkGuard(in); out != keepGoing {
		return out
	}

	cwd := in.CWD
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	// The same name the permission and session hooks use. All three have to
	// agree or one session appears on the board three times.
	agent, nameSource := hookAgent(name, cwd)
	if agent == "" {
		return keepGoing
	}

	// Only the questions leave this process, never the message they came from.
	questions, block, known := turnQuestions(in)
	body, err := json.Marshal(map[string]any{
		"agent":       agent,
		"name_source": nameSource,
		"task_id":     os.Getenv("ATRIUM_TASK_ID"),
		"runner":      whichRunner(runner),
		// The runner's own pid, so the daemon can tell a nested `claude`'s Stop
		// from the card's. Zero when it cannot be found, which is believed.
		"pid":             boundedRunnerPID(start),
		"cwd":             filepath.ToSlash(cwd),
		"resume":          in.SessionID,
		"resumable":       hasTranscript(in.TranscriptPath),
		"questions":       questions,
		"questions_block": block,
		"questions_known": known,
		// A turn Claude Code started itself, which rings nobody. See ownTurn.
		"own_turn": ownTurn(in.TranscriptPath),
		// Sent so the room hears this turn end, and knows not to answer it
		// with a block. What it answers is ignored anyway. See below.
		"stop_hook_active": in.StopHookActive,
		// How many of its subagents are still working. See BackgroundTasks.
		"subagents_running": runningSubagents(in.BackgroundTasks),
		// Shells and headless runs the turn left going. See runningOther.
		"background_running": runningOther(in.BackgroundTasks),
	})
	if err != nil {
		return keepGoing
	}

	addr, src := hubAddressFrom(hubURL)
	if src == hubSourceDefault {
		return keepGoing
	}
	resp, err := postStop(addr, body, start)
	if err != nil {
		// A systemMessage alone never blocks, so the turn still ends.
		return string(hookWarning("Stop", runner, unreachable("turn --event end", addr, err)))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return keepGoing
	}
	// Already going round once. Whatever the daemon would say, saying it again
	// starts a turn that ends by asking for another turn. Checked after the post
	// and not before it: the turn a Stop hook continued still ends, and a room
	// that never hears so leaves the card running with nobody told.
	if in.StopHookActive {
		return keepGoing
	}
	return turnAnswer(resp.Body)
}

// boundedRunnerPID is runnerPID given a third of what is left of the hook budget, since the process walk is slow on a
// loaded Windows machine and the daemon takes a zero pid as unknown.
func boundedRunnerPID(start time.Time) int {
	got := make(chan int, 1)
	go func() { got <- runnerPID() }()
	select {
	case pid := <-got:
		return pid
	case <-time.After(hookLeft(start) / 3):
		return 0
	}
}

// postStop posts the turn end, again while the room refuses the connection, as a restart does, inside the hook
// budget. Only a refused dial is retried, since the room never saw that request and a second turn end is not one.
func postStop(addr string, body []byte, start time.Time) (*http.Response, error) {
	deadline := time.Now().Add(permRetryFor())
	if budget := start.Add(hookBudget); budget.Before(deadline) {
		deadline = budget
	}
	for {
		resp, err := hookClient(hookLeft(start)).Post(addr+"/stop", "application/json", bytes.NewReader(body))
		if err == nil || !dialRefused(err) || !time.Now().Add(permRetryEvery()).Before(deadline) {
			return resp, err
		}
		time.Sleep(permRetryEvery())
	}
}

// dialRefused is a connection that never opened, so the request was never sent.
func dialRefused(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// turnAnswer reads the daemon's reply and returns what may safely be printed.
//
// Passed through rather than re-marshalled, so the daemon stays the one place
// that decides what a Stop hook says. Validated rather than trusted, because
// the thing being handed to Claude Code here is the instruction to keep
// working: a truncated read or a proxy's error page must not become one.
func turnAnswer(r io.Reader) string {
	raw, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil || len(raw) == 0 {
		return keepGoing
	}
	var out struct {
		Continue *bool  `json:"continue"`
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return keepGoing
	}
	// A block with nothing to say is not a block. It would stop the turn from
	// ending and give the model no reason it should not have.
	if out.Decision == "block" && strings.TrimSpace(out.Reason) != "" {
		return string(raw)
	}
	return keepGoing
}
