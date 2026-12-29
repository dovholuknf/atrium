package daemon

import (
	"time"

	"github.com/dovholuknf/atrium/internal/daemon/shared"
)

// What the context cycle shares with the rest of the room, hoisted to shared so the cycle package needs no Daemon.
const (
	cycleBy          = shared.CycleBy
	ActivityThinking = shared.ActivityThinking
)

func viaShellIfScript(resolved string, args []string) (string, []string, error) {
	return shared.ViaShellIfScript(resolved, args)
}
func atriumLabel(what string) string                           { return shared.AtriumLabel(what) }
func orWord(s, fallback string) string                         { return shared.OrWord(s, fallback) }
func envDuration(name string, def time.Duration) time.Duration { return shared.EnvDuration(name, def) }
