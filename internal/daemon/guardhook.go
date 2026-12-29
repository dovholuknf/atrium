package daemon

import (
	"os"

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

// userRunsGuard says whether settings.json registers atrium's guard as a PreToolUse hook and turns it on.
func userRunsGuard(user []byte, roomGuard string) bool {
	return claudeconf.UserRunsGuard(user, roomGuard)
}
