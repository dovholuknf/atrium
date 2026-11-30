package cli

import (
	"encoding/json"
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

func TestGuardRewriteAsksUnlessTheModeRunsItAnyway(t *testing.T) {
	stdin := []byte(`{"tool_name":"PowerShell","tool_input":{"command":"Start-Process x","description":"d","timeout":5000}}`)
	d := guard.Decision{Action: "allow", Rule: "r", Reason: "note", Command: "Start-Process -WindowStyle Hidden x"}
	for mode, want := range map[string]string{
		"":                  "ask",
		"default":           "ask",
		"acceptEdits":       "ask",
		"plan":              "ask",
		"dontAsk":           "ask",
		"auto":              "allow",
		"bypassPermissions": "allow",
	} {
		var a guardAnswer
		if err := json.Unmarshal(guardRewriteOutput(d, mode, stdin), &a); err != nil {
			t.Fatal(err)
		}
		if a.Hook.Decision != want || a.Hook.Reason != "note" {
			t.Errorf("mode %q: got %q %q, want %q", mode, a.Hook.Decision, a.Hook.Reason, want)
		}
		if a.Hook.Input["command"] != d.Command || a.Hook.Input["description"] != "d" || a.Hook.Input["timeout"] != 5000.0 {
			t.Errorf("mode %q: updatedInput %v", mode, a.Hook.Input)
		}
	}
}

func TestGuardRewriteWithNoCommandDenies(t *testing.T) {
	d := guard.Decision{Action: "allow", Rule: "r", Reason: "note", Command: "x"}
	var a guardAnswer
	if err := json.Unmarshal(guardRewriteOutput(d, "auto", []byte(`{"tool_input":{}}`)), &a); err != nil {
		t.Fatal(err)
	}
	if a.Hook.Decision != "deny" || a.Hook.Input != nil {
		t.Fatalf("got %+v", a)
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
