//go:build integration

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func zrokAccountGet(t *testing.T, srv *Server) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/overlays/zrok/account", nil))
	return rec
}

func TestTheAccountEndpointCarriesItsFailureRatherThanReturningOne(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	srv, _, _ := fileServer(t)
	srv.ZrokAccount = func() any {
		return map[string]any{"err": "could not reach the zrok instance"}
	}

	rec := zrokAccountGet(t, srv)
	if rec.Code != http.StatusOK {
		t.Fatalf("answered %d. a zrok instance that is down is something to show beside the "+
			"counters, not a failed request", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "could not reach") {
		t.Fatalf("the reason did not survive the round trip: %s", rec.Body.String())
	}
}

// A renamed field would paint zeroes, which looks like an empty account.
func TestTheAccountEndpointReportsTheCountsTheBoardReads(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	srv, _, _ := fileServer(t)
	srv.ZrokAccount = func() any {
		return map[string]any{
			"limited": true, "environments": 4, "shares": 3,
			"reserved_names": 34, "atrium_names": 6, "here_shares": 1, "here": true,
		}
	}

	body := zrokAccountGet(t, srv).Body.String()
	for _, field := range []string{
		"limited", "environments", "shares", "reserved_names", "atrium_names", "here_shares",
	} {
		if !strings.Contains(body, `"`+field+`"`) {
			t.Errorf("%q is not in the answer, so the panel draws nothing for it: %s", field, body)
		}
	}
}

func TestTheAccountEndpointIsAbsentWithoutADaemon(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)

	if rec := zrokAccountGet(t, srv); rec.Code != http.StatusNotFound {
		t.Fatalf("answered %d with no ZrokAccount wired, wanted 404", rec.Code)
	}
}
