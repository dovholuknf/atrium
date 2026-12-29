package claudeconf

import (
	"encoding/json"
	"strings"
)

// UserRunsGuard says whether settings.json registers atrium's guard as a PreToolUse hook and turns it on, in its own
// env or, failing that, the room's.
func UserRunsGuard(user []byte, roomGuard string) bool {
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
