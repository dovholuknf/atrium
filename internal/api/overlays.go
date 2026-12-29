package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/dovholuknf/atrium/internal/base/edge"
)

// The board's side of reaching atrium from elsewhere. The daemon owns the share's process. A missing handler is a 501,
// so the API serves without a daemon.

func (s *Server) getOverlays(w http.ResponseWriter, r *http.Request) {
	if s.Overlays == nil {
		writeJSON(w, http.StatusOK, map[string]any{"overlays": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"overlays": s.Overlays()})
}

func (s *Server) putOverlay(w http.ResponseWriter, r *http.Request) {
	if s.SaveOverlay == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.SaveOverlay(r.PathValue("kind"), body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.afterOverlayChange(w)
}

func (s *Server) startOverlay(w http.ResponseWriter, r *http.Request) {
	if s.StartOverlay == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	// A refusal here is a misconfiguration, not a server fault: no identity,
	// no service, a mode that is not a mode.
	if err := s.StartOverlay(r.PathValue("kind")); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.afterOverlayChange(w)
}

func (s *Server) stopOverlay(w http.ResponseWriter, r *http.Request) {
	if s.StopOverlay == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	if err := s.StopOverlay(r.PathValue("kind")); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.afterOverlayChange(w)
}

// setupOverlay gets this machine ready to share. The tool's output comes back either way.
func (s *Server) setupOverlay(w http.ResponseWriter, r *http.Request) {
	if !edge.LocalOperator(r) {
		writeErr(w, http.StatusForbidden, errors.New("set up overlays from the machine they are for"+edge.ProxyNote(r)))
		return
	}
	if s.SetupOverlay == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, err := s.SetupOverlay(r.PathValue("kind"), body)
	s.answerSetup(w, out, err)
}

func (s *Server) teardownOverlay(w http.ResponseWriter, r *http.Request) {
	if !edge.LocalOperator(r) {
		writeErr(w, http.StatusForbidden, errors.New("set up overlays from the machine they are for"+edge.ProxyNote(r)))
		return
	}
	if s.TeardownOverlay == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	out, err := s.TeardownOverlay(r.PathValue("kind"))
	s.answerSetup(w, out, err)
}

// answerSetup returns the new state and what the tool said, and broadcasts
// either way: a setup that failed still changes what the panel should show.
func (s *Server) answerSetup(w http.ResponseWriter, out string, err error) {
	var state any = []any{}
	if s.Overlays != nil {
		state = s.Overlays()
	}
	s.Broadcast("overlays", state)

	msg := ""
	code := http.StatusOK
	if err != nil {
		msg = err.Error()
		// The operator's to fix, not a server fault: a spent token, a machine
		// that is already enabled, a tool that is not installed.
		code = http.StatusBadRequest
	}
	writeJSON(w, code, map[string]any{
		"overlays": state, "output": out, "error": msg, "ok": err == nil,
	})
}

// inspectToken reads a token without acting on it, so somebody can see which
// network it belongs to and whether it is still good before spending it.
func (s *Server) inspectToken(w http.ResponseWriter, r *http.Request) {
	if s.InspectToken == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	claims, err := s.InspectToken(body.Token)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, claims)
}

// afterOverlayChange answers with the new state and tells every open board.
func (s *Server) afterOverlayChange(w http.ResponseWriter) {
	var state any = []any{}
	if s.Overlays != nil {
		state = s.Overlays()
	}
	s.Broadcast("overlays", state)
	writeJSON(w, http.StatusOK, map[string]any{"overlays": state})
}

// reserveName holds a zrok name, so the board's address survives a restart. Answers with the string to put in the
// share's config.
func (s *Server) reserveName(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sel, err := s.ReserveName(body.Namespace, body.Name)
	if err != nil {
		// The operator has to act on every reason this fails, so the message goes through.
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": sel})
}

// setApiEndpoint chooses which zrok environment atrium uses and points it at an instance. An empty endpoint means
// zrok's own default.
func (s *Server) setApiEndpoint(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint string `json:"endpoint"`
		Own      bool   `json:"own"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.SetApiEndpoint(body.Own, body.Endpoint); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.afterOverlayChange(w)
}

// zitiServices reports what this identity may bind. Always 200: a refusal is a sentence the panel shows.
func (s *Server) zitiServices(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Capabilities())
}

// zrokAccount reports what the zrok account is using. Always 200, as in `zitiServices`.
func (s *Server) zrokAccount(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.ZrokAccount())
}

// Lending one session, over a share that reaches nothing else. Apart from the overlay routes, which publish the whole
// board.

func (s *Server) listGuestShares(w http.ResponseWriter, r *http.Request) {
	docs := any([]any{})
	if s.DocShares != nil {
		docs = s.DocShares()
	}
	if s.GuestShares == nil {
		writeJSON(w, http.StatusOK, map[string]any{"shares": []any{}, "docs": docs})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": s.GuestShares(), "docs": docs})
}

func (s *Server) shareCard(w http.ResponseWriter, r *http.Request) {
	if s.ShareCard == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	var body struct {
		// public is a link anyone with it can open. private needs zrok on the
		// other end, which is a different audience entirely.
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, err := s.ShareCard(r.PathValue("id"), body.Mode)
	if err != nil {
		// 400: everything that fails here is the operator's to fix.
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) unshareCard(w http.ResponseWriter, r *http.Request) {
	if s.StopCardShare == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	if err := s.StopCardShare(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type overlayErr string

func (e overlayErr) Error() string { return string(e) }

const errNoOverlays overlayErr = "this daemon was built without overlay support"
