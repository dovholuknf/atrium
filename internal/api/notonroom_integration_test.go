//go:build integration

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPatchOfACardThisRoomDoesNotHoldNamesIt(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	srv, _, _ := fileServer(t)
	srv.Room = "claude-room-e"

	req := httptest.NewRequest(http.MethodPatch, "/v1/tasks/nosuchcard", strings.NewReader(`{"group":"g"}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("answered %d %s, want 404", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "card nosuchcard is not on room claude-room-e") || strings.Contains(body, "sql") {
		t.Fatalf("the not-found said %s", body)
	}
}
