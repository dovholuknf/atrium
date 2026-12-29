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

// Claude Code's Stop hook: a turn ending, reported to the board. It is the only way to reach an idle session, and what
// moves a card to needs-input. A message waiting for the session is returned as a block, which continues the turn.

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
	// HookEventName is which hook this payload came from. A subagent runs under the same name and directory, so its end
	// would otherwise look like this session's.
	HookEventName string `json:"hook_event_name"`
	// LastAssistantMessage is the text of the turn's last message. Read for its Open Questions block (turnquestions.go)
	// and by the reply guard (turn_reply.go).
	LastAssistantMessage string `json:"last_assistant_message"`
	// BackgroundTasks is what this session still has running as its turn ends. A subagent in the background outlives
	// the turn and wakes the parent, so a Stop with one still working is not the session waiting on you.
	BackgroundTasks []backgroundTask `json:"background_tasks"`
}

// backgroundTask is one entry of a Stop payload's `background_tasks`.
type backgroundTask struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

// runningSubagents counts the subagents a turn ended with still at work. Not background shells: one is as often a dev
// server.
func runningSubagents(tasks []backgroundTask) int {
	n := 0
	for _, t := range tasks {
		if strings.EqualFold(t.Type, "subagent") && strings.EqualFold(t.Status, "running") {
			n++
		}
	}
	return n
}

// runningOther counts the running background tasks that are not subagents. They only hold the daemon's stuck alert, not
// the card in running.
func runningOther(tasks []backgroundTask) int {
	n := 0
	for _, t := range tasks {
		if !strings.EqualFold(t.Type, "subagent") && strings.EqualFold(t.Status, "running") {
			n++
		}
	}
	return n
}

// keepGoing is what a Stop hook says to let a turn end: nothing, with exit 0.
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

// turnEnded posts the end of a turn and returns what goes to stdout. No error return: every failure is absorbed.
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
		// Without the payload there is no way to know whether this turn is already a blocked one, and blocking again
		// would loop.
		if err := json.Unmarshal(raw, &in); err != nil {
			return keepGoing
		}
	}
	in.StopHookActive = in.StopHookActive || in.LoopCount > 0
	// A subagent finishing is not this session finishing. Any other named event is left alone too.
	if in.HookEventName != "" && !strings.EqualFold(in.HookEventName, "Stop") && !strings.EqualFold(in.HookEventName, "AfterAgent") {
		return keepGoing
	}

	// Checked here, so the message never leaves this process. A block is not posted, because the turn goes on.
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
	// Already going round once, and blocking again would never end. Checked after the post, because the continued turn
	// did end.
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

// turnAnswer reads the daemon's reply and returns what may safely be printed. Validated, since a truncated read or an
// error page must not become an instruction to keep working.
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
