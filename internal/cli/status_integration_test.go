//go:build integration

package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusSaysNotRunningWithNoDaemon(t *testing.T) {
	t.Setenv("ATRIUM_LOCATION", filepath.Join(t.TempDir(), "daemon.json"))
	t.Setenv("ATRIUM_SHARED_LOCATION", "-")
	out, err := runHuman(t, "status")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "not running\n") {
		t.Fatalf("got %q", out)
	}
}

func TestStatusCountsWaitingFromTheRoom(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/health":
			_, _ = w.Write([]byte(`{"halted":false}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[{"status":"running"},{"status":"needs-input"},{"status":"needs-permission"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	loc := filepath.Join(t.TempDir(), "daemon.json")
	raw, _ := json.Marshal(map[string]any{"board": srv.URL, "pid": 42, "db": "x.db"})
	if err := os.WriteFile(loc, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATRIUM_LOCATION", loc)
	t.Setenv("ATRIUM_SHARED_LOCATION", "-")

	out, err := runHuman(t, "status")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "running\n") || !strings.Contains(out, "3 cards, 2 waiting") {
		t.Fatalf("got %q", out)
	}
	out, err = runHuman(t, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got StatusOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.Running || got.Waiting != 2 || got.PID != 42 {
		t.Fatalf("got %q (%v)", out, err)
	}
}
