//go:build integration

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// reproCloseBoard answers a close preview with one ask on a room that can stash, and records the answers
// the close posts.
func reproCloseBoard(t *testing.T) (*httptest.Server, *map[string]string) {
	t.Helper()
	var mu sync.Mutex
	sent := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"card":"c1","can_stash":true,"items":[],"warnings":[],"kept":[],
				"asks":[{"seq":3,"path":"claude/x on the hub","branch":"claude/x"}]}`))
			return
		}
		var in struct {
			Answers map[string]string `json:"answers"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		sent = in.Answers
		mu.Unlock()
		_, _ = w.Write([]byte(`{"card":"c1","closed":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &sent
}

// Pass 2 bug 11: `atrium close --yes --json` must print only JSON.
func TestReproCloseYesJSONPrintsProseFirst(t *testing.T) {
	srv, _ := reproCloseBoard(t)
	out, err := stdoutOf(t, func() error { return closeCardCmd("c1", closeOpts{boardURL: srv.URL, yes: true, asJSON: true}) })
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("close --yes --json printed what is not JSON:\n%s", out)
	}
}

// Pass 2 bug 11: `launch --kind review --isolated` with no --prompt must keep the review's default prompt.
func TestReproLaunchReviewIsolatedLosesItsPrompt(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","display_title":"x"}`))
	}))
	defer srv.Close()
	o := launchOpts{boardURL: srv.URL, harness: "claude", cwd: t.TempDir(), item: "f-test", quiet: true,
		kind: "review", isolated: true}
	if _, err := stdoutOf(t, func() error { return launchAgent(o) }); err != nil {
		t.Fatal(err)
	}
	if p, _ := got["prompt"].(string); strings.TrimSpace(p) == "" {
		t.Fatalf("the launch posted an empty prompt, want the review's default")
	}
}

// Pass 2 bug 5: `atrium peers` must not read a server error as an empty list.
func TestReproPeersServerErrorReadsAsNoSessions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"the store is halted"}`))
	}))
	defer srv.Close()
	var out bytes.Buffer
	err := listPeers(&out, srv.URL, "", false, "")
	if err == nil {
		t.Fatalf("a 500 answered no error and printed %q", out.String())
	}
}

// Pass 2 bug 6: `uninstall --purge` must not delete the state folder after the stop failed.
func TestReproUninstallPurgesAfterAFailedStop(t *testing.T) {
	state := filepath.Join(t.TempDir(), ".atrium")
	db := filepath.Join(state, "hub", "atrium.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db, []byte("db"), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls []string
	d := fakeUninstallDeps(t, 0, &calls)
	d.stop = func(bool) error { return errors.New("the room did not stop") }
	var out bytes.Buffer
	err := runUninstall(&out, uninstallOpts{purge: true, stateDir: state}, d)
	if _, serr := os.Stat(db); serr != nil {
		t.Fatalf("the stop failed, and the purge still deleted the live database (err %v):\n%s", err, out.String())
	}
}

// Pass 1 bug 7: atrium_task on a bare name found on another room must carry the says asked for, or say it cannot.
func TestReproTaskAcrossDropsSaysAndNotices(t *testing.T) {
	b := &taskRoom{every: []map[string]any{{"handle": "atrium-1@room-e", "alias": "help", "everywhere": true}}}
	taskRoomUp(t, b)
	_, out, err := taskHandler(context.Background(), nil, TaskInput{Card: "help", Says: true, Notices: true})
	if err != nil {
		t.Fatal(err)
	}
	if out.Says == nil && out.Notices == nil && !strings.Contains(out.Note, "says") {
		t.Fatalf("asked for says and notices, got neither and no word why: note %q", out.Note)
	}
}

// Pass 1 bug 7: a says read that fails must not answer as a card with no says.
func TestReproTaskHidesAFailedSaysRead(t *testing.T) {
	b := &taskRoom{}
	taskRoomUp(t, b)
	// The fake room has no /v1/tasks/c2/says, so the read answers 404.
	_, out, err := taskHandler(context.Background(), nil, TaskInput{Card: "sa25", Says: true})
	if err == nil && !strings.Contains(out.Note, "says") {
		t.Fatalf("the says read failed, and the answer is a card with no says: says %v note %q", out.Says, out.Note)
	}
}
