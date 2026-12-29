//go:build integration

package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHaltedStoreDoesNotOpenTheBoard(t *testing.T) {
	d := newFakeIDP(t).on(t)
	if err := d.st.Close(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	d.AuthGuard(okHandler()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("with the store gone the board answered %d %q, wanted 503", rec.Code, rec.Body)
	}
}
