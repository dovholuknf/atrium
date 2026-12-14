package daemon

import (
	"strings"
	"testing"
)

func TestARunnerEnvNeverPromptsForGitCredentials(t *testing.T) {
	t.Parallel()
	env := childEnvFrom([]string{"GCM_INTERACTIVE=always"}, nil, nil)
	last := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		last[k] = v
	}
	if last["GIT_TERMINAL_PROMPT"] != "0" || last["GCM_INTERACTIVE"] != "never" {
		t.Fatalf("env is %v", env)
	}
}
