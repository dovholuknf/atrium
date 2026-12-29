package cli

import (
	"encoding/json"
	"strings"
)

// cursorPayload reports whether a hook payload came from cursor-agent, which marks every one with cursor_version.
func cursorPayload(raw []byte) bool {
	var in struct {
		CursorVersion string `json:"cursor_version"`
	}
	return json.Unmarshal(raw, &in) == nil && in.CursorVersion != ""
}

// borrowedByCursor says cursor ran this claude hook from ~/.claude/settings.json. Atrium's own cursor hooks say
// --runner cursor, so the borrowed copy stays silent.
func borrowedByCursor(runnerFlag string) bool {
	return !strings.EqualFold(strings.TrimSpace(runnerFlag), "cursor") && cursorPayload(readStdin())
}

// cursorPreToolUse is the gate's answer in cursor's words, for a cursor payload. Its `allow` skips nothing unless the
// card runs with --force, which withCursorLaunch adds.
func cursorPreToolUse(out []byte) []byte {
	if out == nil || !cursorPayload(readStdin()) {
		return out
	}
	var ans struct {
		Hook struct {
			Decision string          `json:"permissionDecision"`
			Reason   string          `json:"permissionDecisionReason"`
			Input    json.RawMessage `json:"updatedInput"`
			Context  string          `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
		System string `json:"systemMessage"`
	}
	if json.Unmarshal(out, &ans) != nil {
		return nil
	}
	native := map[string]any{}
	switch ans.Hook.Decision {
	case "allow", "deny":
		native["permission"] = ans.Hook.Decision
		native["user_message"] = ans.Hook.Reason
		native["agent_message"] = ans.Hook.Reason
		if len(ans.Hook.Input) > 0 {
			native["updated_input"] = ans.Hook.Input
		}
	default:
		ctx := ans.Hook.Context
		if ctx == "" {
			ctx = ans.System
		}
		if ctx == "" {
			return nil
		}
		native["additional_context"] = ctx
	}
	b, _ := json.Marshal(native)
	return b
}
