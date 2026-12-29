//go:build integration

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

func reproFinished(t *testing.T, st *store.Store) *store.Task {
	t.Helper()
	c := cardIn(t, st, t.TempDir())
	if err := st.SetStatus(c.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	return c
}

func reproDo(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

// Pass 1 bug 2: a prune body that does not parse must be refused, not read as "every finished card".
func TestReproPruneMalformedBodyRemovesEverything(t *testing.T) {
	t.Parallel()
	srv, st, _ := fileServer(t)
	c := reproFinished(t, st)
	rec := reproDo(srv.Handler(), http.MethodPost, "/v1/tasks/prune", `{"older_than_hours":"24"}`)
	if _, err := st.Get(c.ID); err != nil {
		t.Fatalf("a malformed prune body answered %d %s and removed the finished card", rec.Code, rec.Body.String())
	}
}

// Pass 1 bug 2: an archive-workers body that does not parse must not run the real archive.
func TestReproArchiveWorkersMalformedBodyIsNotADryRun(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)
	real := false
	srv.ArchiveWorkers = func(dryRun bool) (any, error) {
		real = real || !dryRun
		return map[string]any{}, nil
	}
	rec := reproDo(srv.Handler(), http.MethodPost, "/v1/tasks/archive-workers", `{"dry_run":"true"}`)
	if real {
		t.Fatalf("a malformed dry_run body answered %d and ran the real archive", rec.Code)
	}
}
