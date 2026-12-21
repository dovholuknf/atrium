package link

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/dovholuknf/atrium/internal/base/boardflags"
)

// hubFlagStore is the hub's setting table, when the hub has one. Without it a room answers for its own flags.
func (p *Proxy) hubFlagStore() HubSettings {
	st, _ := p.inventory().(HubSettings)
	return st
}

// hubFlags answers /v1/flags from the hub in every scope, so a board on any origin, browser or room reads the same.
func (p *Proxy) hubFlags(w http.ResponseWriter, r *http.Request) bool {
	st := p.hubFlagStore()
	if r.URL.Path != "/v1/flags" || st == nil {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		raw, err := st.HubSetting(boardflags.Setting)
		if err != nil {
			writeErrBody(w, http.StatusInternalServerError, err.Error())
			return true
		}
		writeJSONBody(w, http.StatusOK, boardflags.Read(raw))
	case http.MethodPut:
		var in boardflags.View
		b, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if err == nil {
			err = json.Unmarshal(b, &in)
		}
		v := ""
		if err == nil {
			v, err = boardflags.Encode(in.Flags)
		}
		if err != nil {
			writeErrBody(w, http.StatusBadRequest, err.Error())
			return true
		}
		if err := st.SetHubSetting(boardflags.Setting, v); err != nil {
			writeErrBody(w, http.StatusInternalServerError, err.Error())
			return true
		}
		go p.micChanged(v)
		writeJSONBody(w, http.StatusOK, boardflags.Read(v))
	default:
		writeErrBody(w, http.StatusMethodNotAllowed, "GET or PUT")
	}
	return true
}

// pageFlags sets the hub's flags on a page request for the room, "1" or "0", and leaves them off when the hub keeps
// none so the room answers from its own.
func (p *Proxy) pageFlags(out *http.Request) {
	for _, h := range []string{"X-Atrium-Previews", "X-Atrium-Markup", "X-Atrium-Preview-Live"} {
		out.Header.Del(h)
	}
	st := p.hubFlagStore()
	if st == nil {
		return
	}
	raw, err := st.HubSetting(boardflags.Setting)
	if err != nil {
		return
	}
	previews, markup, live := boardflags.Pages(raw)
	one := map[bool]string{true: "1", false: "0"}
	out.Header.Set("X-Atrium-Previews", one[previews])
	out.Header.Set("X-Atrium-Markup", one[markup])
	out.Header.Set("X-Atrium-Preview-Live", one[live])
}
