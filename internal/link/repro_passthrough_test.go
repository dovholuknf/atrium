package link

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// bigJSON is a valid JSON object larger than max bytes, so reading it through a limit cuts it.
func bigJSON(max int) string { return `{"note":"` + strings.Repeat("x", max+1024) + `"}` }

// Quality audit, pass 1 bug 8: a card reply too big to retag is passed through whole, not cut at the cap.
func TestReproRetagCardPassesABigBodyWhole(t *testing.T) {
	want := bigJSON(8 << 20)
	req := httptest.NewRequest("GET", "/v1/tasks/c1", nil)
	req = req.WithContext(context.WithValue(req.Context(), taggedKey{}, "sparta"))
	res := &http.Response{StatusCode: 200, Request: req, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(want)), ContentLength: int64(len(want))}
	if err := (&Proxy{}).retagCard(res); err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	if len(got) != len(want) {
		t.Fatalf("the body is %d bytes, was %d, under a declared length of %d", len(got), len(want), res.ContentLength)
	}
}

// Quality audit, pass 1 bug 8: the same for a health reply.
func TestReproRewriteHealthPassesABigBodyWhole(t *testing.T) {
	want := bigJSON(1 << 20)
	req := httptest.NewRequest("GET", "/v1/health", nil)
	res := &http.Response{StatusCode: 200, Request: req, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(want)), ContentLength: int64(len(want))}
	if err := (&Proxy{boardID: "b"}).rewriteHealth(res); err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	if len(got) != len(want) {
		t.Fatalf("the body is %d bytes, was %d, under a declared length of %d", len(got), len(want), res.ContentLength)
	}
}
