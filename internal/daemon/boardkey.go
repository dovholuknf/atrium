package daemon

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/edge"
)

const (
	boardKeyFile   = "board.key"
	boardKeyCookie = "atrium_room_key"
	boardKeyQuery  = "room_key"
)

// boardKey is the room's own proof of a human, read from a file only the room's account can read. It is never fetched
// from the hub, so a room whose hub is down still accepts its human.
func boardKey() string {
	p := filepath.Join(StateDir(), boardKeyFile)
	if b, err := os.ReadFile(p); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b))
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	k := hex.EncodeToString(raw)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return ""
	}
	if err := os.WriteFile(p, []byte(k+"\n"), 0o600); err != nil {
		return ""
	}
	return k
}

// decidesForHuman is a route that approves a tool call, changes a standing rule or turns auto mode on, so only a human
// may call it. Auto mode rides the card's PATCH and the settings POST, so those are read for the field.
func decidesForHuman(r *http.Request) bool {
	switch r.Method {
	case http.MethodDelete:
		return strings.HasPrefix(r.URL.Path, "/v1/rules/")
	case http.MethodPatch:
		return strings.HasPrefix(r.URL.Path, "/v1/tasks/") && bodyHas(r, "auto_approve")
	case http.MethodPost:
	default:
		return false
	}
	switch r.URL.Path {
	case "/v1/rules", "/v1/rules/import", "/v1/hub-auto":
		return true
	case "/v1/settings":
		return bodyHas(r, "global_auto")
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/permissions/")
	return ok && strings.HasSuffix(rest, "/decide")
}

// bodyHas reports whether a JSON body names key, and leaves the body readable for the handler.
func bodyHas(r *http.Request, key string) bool {
	if r.Body == nil {
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	_, ok := m[key]
	return ok
}

// humanSession is a request from the hub's board through the room link, or one carrying the room's key. An agent on
// 127.0.0.1 has neither, whatever address it calls from.
func humanSession(r *http.Request) bool {
	if edge.ViaLink(r) {
		return true
	}
	want := boardKey()
	if want == "" {
		return false
	}
	got := r.Header.Get("X-Atrium-Room-Key")
	if c, err := r.Cookie(boardKeyCookie); err == nil && got == "" {
		got = c.Value
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// humanOnly refuses a decision or a rule from anything but a human session, and turns `?room_key=` on a page load into
// the cookie that board session is.
func humanOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if k := r.URL.Query().Get(boardKeyQuery); k != "" && r.Method == http.MethodGet && !edge.ViaLink(r) {
			if want := boardKey(); want != "" && subtle.ConstantTimeCompare([]byte(k), []byte(want)) == 1 {
				http.SetCookie(w, &http.Cookie{Name: boardKeyCookie, Value: want, Path: "/", HttpOnly: true,
					Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
				q := r.URL.Query()
				q.Del(boardKeyQuery)
				u := url.URL{Path: r.URL.Path, RawQuery: q.Encode()}
				http.Redirect(w, r, u.String(), http.StatusSeeOther)
				return
			}
		}
		if decidesForHuman(r) && !humanSession(r) {
			writeJSONError(w, http.StatusForbidden, "only a human session decides: open the board with the key in "+
				boardKeyFile+" in this room's state dir")
			return
		}
		next.ServeHTTP(w, r)
	})
}
