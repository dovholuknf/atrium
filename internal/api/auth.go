package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/dovholuknf/atrium/internal/base/edge"
)

// Configuring the login in front of the published board. The client secret is never sent back, only whether there is
// one.

// authLimit bounds an auth configuration, which is four strings and a list.
const authLimit = 64 << 10

func (s *Server) getAuth(w http.ResponseWriter, r *http.Request) {
	if s.AuthConfig == nil {
		writeErr(w, http.StatusNotImplemented, overlayErr("this daemon has no login support"))
		return
	}
	writeJSON(w, http.StatusOK, s.AuthConfig())
}

func (s *Server) putAuth(w http.ResponseWriter, r *http.Request) {
	if s.SaveAuth == nil {
		writeErr(w, http.StatusNotImplemented, overlayErr("this daemon has no login support"))
		return
	}
	// Loopback operator only: anybody signed in to a published board could otherwise turn the login off.
	if !edge.LocalOperator(r) {
		writeErr(w, http.StatusForbidden, overlayErr("the login is changed from the machine "+
			"the board runs on"+edge.ProxyNote(r)))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, authLimit))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Decoded only to confirm it is JSON. The daemon owns the shape and the refusals.
	var probe map[string]any
	if err := json.Unmarshal(body, &probe); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.SaveAuth(body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.AuthConfig())
}
