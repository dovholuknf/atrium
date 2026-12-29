//go:build integration

package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

// The hub untags the path, not the body, so tagged ids reach the room.
func TestPinOrderAcceptsRoomTaggedIDs(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	srv, st, dir := fileServer(t)
	var ids []string
	for _, name := range []string{"a", "b", "c"} {
		task, _, err := st.Register(store.Observed{
			WireName: name, Worktree: filepath.ToSlash(filepath.Join(dir, name)), Runner: "claude",
		})
		if err != nil {
			t.Fatal(err)
		}
		// The order only lands on pinned cards, and the board pins before it orders.
		if err := st.SetPinned(task.ID, true); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}

	body := `{"ids":["room-e~` + ids[2] + `","room-e~` + ids[0] + `","` + ids[1] + `"]}`
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/tasks/pin-order",
		strings.NewReader(body)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("pin-order answered %d: %s", rec.Code, rec.Body.String())
	}

	want := map[string]float64{ids[2]: 0, ids[0]: 1, ids[1]: 2}
	for id, rank := range want {
		task, err := st.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.Rank != rank {
			t.Errorf("card %s has rank %v, wanted %v", id, task.Rank, rank)
		}
	}
}
