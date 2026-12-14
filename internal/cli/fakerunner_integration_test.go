//go:build integration

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/claudeconf"
	"github.com/dovholuknf/atrium/internal/base/testguard"
	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/roomstats"
	"github.com/dovholuknf/atrium/internal/runnerprofile"
	"github.com/dovholuknf/atrium/internal/store"
)

// fakeExe is the binary path written into the scratch hooks file. It is never
// executed: the command's first word is dropped and the rest runs in-process.
const fakeExe = "/opt/atrium/bin/atrium"

// step is one hook a session fires, and what the card should say after it.
type step struct {
	hook    string
	payload map[string]any
	// status is the card's column afterwards, activity its badge. "-" for
	// activity means no badge at all.
	status, activity, tool string
}

// runnerShape is how one runner spells its payloads.
type runnerShape struct {
	target claudeconf.Target
	// prompt and result are the two field names that differ between runners.
	prompt, result string
	// rename maps claude's hook names to the runner's own, nil when they are the same.
	rename map[string]string
}

var runnerShapes = []runnerShape{
	{target: claudeconf.Claude, prompt: "user_input", result: "tool_result"},
	// Measured against codex-cli 0.153.2: a shell call arrives as `Bash`, the
	// prompt as `prompt`, the result as `tool_response`.
	{target: claudeconf.Codex, prompt: "prompt", result: "tool_response"},
	// Measured against copilot 1.0.115: claude's event names bring claude's fields, a read arrives as `Read`, a shell
	// call as `Bash`.
	{target: claudeconf.Copilot, prompt: "prompt", result: "tool_response"},
	// Measured against qwen 0.27.3's hooks doc and bundle: claude's names and payloads, a `prompt` and a `tool_response`.
	{target: claudeconf.Qwen, prompt: "prompt", result: "tool_response"},
	// gemini 0.71.1: its own event names over claude's payload fields. A permission ask is only a Notification.
	{target: claudeconf.Gemini, prompt: "prompt", result: "tool_response", rename: map[string]string{
		"UserPromptSubmit": "BeforeAgent", "PreToolUse": "BeforeTool", "PostToolUse": "AfterTool", "Stop": "AfterAgent"}},
}

// sessionSteps is one whole session: open, one prompt, one tool, the turn
// ending, and the session closing.
func sessionSteps(r runnerShape, cwd, transcript string) []step {
	base := func(hook string, extra map[string]any) map[string]any {
		m := map[string]any{
			"session_id": "fake-" + r.target.ID, "cwd": cwd,
			"transcript_path": transcript, "hook_event_name": hook,
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	steps := []step{
		// A session that just opened is waiting for its first prompt.
		{hook: "SessionStart", payload: base("SessionStart", map[string]any{"source": "startup"}),
			status: store.StatusNeedsInput, activity: "-"},
		{hook: "UserPromptSubmit", payload: base("UserPromptSubmit", map[string]any{r.prompt: "list the files"}),
			status: store.StatusRunning, activity: daemon.ActivityThinking},
		{hook: "PreToolUse", payload: base("PreToolUse", map[string]any{
			"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}, "tool_use_id": "call-1"}),
			status: store.StatusRunning, activity: daemon.ActivityTool, tool: "Bash"},
		{hook: "PostToolUse", payload: base("PostToolUse", map[string]any{
			"tool_name": "Bash", "tool_use_id": "call-1", r.result: "a.txt"}),
			status: store.StatusRunning, activity: daemon.ActivityThinking},
		{hook: "Stop", payload: base("Stop", map[string]any{"stop_hook_active": false}),
			status: store.StatusNeedsInput, activity: daemon.ActivityIdle},
		{hook: "SessionEnd", payload: base("SessionEnd", map[string]any{"reason": "prompt_input_exit"}),
			status: store.StatusDone, activity: "-"},
	}
	for i, st := range steps {
		if to, ok := r.rename[st.hook]; ok {
			st.hook = to
			st.payload["hook_event_name"] = to
			steps[i] = st
		}
	}
	return steps
}

func TestFakeRunnerDrivesTheCardThroughEveryHook(t *testing.T) {
	for _, r := range runnerShapes {
		t.Run(r.target.ID, func(t *testing.T) {
			scratch := t.TempDir() // made first, so it is removed after the daemon has stopped writing into it
			agentAddr, humanAddr := startTestDaemon(t)
			for _, k := range []string{"ATRIUM_AGENT_NAME", "ATRIUM_TASK_ID", "ATRIUM_RUNNER", "ATRIUM_PERM_GATE"} {
				t.Setenv(k, "")
			}
			t.Setenv("ATRIUM_HUB_URL", "http://"+agentAddr)

			commands := installedCommands(t, r.target)
			cwd := filepath.Join(scratch, "fake-"+r.target.ID)
			if err := os.MkdirAll(cwd, 0o755); err != nil {
				t.Fatal(err)
			}
			transcript := filepath.Join(cwd, "transcript.jsonl")
			if err := os.WriteFile(transcript, []byte("{}\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			for _, s := range sessionSteps(r, cwd, transcript) {
				cmds := commands[s.hook]
				if len(cmds) == 0 {
					t.Fatalf("atrium wrote no %s hook for %s", s.hook, r.target.ID)
				}
				raw, _ := json.Marshal(s.payload)
				for _, c := range cmds {
					if code := runHookLine(t, c, string(raw)); code != 0 {
						t.Fatalf("%s: %q exited %d", s.hook, c, code)
					}
				}
				assertCard(t, humanAddr, filepath.Base(cwd), r.target.ID, s)
			}
		})
	}
}

// A message delivered at turn end continues the turn, and the Stop that ends
// the continued turn carries `stop_hook_active`. That Stop still reaches the
// room, so the card goes back to needs-input instead of staying running.
func TestFakeRunnerContinuedTurnStillEnds(t *testing.T) {
	for _, r := range runnerShapes {
		if r.rename != nil {
			continue
		}
		t.Run(r.target.ID, func(t *testing.T) {
			scratch := t.TempDir() // made first, so it is removed after the daemon has stopped writing into it
			agentAddr, humanAddr := startTestDaemon(t)
			for _, k := range []string{"ATRIUM_AGENT_NAME", "ATRIUM_TASK_ID", "ATRIUM_RUNNER", "ATRIUM_PERM_GATE"} {
				t.Setenv(k, "")
			}
			t.Setenv("ATRIUM_HUB_URL", "http://"+agentAddr)

			commands := installedCommands(t, r.target)
			cwd := filepath.Join(scratch, "cont-"+r.target.ID)
			if err := os.MkdirAll(cwd, 0o755); err != nil {
				t.Fatal(err)
			}
			base := func(hook string, extra map[string]any) map[string]any {
				m := map[string]any{"session_id": "cont-" + r.target.ID, "cwd": cwd, "hook_event_name": hook}
				for k, v := range extra {
					m[k] = v
				}
				return m
			}
			fire := func(s step) {
				t.Helper()
				raw, _ := json.Marshal(s.payload)
				for _, c := range commands[s.hook] {
					if code := runHookLine(t, c, string(raw)); code != 0 {
						t.Fatalf("%s: %q exited %d", s.hook, c, code)
					}
				}
				assertCard(t, humanAddr, filepath.Base(cwd), r.target.ID, s)
			}

			fire(step{hook: "SessionStart", payload: base("SessionStart", map[string]any{"source": "startup"}),
				status: store.StatusNeedsInput, activity: "-"})
			fire(step{hook: "UserPromptSubmit", payload: base("UserPromptSubmit", map[string]any{r.prompt: "go"}),
				status: store.StatusRunning, activity: daemon.ActivityThinking})
			card, _ := findCard(t, humanAddr, filepath.Base(cwd))
			resp, err := http.Post("http://"+humanAddr+"/v1/tasks/"+card.ID+"/message", "application/json",
				strings.NewReader(`{"text":"run the tests too"}`))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			// The Stop carries the message, so the turn goes on.
			fire(step{hook: "Stop", payload: base("Stop", map[string]any{"stop_hook_active": false}),
				status: store.StatusRunning, activity: daemon.ActivityThinking})
			// The continued turn ends.
			fire(step{hook: "Stop", payload: base("Stop", map[string]any{"stop_hook_active": true}),
				status: store.StatusNeedsInput, activity: daemon.ActivityIdle})
		})
	}
}

// A peer's say with `when: "done"` waits out the turn and is carried by that
// runner's real Stop hook, which continues the turn with it. See
// internal/daemon/saywhen.go.
func TestFakeRunnerDoneSayRidesTheStopHook(t *testing.T) {
	for _, r := range runnerShapes {
		if r.rename != nil {
			continue
		}
		t.Run(r.target.ID, func(t *testing.T) {
			scratch := t.TempDir() // made first, so it is removed after the daemon has stopped writing into it
			agentAddr, humanAddr := startTestDaemon(t)
			for _, k := range []string{"ATRIUM_AGENT_NAME", "ATRIUM_TASK_ID", "ATRIUM_RUNNER", "ATRIUM_PERM_GATE"} {
				t.Setenv(k, "")
			}
			t.Setenv("ATRIUM_HUB_URL", "http://"+agentAddr)

			commands := installedCommands(t, r.target)
			cwd := filepath.Join(scratch, "done-"+r.target.ID)
			if err := os.MkdirAll(cwd, 0o755); err != nil {
				t.Fatal(err)
			}
			base := func(hook string, extra map[string]any) map[string]any {
				m := map[string]any{"session_id": "done-" + r.target.ID, "cwd": cwd, "hook_event_name": hook}
				for k, v := range extra {
					m[k] = v
				}
				return m
			}
			fire := func(s step) {
				t.Helper()
				raw, _ := json.Marshal(s.payload)
				for _, c := range commands[s.hook] {
					if code := runHookLine(t, c, string(raw)); code != 0 {
						t.Fatalf("%s: %q exited %d", s.hook, c, code)
					}
				}
				assertCard(t, humanAddr, filepath.Base(cwd), r.target.ID, s)
			}
			pending := func(id string) int {
				t.Helper()
				resp, err := http.Get("http://" + humanAddr + "/v1/tasks/" + id + "/messages")
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				var out struct {
					Messages []json.RawMessage `json:"messages"`
				}
				if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
					t.Fatal(err)
				}
				return len(out.Messages)
			}

			fire(step{hook: "SessionStart", payload: base("SessionStart", map[string]any{"source": "startup"}),
				status: store.StatusNeedsInput, activity: "-"})
			fire(step{hook: "UserPromptSubmit", payload: base("UserPromptSubmit", map[string]any{r.prompt: "go"}),
				status: store.StatusRunning, activity: daemon.ActivityThinking})
			card, _ := findCard(t, humanAddr, filepath.Base(cwd))
			resp, err := http.Post("http://"+humanAddr+"/v1/tasks/"+card.ID+"/message", "application/json",
				strings.NewReader(`{"text":"rebase when you are done","from":"room-e/doer","when":"done"}`))
			if err != nil {
				t.Fatal(err)
			}
			var said struct {
				When string `json:"when"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&said)
			resp.Body.Close()
			if said.When != "done" {
				t.Fatalf("the answer says when %q, want done", said.When)
			}
			fire(step{hook: "PreToolUse", payload: base("PreToolUse", map[string]any{
				"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}, "tool_use_id": "call-1"}),
				status: store.StatusRunning, activity: daemon.ActivityTool, tool: "Bash"})
			if n := pending(card.ID); n != 1 {
				t.Fatalf("%d messages waiting mid-turn, want the done one still there", n)
			}
			// The Stop carries it, so the turn goes on.
			fire(step{hook: "Stop", payload: base("Stop", map[string]any{"stop_hook_active": false}),
				status: store.StatusRunning, activity: daemon.ActivityThinking})
			if n := pending(card.ID); n != 0 {
				t.Fatalf("%d messages still waiting after the Stop hook", n)
			}
		})
	}
}

// A review panel: the parent starts two subagents in the background and its
// turn ends with both still working. Each report wakes the parent, which reads
// it and stops again. Only the Stop that leaves nothing running moves the card
// to needs-input, which is what rings the board.
//
// Claude only. The payloads are the ones a live Claude Code sent on 2026-09-28:
// the parent's Stop lists `background_tasks`. Codex sends no such field.
func TestFakeRunnerSubagentsDoNotEndTheTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real work")
	}
	r := runnerShapes[0]
	agentAddr, humanAddr := startTestDaemon(t)
	for _, k := range []string{"ATRIUM_AGENT_NAME", "ATRIUM_TASK_ID", "ATRIUM_RUNNER", "ATRIUM_PERM_GATE"} {
		t.Setenv(k, "")
	}
	t.Setenv("ATRIUM_HUB_URL", "http://"+agentAddr)

	commands := installedCommands(t, r.target)
	cwd := filepath.Join(t.TempDir(), "panel-"+r.target.ID)
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(cwd)
	base := func(hook string, extra map[string]any) map[string]any {
		m := map[string]any{"session_id": "panel", "cwd": cwd, "hook_event_name": hook}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	fire := func(s step) {
		t.Helper()
		raw, _ := json.Marshal(s.payload)
		for _, c := range commands[s.hook] {
			if code := runHookLine(t, c, string(raw)); code != 0 {
				t.Fatalf("%s: %q exited %d", s.hook, c, code)
			}
		}
		assertCard(t, humanAddr, name, r.target.ID, s)
	}
	// A card that must NOT move is checked for a while, not once: the activity
	// hooks land after the command returns.
	stays := func(s step) {
		t.Helper()
		fire(s)
		time.Sleep(300 * time.Millisecond) // wait: a negative check, the card must not move
		assertCard(t, humanAddr, name, r.target.ID, s)
	}
	bg := func(ids ...string) []map[string]any {
		out := []map[string]any{}
		for _, id := range ids {
			out = append(out, map[string]any{"id": id, "type": "subagent", "status": "running",
				"description": "review", "agent_type": "general-purpose"})
		}
		return out
	}
	subStop := func(id string) step {
		return step{hook: "SubagentStop", payload: base("SubagentStop", map[string]any{
			"agent_id": id, "agent_type": "general-purpose", "stop_hook_active": false,
			"last_assistant_message": "no findings"}),
			status: store.StatusRunning, activity: daemon.ActivityIdle}
	}

	fire(step{hook: "SessionStart", payload: base("SessionStart", map[string]any{"source": "startup"}),
		status: store.StatusNeedsInput, activity: "-"})
	fire(step{hook: "UserPromptSubmit", payload: base("UserPromptSubmit", map[string]any{r.prompt: "review it"}),
		status: store.StatusRunning, activity: daemon.ActivityThinking})
	for _, id := range []string{"ag-1", "ag-2"} {
		fire(step{hook: "SubagentStart", payload: base("SubagentStart", map[string]any{
			"agent_id": id, "agent_type": "general-purpose"}),
			status: store.StatusRunning, activity: daemon.ActivityThinking})
	}
	// "Waiting on the reviewers." The parent's own Stop, both still out.
	stays(step{hook: "Stop", payload: base("Stop", map[string]any{"stop_hook_active": false,
		"last_assistant_message": "waiting on the reviewers", "background_tasks": bg("ag-1", "ag-2")}),
		status: store.StatusRunning, activity: daemon.ActivityIdle})
	// Sat idle on purpose, so the idle notification is not a question either.
	stays(step{hook: "Notification", payload: base("Notification", map[string]any{
		"notification_type": "idle_prompt", "message": "Claude is waiting for your input"}),
		status: store.StatusRunning, activity: daemon.ActivityIdle})
	stays(subStop("ag-1"))
	// The report wakes the parent, which reads it and stops again.
	fire(step{hook: "PreToolUse", payload: base("PreToolUse", map[string]any{
		"tool_name": "Read", "tool_input": map[string]any{"file_path": "x.go"}, "tool_use_id": "call-1"}),
		status: store.StatusRunning, activity: daemon.ActivityTool, tool: "Read"})
	fire(step{hook: "PostToolUse", payload: base("PostToolUse", map[string]any{
		"tool_name": "Read", "tool_use_id": "call-1", r.result: "package x"}),
		status: store.StatusRunning, activity: daemon.ActivityThinking})
	stays(step{hook: "Stop", payload: base("Stop", map[string]any{"stop_hook_active": false,
		"last_assistant_message": "one to go", "background_tasks": bg("ag-2")}),
		status: store.StatusRunning, activity: daemon.ActivityIdle})
	stays(subStop("ag-2"))
	// The last report read, nothing left running: now it wants you.
	fire(step{hook: "Stop", payload: base("Stop", map[string]any{"stop_hook_active": false,
		"last_assistant_message": "the panel is done", "background_tasks": []any{}}),
		status: store.StatusNeedsInput, activity: daemon.ActivityIdle})
	// And an idle notification now is one.
	fire(step{hook: "UserPromptSubmit", payload: base("UserPromptSubmit", map[string]any{r.prompt: "thanks"}),
		status: store.StatusRunning, activity: daemon.ActivityThinking})
	fire(step{hook: "Notification", payload: base("Notification", map[string]any{
		"notification_type": "idle_prompt", "message": "Claude is waiting for your input"}),
		status: store.StatusNeedsInput, activity: daemon.ActivityIdle})
}

// Every runner profile that names a hooks target has payloads here, and every
// hooks target belongs to a profile. Gemini and ollama have none, so there is
// nothing of theirs to fire, and the day one gets a target this fails until it
// gets a row in runnerShapes.
func TestFakeRunnerCoversEveryHooksTarget(t *testing.T) {
	covered := map[string]bool{}
	for _, r := range runnerShapes {
		covered[r.target.ID] = true
	}
	targets := map[string]bool{}
	for _, target := range claudeconf.Targets {
		targets[target.ID] = true
	}
	profiled := map[string]bool{}
	for _, p := range runnerprofile.Profiles {
		if p.Hooks == "" {
			continue
		}
		profiled[p.Hooks] = true
		if !targets[p.Hooks] {
			t.Errorf("runner %s names hooks target %q, which claudeconf does not have", p.ID, p.Hooks)
		}
		if !covered[p.Hooks] {
			t.Errorf("runner %s has hooks and no fake-runner payloads in runnerShapes", p.ID)
		}
	}
	for id := range targets {
		if !profiled[id] {
			t.Errorf("hooks target %s belongs to no runner profile", id)
		}
	}
}

// Every flag atrium writes into a hooks file is one the subcommand declares.
//
// The fake runner cannot see this on its own: a hook command ignores a flag it
// does not know rather than fail the session, so a dropped flag would pass
// there and quietly lose what it carried.
func TestEveryWrittenHookFlagIsDeclared(t *testing.T) {
	root := newRoot()
	for _, target := range claudeconf.Targets {
		for _, w := range target.Wanted {
			line := claudeconf.HookCommandForTarget(target, fakeExe, w.Event)
			args := hookArgs(t, line)
			cmd, rest, err := root.Find(args)
			if err != nil || cmd == root {
				t.Fatalf("%s %s: %q names no subcommand", target.ID, w.Hook, line)
			}
			for _, a := range rest {
				if !strings.HasPrefix(a, "--") {
					continue
				}
				name := strings.SplitN(strings.TrimPrefix(a, "--"), "=", 2)[0]
				if cmd.Flags().Lookup(name) == nil {
					t.Errorf("%s %s: %q passes --%s, which `atrium %s` does not declare",
						target.ID, w.Hook, line, name, cmd.Name())
				}
			}
		}
	}
}

// A flag no build knows still exits 0 on every hook subcommand, and a person's
// typo on `hook install` still fails.
func TestAHookNeverExitsNonZeroOnABadLine(t *testing.T) {
	t.Setenv("ATRIUM_PERM_GATE", "off")
	for _, line := range []string{
		"hook --event tool-start --from-the-future yes",
		"hook --event",
		"session --event start --unknown",
		"turn --event end --unknown x",
	} {
		defer withStdin(t, `{}`)()
		if code := run(strings.Fields(line)); code != 0 {
			t.Errorf("%q exited %d", line, code)
		}
	}
	was := os.Stderr
	if devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0); err == nil {
		os.Stderr = devnull
		defer func() { os.Stderr = was; devnull.Close() }()
	}
	if code := run([]string{"hook", "install", "--no-such-flag"}); code == 0 {
		t.Error("a typo on `hook install` exited 0, and a person typed that")
	}
}

// installedCommands writes every hook atrium offers for t into a scratch file,
// then reads the commands back out of it, keyed by the runner's hook name.
func installedCommands(t *testing.T, target claudeconf.Target) map[string][]string {
	t.Helper()
	path := filepath.Join(t.TempDir(), target.ID+"-hooks.json")
	target.Path = func() (string, error) { return path, nil }
	var all []string
	for _, w := range target.Wanted {
		all = append(all, w.Event)
	}
	if _, _, err := claudeconf.InstallOnlyTarget(target, fakeExe, all); err != nil {
		t.Fatalf("install %s hooks: %v", target.ID, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out := map[string][]string{}
	for hook, entries := range doc.Hooks {
		for _, e := range entries {
			for _, h := range e.Hooks {
				out[hook] = append(out[hook], h.Command)
			}
		}
	}
	return out
}

// hookArgs drops the program from a hook command line, quoted or not, and
// splits the rest. Nothing atrium writes quotes an argument.
func hookArgs(t *testing.T, line string) []string {
	t.Helper()
	rest := line
	if strings.HasPrefix(rest, `"`) {
		end := strings.Index(rest[1:], `"`)
		if end < 0 {
			t.Fatalf("unterminated quote in %q", line)
		}
		rest = rest[end+2:]
	} else if i := strings.IndexByte(rest, ' '); i >= 0 {
		rest = rest[i:]
	} else {
		rest = ""
	}
	if !strings.Contains(line, fakeExe) {
		t.Fatalf("%q does not run the atrium it was written for", line)
	}
	return strings.Fields(rest)
}

// runHookLine runs one hooks-file line through the binary's exit-code rule with
// payload on stdin, and returns the exit code.
func runHookLine(t *testing.T, line, payload string) int {
	t.Helper()
	// The gate waits on a human by design, so a fake runner that fires it blocks
	// forever. hook_permission_test.go covers it.
	if strings.Contains(line, "--event permission") {
		return 0
	}
	defer withStdin(t, payload)()
	// The Stop hook writes its answer to stdout. Kept out of the test output.
	devnull, err := os.Open(os.DevNull)
	if err == nil {
		was := os.Stdout
		os.Stdout = devnull
		defer func() { os.Stdout = was; devnull.Close() }()
	}
	return run(hookArgs(t, line))
}

// assertCard polls the board's task list until the card matches the step, or
// fails with what it saw.
func assertCard(t *testing.T, humanAddr, name, runner string, s step) {
	t.Helper()
	var last string
	if testwait.Poll(15*time.Second, func() bool {
		card, ok := findCard(t, humanAddr, name)
		if !ok {
			last = "no card"
			return false
		}
		what, tool := "-", ""
		if card.Activity != nil {
			what, tool = card.Activity.What, card.Activity.Tool
		}
		last = fmt.Sprintf("status %s, activity %s/%s, runner %s", card.Status, what, tool, card.Runner)
		return card.Status == s.status && what == s.activity && tool == s.tool && card.Runner == runner
	}) {
		return
	}
	t.Fatalf("after %s the card shows %s, wanted status %s, activity %s/%s, runner %s",
		s.hook, last, s.status, s.activity, s.tool, runner)
}

type boardCard struct {
	ID       string `json:"id"`
	Name     string `json:"wire_name"`
	Status   string `json:"status"`
	Runner   string `json:"runner"`
	Activity *struct {
		What string `json:"what"`
		Tool string `json:"tool"`
	} `json:"activity"`
}

func findCard(t *testing.T, humanAddr, name string) (boardCard, bool) {
	t.Helper()
	resp, err := http.Get("http://" + humanAddr + "/v1/tasks")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Tasks []boardCard `json:"tasks"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	for _, c := range body.Tasks {
		if c.Name == name {
			return c, true
		}
	}
	return boardCard{}, false
}

// startTestDaemon runs a daemon on scratch ports with a scratch database, and
// never the machine's location file.
func startTestDaemon(t *testing.T) (agentAddr, humanAddr string) {
	t.Helper()
	testguard.NoLeftovers(t)
	t.Cleanup(roomstats.StopCPUSampler)
	old := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(old) })
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		agentAddr, humanAddr = freeAddrs(t)
		dir := t.TempDir()
		dbPath := filepath.ToSlash(filepath.Join(dir, "atrium.db"))
		ptyHostOff(t, dbPath)
		d, err := daemon.New(daemon.Options{
			AgentAddr:    agentAddr,
			HumanAddr:    humanAddr,
			DBPath:       dbPath,
			LongPoll:     2 * time.Second,
			LocationFile: filepath.Join(dir, "daemon.json"),
		})
		if err != nil {
			t.Fatalf("daemon did not start: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		var runErr error
		go func() { runErr = d.Run(ctx); close(done) }()
		stop := func() {
			cancel()
			<-done
			d.WaitActivity()
			d.WaitCapabilities()
			d.Close()
		}
		up, died := false, false
		testwait.Poll(5*time.Second, func() bool {
			select {
			case <-done:
				died = true
				return true
			default:
			}
			if resp, err := http.Get("http://" + humanAddr + "/v1/tasks"); err == nil {
				resp.Body.Close()
				up = resp.StatusCode == http.StatusOK
			}
			return up
		})
		if died {
			lastErr = runErr
			d.Close()
			continue
		}
		if !up {
			stop()
			t.Fatal("test daemon never answered")
		}
		t.Cleanup(stop)
		return agentAddr, humanAddr
	}
	t.Fatalf("test daemon never bound its ports: %v", lastErr)
	return "", ""
}

// ptyHostOff turns the setting off before the daemon opens the database, so a test daemon never starts a pty host.
func ptyHostOff(t *testing.T, dbPath string) {
	t.Helper()
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetSetting(store.SettingPtyHost, "off"); err != nil {
		t.Fatal(err)
	}
}

// freeAddrs holds both listeners open until both ports are chosen, so the two cannot be equal.
func freeAddrs(t *testing.T) (string, string) {
	t.Helper()
	var addrs []string
	for i := 0; i < 2; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		addrs = append(addrs, l.Addr().String())
	}
	return addrs[0], addrs[1]
}
