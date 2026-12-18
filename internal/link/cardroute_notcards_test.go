package link

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTaskRoutesThatAreNotCardsNameNoCard(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/v1/tasks/exist", nil)
	if id := cardNamedIn(r); id != "" {
		t.Fatalf("/v1/tasks/exist names card %q", id)
	}
}
