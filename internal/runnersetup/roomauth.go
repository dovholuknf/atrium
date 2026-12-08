package runnersetup

import (
	"os"
	"path/filepath"
	"strings"
)

// RoomAuthEnv reads the NAME=value lines scripts/room-auth.ps1 stores in ~/.atrium/room-auth/env, owner only, for
// the account the room runs as. It is read at each launch, so a start route cannot miss it and the launch strip of
// CLAUDE_CODE_ variables (see InheritedTaint) cannot drop it. Only the names a runner signs in with are returned.
func RoomAuthEnv(home string) map[string]string {
	raw, err := os.ReadFile(filepath.Join(home, ".atrium", "room-auth", "env"))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && v != "" && (k == "CLAUDE_CODE_OAUTH_TOKEN" || k == "GEMINI_API_KEY") {
			out[k] = v
		}
	}
	return out
}
