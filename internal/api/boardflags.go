package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/dovholuknf/atrium/internal/base/boardflags"
)

// getFlags answers the board's flags as this room keeps them. Through a hub the hub answers instead, from its own.
func (s *Server) getFlags(w http.ResponseWriter, r *http.Request) {
	raw, _ := s.st.Setting(boardflags.Setting)
	writeJSON(w, http.StatusOK, boardflags.Read(raw))
}

func (s *Server) putFlags(w http.ResponseWriter, r *http.Request) {
	var in boardflags.View
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err == nil {
		err = json.Unmarshal(b, &in)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	v, err := boardflags.Encode(in.Flags)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.SetSetting(boardflags.Setting, v); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if s.MicChanged != nil {
		go s.MicChanged(boardflags.MicOn(v))
	}
	writeJSON(w, http.StatusOK, boardflags.Read(v))
}

// pageFlag is the hub's answer when it sent one, and otherwise this room's own flags.
func (s *Server) pageFlag(r *http.Request, header string, pick func(previews, markup, live bool) bool) bool {
	if v := r.Header.Get(header); v != "" {
		return v == "1"
	}
	raw, _ := s.st.Setting(boardflags.Setting)
	return pick(boardflags.Pages(raw))
}
