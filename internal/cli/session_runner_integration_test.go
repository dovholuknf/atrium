//go:build integration

package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// postedRunner runs the session hook against a server that records the body,
// and answers with the runner it claimed to be.
func postedRunner(t *testing.T, flag string) string {
	t.Helper()
	var got struct {
		Runner string `json:"runner"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		_ = json.Unmarshal(raw, &got)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	defer withStdin(t, `{"cwd":"/tmp/some-worktree","session_id":"abc"}`)()
	reportSession(srv.URL, "start", "a-card", flag)
	return got.Runner
}

// The flag the hooks file carries, for a session atrium did not start.
func TestSessionReportsTheRunnerItsHookNames(t *testing.T) {
	t.Setenv("ATRIUM_RUNNER", "")
	if got := postedRunner(t, "codex"); got != "codex" {
		t.Fatalf("a codex hook reported %q", got)
	}
}

// An installed settings.json that says nothing means claude.
func TestSessionWithNothingSaidIsStillClaude(t *testing.T) {
	t.Setenv("ATRIUM_RUNNER", "")
	if got := postedRunner(t, ""); got != "claude" {
		t.Fatalf("a hook that named no runner reported %q", got)
	}
}

// Two rows can run codex and read the same hooks.json, so only the environment names the row.
func TestLaunchedSessionPrefersTheRowItWasStartedAs(t *testing.T) {
	t.Setenv("ATRIUM_RUNNER", "codex-fast")
	if got := postedRunner(t, "codex"); got != "codex-fast" {
		t.Fatalf("the launched row was reported as %q, losing to the hooks file", got)
	}
}
