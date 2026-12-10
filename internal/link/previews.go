package link

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/edge"
)

// HubPreviews is the hub's own "Share previews with anyone". The cli package implements it over the hub's data directory
// and zrok, so this package never learns what a share is made of.
type HubPreviews interface {
	View() any
	Save(body []byte) error
	Remove() error
	SetOn(on bool) error
	Check(body []byte) any
	StopPage(id string) error
	// What a room asks: whether the hub's share is on, to record a page it holds, and to end one.
	RoomStatus() any
	RoomRegister(room string, body []byte) (any, error)
	RoomStop(room string, body []byte) error
}

// SetHubPreviews makes the hub answer `/v1/previews/` in the ALL view, and `/_hub/previews/` for its rooms.
func (p *Proxy) SetHubPreviews(a HubPreviews) { p.previews = a }

func previewsRoute(path string) bool {
	return path == "/v1/previews/share" || strings.HasPrefix(path, "/v1/previews/share/") || path == "/v1/previews/check" ||
		strings.HasPrefix(path, "/v1/previews/pages/")
}

// hubPreviewsBoard answers the board's settings calls when no room is named. Changes are the operator's, on the hub's
// machine, because anybody signed in to a published board reaches this route.
func (p *Proxy) hubPreviewsBoard(w http.ResponseWriter, r *http.Request) bool {
	if p.previews == nil || !previewsRoute(r.URL.Path) {
		return false
	}
	if _, named := p.roomFor(r); named {
		return false
	}
	if r.Method == http.MethodGet && r.URL.Path == "/v1/previews/share" {
		writeJSONBody(w, http.StatusOK, p.previews.View())
		return true
	}
	if !edge.LocalOperator(r) {
		writeErrBody(w, http.StatusForbidden, "sharing is changed from the machine the hub runs on"+edge.ProxyNote(r))
		return true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		writeErrBody(w, http.StatusBadRequest, err.Error())
		return true
	}
	var do func() error
	switch {
	case r.URL.Path == "/v1/previews/share" && r.Method == http.MethodPut:
		do = func() error { return p.previews.Save(body) }
	case r.URL.Path == "/v1/previews/share" && r.Method == http.MethodDelete:
		do = p.previews.Remove
	case r.URL.Path == "/v1/previews/share/on" && r.Method == http.MethodPost:
		do = func() error { return p.previews.SetOn(true) }
	case r.URL.Path == "/v1/previews/share/off" && r.Method == http.MethodPost:
		do = func() error { return p.previews.SetOn(false) }
	case r.URL.Path == "/v1/previews/check" && r.Method == http.MethodPost:
		writeJSONBody(w, http.StatusOK, p.previews.Check(body))
		return true
	case strings.HasPrefix(r.URL.Path, "/v1/previews/pages/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(r.URL.Path, "/v1/previews/pages/")
		do = func() error { return p.previews.StopPage(id) }
	default:
		return false
	}
	if err := do(); err != nil {
		writeErrBody(w, http.StatusBadRequest, err.Error())
		return true
	}
	writeJSONBody(w, http.StatusOK, p.previews.View())
	return true
}

// servePreviews is `/_hub/previews/...`, which a room reaches through the link: its answer is the room's name, from the
// link and not from the body.
func (p *Proxy) servePreviews(w http.ResponseWriter, r *http.Request, sub string) {
	if p.previews == nil {
		writeErrBody(w, http.StatusNotFound, "this hub has no previews share")
		return
	}
	if sub == "status" && r.Method == http.MethodGet {
		writeJSONBody(w, http.StatusOK, p.previews.RoomStatus())
		return
	}
	if r.Method != http.MethodPost || !edge.LocalOperator(r) {
		writeErrBody(w, http.StatusForbidden, "only a room on the link may do that")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		writeErrBody(w, http.StatusBadRequest, err.Error())
		return
	}
	var in struct {
		Room string `json:"room"`
	}
	_ = json.Unmarshal(body, &in)
	switch sub {
	case "pages":
		v, err := p.previews.RoomRegister(in.Room, body)
		if err != nil {
			writeErrBody(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSONBody(w, http.StatusOK, v)
	case "pages/stop":
		if err := p.previews.RoomStop(in.Room, body); err != nil {
			writeErrBody(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSONBody(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErrBody(w, http.StatusNotFound, "no such route")
	}
}

// FetchHeld asks a room for one file of a page it holds for the hub's share. Only that route is ever asked, and the
// room answers only pages it holds for a hub.
func (p *Proxy) FetchHeld(room, id, rest string, w http.ResponseWriter, r *http.Request) {
	if p.hub == nil || !p.hub.Has(room) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("This page is not available right now."))
		return
	}
	out := r.Clone(context.WithValue(r.Context(), roomKey{}, room))
	out.URL.Path = "/v1/previews/held/" + url.PathEscape(id) + "/" + rest
	out.URL.RawPath = ""
	out.URL.RawQuery = ""
	out.Method = http.MethodGet
	for _, h := range []string{"Cookie", "Authorization", "X-Atrium-Preview-Live", "Range", "If-None-Match", "If-Modified-Since"} {
		out.Header.Del(h)
	}
	p.proxy.ServeHTTP(w, out)
}

// DropHeld tells a room to forget a page it holds for the hub's share. Best effort: a room that is away keeps the
// snapshot until it is next asked, and the hub no longer serves it either way.
func (p *Proxy) DropHeld(room, id string) {
	if p.hub == nil || !p.hub.Has(room) {
		return
	}
	req, err := http.NewRequest(http.MethodDelete, "http://room/v1/previews/pages/"+url.PathEscape(id), nil)
	if err != nil {
		return
	}
	req = req.WithContext(context.WithValue(req.Context(), roomKey{}, room))
	req.Header.Set("Content-Type", "application/json")
	p.proxy.ServeHTTP(httptest.NewRecorder(), req)
}
