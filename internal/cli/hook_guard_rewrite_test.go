package cli

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dovholuknf/atrium/internal/guard"
)

type guardAnswer struct {
	Hook struct {
		Decision string         `json:"permissionDecision"`
		Reason   string         `json:"permissionDecisionReason"`
		Input    map[string]any `json:"updatedInput"`
	} `json:"hookSpecificOutput"`
}

func TestGuardRewriteAllowsOnlyWhenSilent(t *testing.T) {
	stdin := []byte(`{"tool_name":"PowerShell","tool_input":{"command":"Start-Process x","description":"d","timeout":5000}}`)
	d := guard.Decision{Action: "allow", Rule: "r", Reason: "note", Command: "Start-Process -WindowStyle Hidden x"}
	for silent, want := range map[bool]string{false: "ask", true: "allow"} {
		var a guardAnswer
		if err := json.Unmarshal(guardRewriteOutput(d, silent, stdin), &a); err != nil {
			t.Fatal(err)
		}
		if a.Hook.Decision != want || a.Hook.Reason != "note" {
			t.Errorf("silent %v: got %q %q, want %q", silent, a.Hook.Decision, a.Hook.Reason, want)
		}
		if a.Hook.Input["command"] != d.Command || a.Hook.Input["description"] != "d" || a.Hook.Input["timeout"] != 5000.0 {
			t.Errorf("silent %v: updatedInput %v", silent, a.Hook.Input)
		}
	}
}

func TestGuardRewriteWithNoCommandDenies(t *testing.T) {
	d := guard.Decision{Action: "allow", Rule: "r", Reason: "note", Command: "x"}
	var a guardAnswer
	if err := json.Unmarshal(guardRewriteOutput(d, true, []byte(`{"tool_input":{}}`)), &a); err != nil {
		t.Fatal(err)
	}
	if a.Hook.Decision != "deny" || a.Hook.Input != nil {
		t.Fatalf("got %+v", a)
	}
}

func TestGuardRunsSilently(t *testing.T) {
	user := filepath.Join("H:/home", ".claude", "settings.json")
	project := filepath.Join("P:/proj", ".claude", "settings.json")
	local := filepath.Join("P:/proj", ".claude", "settings.local.json")
	perms := func(allow, deny, ask string) string {
		return `{"permissions":{"allow":[` + allow + `],"deny":[` + deny + `],"ask":[` + ask + `]}}`
	}
	for _, c := range []struct {
		name, tool, mode, cmd string
		files                 map[string]string
		want                  bool
	}{
		{name: "default, no rules", tool: "PowerShell", mode: "default", cmd: "Start-Process x"},
		{name: "acceptEdits runs no command", tool: "PowerShell", mode: "acceptEdits", cmd: "Start-Process x"},
		{name: "plan", tool: "PowerShell", mode: "plan", cmd: "Start-Process x"},
		{name: "auto", tool: "PowerShell", mode: "auto", cmd: "Start-Process x", want: true},
		{name: "bypass", tool: "Bash", mode: "bypassPermissions", cmd: "cmd //c start x", want: true},
		{name: "bare tool allows all", tool: "PowerShell", mode: "default", cmd: "Start-Process x",
			files: map[string]string{user: perms(`"PowerShell"`, ``, ``)}, want: true},
		{name: "star allows all", tool: "PowerShell", cmd: "Start-Process x; Start-Process y",
			files: map[string]string{user: perms(`"PowerShell(*)"`, ``, ``)}, want: true},
		{name: "prefix rule", tool: "PowerShell", cmd: "Start-Process notepad -Wait",
			files: map[string]string{project: perms(`"PowerShell(Start-Process:*)"`, ``, ``)}, want: true},
		{name: "prefix is whole words", tool: "PowerShell", cmd: "Start-ProcessX notepad",
			files: map[string]string{project: perms(`"PowerShell(Start-Process:*)"`, ``, ``)}},
		{name: "glob rule", tool: "Bash", cmd: "cmd //c start notepad",
			files: map[string]string{local: perms(`"Bash(cmd //c start *)"`, ``, ``)}, want: true},
		{name: "exact rule", tool: "Bash", cmd: "cmd //c start notepad",
			files: map[string]string{local: perms(`"Bash(cmd //c start notepad)"`, ``, ``)}, want: true},
		{name: "exact rule, other command", tool: "Bash", cmd: "cmd //c start calc",
			files: map[string]string{local: perms(`"Bash(cmd //c start notepad)"`, ``, ``)}},
		{name: "a rule for the other tool", tool: "PowerShell", cmd: "Start-Process x",
			files: map[string]string{user: perms(`"Bash"`, ``, ``)}},
		{name: "compound needs a rule for all", tool: "PowerShell", cmd: "Start-Process x; rm y",
			files: map[string]string{user: perms(`"PowerShell(Start-Process:*)"`, ``, ``)}},
		{name: "a deny wins", tool: "PowerShell", cmd: "Start-Process x",
			files: map[string]string{user: perms(`"PowerShell"`, ``, ``), local: perms(``, `"PowerShell(Start-Process:*)"`, ``)}},
		{name: "an ask wins", tool: "PowerShell", cmd: "Start-Process x",
			files: map[string]string{user: perms(`"PowerShell"`, ``, `"PowerShell(Start-Process x)"`)}},
		{name: "a deny that does not match", tool: "PowerShell", cmd: "Start-Process x",
			files: map[string]string{user: perms(`"PowerShell"`, `"PowerShell(git push:*)"`, ``)}, want: true},
		{name: "any deny with a compound", tool: "PowerShell", cmd: "Start-Process x; ls",
			files: map[string]string{user: perms(`"PowerShell"`, `"PowerShell(git push:*)"`, ``)}},
		{name: "a file that does not parse", tool: "PowerShell", cmd: "Start-Process x",
			files: map[string]string{user: perms(`"PowerShell"`, ``, ``), project: `{`}},
	} {
		env := guardFakeEnv{vars: map[string]string{"USERPROFILE": "H:/home", "CLAUDE_PROJECT_DIR": "P:/proj"}, files: c.files}
		in := guard.Input{ToolName: c.tool, PermissionMode: c.mode}
		in.ToolInput.Command = c.cmd
		if got := guardRunsSilently(in, env); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestGuardHookRewritesAVisibleWindow(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the visible-window rules answer only on Windows")
	}
	env := guardFakeEnv{vars: map[string]string{"ATRIUM_GUARD": "on"}}
	out := guardHook([]byte(`{"tool_name":"PowerShell","permission_mode":"default","tool_input":{"command":"Start-Process notepad"}}`), env)
	var a guardAnswer
	if err := json.Unmarshal(out, &a); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if a.Hook.Decision != "ask" || a.Hook.Input["command"] != "Start-Process -WindowStyle Hidden notepad" {
		t.Fatalf("got %s", out)
	}
}

func TestPreToolAnswerIsWhatClaudeMakesOfThreeHooks(t *testing.T) {
	allow := []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","permissionDecisionReason":"via atrium hub"}}`)
	deny := guardOutput(guard.Decision{Action: "deny", Reason: "no"})
	ask := guardOutput(guard.Decision{Action: "ask", Reason: "maybe"})
	warn := hookWarning("PreToolUse", "", "atrium is down")
	decided := func(b []byte) (string, string) {
		var a struct {
			System string `json:"systemMessage"`
			guardAnswer
		}
		if err := json.Unmarshal(b, &a); err != nil {
			t.Fatalf("not json: %q", b)
		}
		return a.Hook.Decision, a.System
	}
	if d, _ := decided(preToolAnswer(allow, deny, nil)); d != "deny" {
		t.Fatalf("the guard's deny lost to the gate's allow: %s", d)
	}
	if d, _ := decided(preToolAnswer(allow, ask, nil)); d != "ask" {
		t.Fatalf("ask lost to allow: %s", d)
	}
	if d, s := decided(preToolAnswer(allow, nil, warn)); d != "allow" || s != "atrium is down" {
		t.Fatalf("the gate's answer with tool-start's warning: %s, %q", d, s)
	}
	if d, s := decided(preToolAnswer(warn, nil, hookWarning("PreToolUse", "", "other"))); d != "" || s != "atrium is down" {
		t.Fatalf("two warnings: %s, %q", d, s)
	}
	if got := preToolAnswer(nil, nil, nil); got != nil {
		t.Fatalf("three silent hooks said %q", got)
	}
}
