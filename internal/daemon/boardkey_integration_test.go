//go:build integration

package daemon

import (
	cryptotls "crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/edge"
)

func boardPost(h http.Handler, path, body string, mod func(*http.Request)) int {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:50000"
	if mod != nil {
		mod(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// The room decides who is human from its own key and the link, never from the hub being up.
func TestOnlyAHumanSessionDecidesOrAddsARule(t *testing.T) {
	d := testDaemon(t)
	board := d.BoardHandler()
	key := boardKey()
	if b, _ := os.ReadFile(filepath.Join(StateDir(), boardKeyFile)); strings.TrimSpace(string(b)) != key || key == "" {
		t.Fatalf("the key is not on disk: %q", b)
	}
	rule := `{"tool":"Bash","prefix":"go build","decision":"approve"}`
	routes := []struct{ path, body string }{
		{"/v1/permissions/nope/decide", `{"decision":"approve"}`},
		{"/v1/rules", rule},
		{"/v1/rules/import", `{"rules":[]}`},
		{"/v1/hub-auto", `{"seconds":0}`},
		{"/v1/settings", `{"global_auto":false}`},
	}
	for _, r := range routes {
		if c := boardPost(board, r.path, r.body, nil); c != http.StatusForbidden {
			t.Errorf("%s from an agent: %d, want 403", r.path, c)
		}
		wrong := func(q *http.Request) { q.Header.Set("X-Atrium-Room-Key", "guess") }
		if c := boardPost(board, r.path, r.body, wrong); c != http.StatusForbidden {
			t.Errorf("%s with a wrong key: %d, want 403", r.path, c)
		}
		withKey := func(q *http.Request) { q.AddCookie(&http.Cookie{Name: boardKeyCookie, Value: key}) }
		if c := boardPost(board, r.path, r.body, withKey); c == http.StatusForbidden {
			t.Errorf("%s from the room's own board: refused", r.path)
		}
		// The room never asks the hub, so a hub that is up or down changes nothing here.
		if c := boardPost(edge.MarkLink(board), r.path, r.body, nil); c == http.StatusForbidden {
			t.Errorf("%s through the link: refused", r.path)
		}
	}

	for _, c := range []struct{ method, path, body string }{
		{http.MethodDelete, "/v1/rules/nope", ""},
		{http.MethodPatch, "/v1/tasks/nope", `{"auto_approve":true}`},
	} {
		send := func(mod func(*http.Request)) int {
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			if mod != nil {
				mod(req)
			}
			rec := httptest.NewRecorder()
			board.ServeHTTP(rec, req)
			return rec.Code
		}
		if got := send(nil); got != http.StatusForbidden {
			t.Errorf("%s %s from an agent: %d, want 403", c.method, c.path, got)
		}
		if got := send(func(q *http.Request) { q.Header.Set("X-Atrium-Room-Key", key) }); got == http.StatusForbidden {
			t.Errorf("%s %s with the key: refused", c.method, c.path)
		}
	}
	if c := boardPost(board, "/v1/settings", `{"theme":"x"}`, nil); c == http.StatusForbidden {
		t.Errorf("a setting that is not auto mode was refused")
	}
	rec := httptest.NewRecorder()
	board.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/rules?room_key="+key, nil))
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Set-Cookie"), boardKeyCookie+"="+key) {
		t.Errorf("the key in a page load did not become a session: %d %v", rec.Code, rec.Header())
	}
	if strings.Contains(rec.Header().Get("Set-Cookie"), "Secure") {
		t.Errorf("a plain http session cookie is Secure, so the browser would drop it: %v", rec.Header())
	}
	rec = httptest.NewRecorder()
	tls := httptest.NewRequest(http.MethodGet, "/v1/rules?room_key="+key, nil)
	tls.TLS = &cryptotls.ConnectionState{}
	board.ServeHTTP(rec, tls)
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "Secure") {
		t.Errorf("a session cookie set over TLS is not Secure: %v", rec.Header())
	}
}
