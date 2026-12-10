package daemon

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/claudeconf"
)

// subagentsHookCommand is the PreToolUse hook that refuses plain Claude subagents on a card, or empty when the
// user's settings already run atrium's guard with ATRIUM_GUARD on, or there is no binary to run. Every claude card
// gets it in its launch settings, so the rule does not hang on a machine's settings.json. A variable so a test can
// say what it wants.
var subagentsHookCommand = func(user []byte) string {
	if userRunsGuard(user, os.Getenv("ATRIUM_GUARD")) {
		return ""
	}
	exe := claudeconf.HookExe("")
	if exe == "" {
		return ""
	}
	return exe + " hook --event subagents"
}

// subagentsHookEntry is the PreToolUse entry that runs cmd on Agent and Task.
func subagentsHookEntry(cmd string) map[string]any {
	return map[string]any{
		"matcher": "Agent|Task",
		"hooks":   []any{map[string]any{"type": "command", "command": cmd}},
	}
}

// userRunsGuard says whether settings.json registers atrium's guard as a PreToolUse hook and turns it on, in its own
// env or, failing that, the room's.
func userRunsGuard(user []byte, roomGuard string) bool {
	var doc struct {
		Env   map[string]any `json:"env"`
		Hooks struct {
			PreToolUse []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if len(strings.TrimSpace(string(user))) == 0 || json.Unmarshal(user, &doc) != nil {
		return false
	}
	on := roomGuard
	if v, ok := doc.Env["ATRIUM_GUARD"].(string); ok {
		on = v
	}
	switch strings.ToLower(strings.TrimSpace(on)) {
	case "on", "1", "true", "yes":
	default:
		return false
	}
	for _, e := range doc.Hooks.PreToolUse {
		for _, h := range e.Hooks {
			low := strings.ToLower(h.Command)
			for _, ev := range []string{"pre-tool-use", "pre-tool-all"} {
				if strings.Contains(low, " --event "+ev) || strings.Contains(low, " -event "+ev) {
					return true
				}
			}
		}
	}
	return false
}
