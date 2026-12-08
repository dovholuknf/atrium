//go:build integration

package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// aliasBoard is one card the verb reads and patches, and a second holding `taken`, so a clash comes back the way the
// room words it.
type aliasBoard struct {
	card    map[string]any
	patched []string
}

func (b *aliasBoard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && (r.URL.Path == "/v1/tasks/saorch-2" || r.URL.Path == "/v1/tasks/@orch"):
		_ = json.NewEncoder(w).Encode(b.card)
	case r.Method == http.MethodPatch && r.URL.Path == "/v1/tasks/me":
		var body struct {
			Alias *string `json:"alias"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Alias == nil {
			http.Error(w, "no alias in the patch", http.StatusBadRequest)
			return
		}
		b.patched = append(b.patched, *body.Alias)
		if strings.TrimPrefix(*body.Alias, "@") == "taken" {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "@taken is already the alias of other (x), card other"})
			return
		}
		b.card["alias"] = strings.TrimPrefix(*body.Alias, "@")
		b.card["alias_note"] = ""
		_ = json.NewEncoder(w).Encode(map[string]any{"task": b.card})
	default:
		http.NotFound(w, r)
	}
}

func TestAliasReadsAndSetsTheCallersOwnCard(t *testing.T) {
	board := &aliasBoard{card: map[string]any{
		"id": "me", "wire_name": "saorch-2", "display_title": "saorch: merger", "status": "running",
		"alias_note": "no alias: its default is taken. @saorch is already the alias of sa84",
	}}
	srv := httptest.NewServer(board)
	t.Cleanup(srv.Close)
	t.Setenv("ATRIUM_BOARD_URL", srv.URL)
	t.Setenv("ATRIUM_AGENT_NAME", "saorch-2")

	out, err := runHuman(t, "alias")
	if err != nil || !strings.Contains(out, "saorch-2 (me): no alias") || !strings.Contains(out, "@saorch") {
		t.Fatalf("a read = %q, %v", out, err)
	}
	if len(board.patched) != 0 {
		t.Fatalf("a read patched the card: %v", board.patched)
	}
	out, err = runHuman(t, "alias", "", "@orch")
	if err != nil || !strings.Contains(out, "@orch, was no alias") {
		t.Fatalf("a set = %q, %v", out, err)
	}
	if _, err = runHuman(t, "alias", "", "taken"); err == nil || !strings.Contains(err.Error(), "card other") {
		t.Fatalf("a clash did not name the holder: %v", err)
	}
	t.Setenv("ATRIUM_AGENT_NAME", "")
	out, err = runHuman(t, "alias", "@orch", "--clear")
	if err != nil || !strings.Contains(out, "no alias, was @orch") {
		t.Fatalf("a clear by alias = %q, %v", out, err)
	}
	if last := board.patched[len(board.patched)-1]; last != "" {
		t.Fatalf("a clear sent %q, not empty", last)
	}
	if _, err := runHuman(t, "alias"); err == nil {
		t.Fatal("no card and no caller was not refused")
	}
	if _, err := runHuman(t, "alias", "me", "x", "--clear"); err == nil {
		t.Fatal("alias and clear together were not refused")
	}
}

// pr-sync asks the caller's own card's room, and prints the room's answer. With no card calling it is refused.
func TestPRSyncSyncsTheCallersPullRequest(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/tasks/reviewer/pr-sync" {
			http.NotFound(w, r)
			return
		}
		asked++
		_ = json.NewEncoder(w).Encode(map[string]any{"card": "c1", "pr": "github.com/o/r#7", "branch": "feat/x",
			"state": "fast-forward", "commits": []string{"abc1234 second change"}, "text": "feat/x fast-forwarded"})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ATRIUM_BOARD_URL", srv.URL)
	t.Setenv("ATRIUM_AGENT_NAME", "reviewer")

	out, err := runHuman(t, "pr-sync")
	if err != nil || asked != 1 || !strings.Contains(out, "feat/x fast-forward") || !strings.Contains(out, "abc1234 second change") {
		t.Fatalf("asked %d, printed %q, %v", asked, out, err)
	}
	t.Setenv("ATRIUM_AGENT_NAME", "")
	if _, err := runHuman(t, "pr-sync"); err == nil || asked != 1 {
		t.Fatalf("no card was not refused, or reached the room: %v", err)
	}
}
