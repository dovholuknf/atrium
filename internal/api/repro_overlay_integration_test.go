//go:build integration

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/cardproc"
)

// Pass 2 worst example 1: an overlay down that could not read its state must not answer down with the process alive.
func TestReproOverlayDownWithUnreadableStateStopsNothing(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	withCardsDir(t, oh.srv)
	card := cardIn(t, oh.srv.st, t.TempDir())
	home, proc := fakeOverlay(t, oh, card.ID, "o1")
	if err := os.WriteFile(filepath.Join(home, overlayStateFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := post(t, oh.h, "/v1/tasks/"+card.ID+"/overlay", map[string]any{"action": "down", "overlay": "o1"})
	if _, err := cardproc.StartTime(proc.Process.Pid); err == nil && rec.Code == http.StatusOK {
		t.Fatalf("the down answered 200 %s and the overlay's process is still running", rec.Body.String())
	}
}

// Pass 2 bug 7: an overlay whose quickstart died must not be answered as a controller that is slow to answer.
func TestReproOverlayDeadQuickstartReadsAsSlow(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: waits for a fake quickstart to exit")
	}
	oh := newOpenHarness(t, &fakeForge{})
	withCardsDir(t, oh.srv)
	card := cardIn(t, oh.srv.st, t.TempDir())
	bin := filepath.Join(t.TempDir(), "ziti")
	// The fake quickstart lives long enough to be recorded, then dies.
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 1\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oh.srv.hk.zitiBin = func() (string, error) { return bin, nil }
	start := time.Now()
	rec := post(t, oh.h, "/v1/tasks/"+card.ID+"/overlay", map[string]any{"action": "up"})
	var out struct {
		Ready bool   `json:"ready"`
		Note  string `json:"note"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code == http.StatusCreated && strings.Contains(out.Note, "did not answer yet") {
		t.Fatalf("the quickstart exited, yet the up answered 201 %q after %s", out.Note, time.Since(start).Round(time.Second))
	}
}
