package cli

import (
	"encoding/json"
	"sync"

	"github.com/dovholuknf/atrium/internal/guard"
)

// preToolAllEvent is the --event value that runs the permission gate, the guard and tool-start in one process, so a
// tool call on Windows starts one shell and one atrium before it rather than three of each.
const preToolAllEvent = "pre-tool-all"

// decisionRank is how Claude Code weighs the answers of several PreToolUse hooks: deny over ask over allow.
var decisionRank = map[string]int{"allow": 1, "ask": 2, "deny": 3}

// preToolAll runs the three side by side, as Claude Code ran them as three hooks, and answers what it made of the
// three answers. The caller reads stdin first, so the goroutines only read the cached payload.
func preToolAll(hubURL, name, runner string, stdin []byte) []byte {
	var gate, guarded []byte
	var warn string
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		gate = codexPreToolUse(cursorPreToolUse(permissionHookForRunner(hubURL, stdin, runnerPID, runner)), runner)
	}()
	go func() {
		defer wg.Done()
		guarded = codexPreToolUse(guardHook(stdin, guard.OSEnv{AgentFunc: recordedAgentAddr}), runner)
	}()
	go func() {
		defer wg.Done()
		warn = reportActivity(hubURL, "tool-start", name)
	}()
	wg.Wait()
	var started []byte
	if warn != "" {
		started = hookWarning(activityHookEvents["tool-start"], runner, warn)
	}
	return preToolAnswer(gate, guarded, started)
}

// preToolAnswer is the answer with the strongest decision, the first on a tie, carrying the first systemMessage any
// of them had when it has none of its own.
func preToolAnswer(outs ...[]byte) []byte {
	var best []byte
	rank, said := -1, ""
	for _, o := range outs {
		if o == nil {
			continue
		}
		var a struct {
			System string `json:"systemMessage"`
			Cursor string `json:"permission"`
			Hook   struct {
				Decision string `json:"permissionDecision"`
			} `json:"hookSpecificOutput"`
		}
		_ = json.Unmarshal(o, &a)
		r := max(decisionRank[a.Hook.Decision], decisionRank[a.Cursor])
		if r > rank {
			best, rank = o, r
		}
		if said == "" {
			said = a.System
		}
	}
	if best == nil || said == "" {
		return best
	}
	var m map[string]any
	if json.Unmarshal(best, &m) != nil {
		return best
	}
	if _, ok := m["systemMessage"]; ok {
		return best
	}
	m["systemMessage"] = said
	b, err := json.Marshal(m)
	if err != nil {
		return best
	}
	return b
}
