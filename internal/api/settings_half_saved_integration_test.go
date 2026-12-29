//go:build integration

package api

import (
	"net/http"
	"testing"
)

// Pass 1 bug 5: a refused skin must leave auto mode as it was.
func TestReproSettingsRefusedSkinStillTurnsAutoOn(t *testing.T) {
	t.Parallel()
	srv, st, _ := fileServer(t)
	// Auto mode is on by default, so start it off: the test asks whether the refused request turned it on.
	if err := st.SetGlobalAutoUntil(false, nil); err != nil {
		t.Fatal(err)
	}
	drained := false
	srv.DrainAuto = func() (int, error) { drained = true; return 0, nil }
	rec := reproDo(srv.Handler(), http.MethodPost, "/v1/settings", `{"global_auto":true,"board_skin":"no-such-skin"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("the unknown skin answered %d %s, want 400", rec.Code, rec.Body.String())
	}
	if on, _ := st.GlobalAutoUntil(); on || drained {
		t.Fatalf("refused with 400, yet auto mode is on=%v and the queue was drained=%v", on, drained)
	}
}

// Pass 1 bug 5: a refused alias must leave the card's status as it was.
func TestReproPatchTaskRefusedAliasStillMovesTheCard(t *testing.T) {
	t.Parallel()
	srv, st, dir := fileServer(t)
	c := cardIn(t, st, dir)
	was := c.Status
	rec := reproDo(srv.Handler(), http.MethodPatch, "/v1/tasks/"+c.ID, `{"status":"done","alias":"not a valid alias!"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("the bad alias answered %d %s, want 400", rec.Code, rec.Body.String())
	}
	if got, _ := st.Get(c.ID); got.Status != was {
		t.Fatalf("refused with 400, yet the card moved from %s to %s", was, got.Status)
	}
}
