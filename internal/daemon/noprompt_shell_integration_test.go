//go:build integration

package daemon

import (
	"strings"
	"testing"
)

func TestAShellEnvNeverPromptsForGitCredentials(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real daemon")
	}
	t.Setenv("GCM_INTERACTIVE", "always")
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	last := map[string]string{}
	for _, kv := range d.shellEnv("card-7") {
		k, v, _ := strings.Cut(kv, "=")
		last[k] = v
	}
	if last["GIT_TERMINAL_PROMPT"] != "0" || last["GCM_INTERACTIVE"] != "never" {
		t.Fatalf("shell env lacks the no-prompt settings: %v", last)
	}
}
