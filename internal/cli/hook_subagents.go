package cli

import (
	"github.com/dovholuknf/atrium/internal/guard"
)

// `atrium hook --event subagents`: the guard's only-atrium-subagents rule alone, whatever ATRIUM_GUARD says.
//
// It rides PreToolUse on Agent and Task in the `--settings` of every claude card atrium launches
// (internal/daemon/guardhook.go), so a room whose user has no settings.json still refuses plain Claude
// subagents. It fails closed as the guard does, and like the guard it never exits non-zero.

// subagentsEvent is the --event value that selects this hook.
const subagentsEvent = "subagents"

// subagentsRule is the one guard rule this hook runs.
const subagentsRule = "only-atrium-subagents"

// subagentsHook is the bytes to print for a PreToolUse payload, or nil to let the call through.
func subagentsHook(stdin []byte, env guard.Env) []byte {
	return guardRuleHook(stdin, env, subagentsRule)
}
