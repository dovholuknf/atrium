package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
)

// PreviewsAPI is one machine's "Share previews with anyone": the room's own, or the hub's. The board talks to the same
// routes on either, and the hub answers them itself when no room is named.
type PreviewsAPI interface {
	View() any
	Save(body []byte) error
	Remove() error
	SetOn(on bool) error
	Check(body []byte) any
	StopPage(id string) error
	ServeHeld(w http.ResponseWriter, r *http.Request, id, rest string)
}

func (s *Server) previewsDo(w http.ResponseWriter, r *http.Request, do func(p PreviewsAPI) error) {
	if s.Previews == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	if err := do(s.Previews); err != nil {
		s.docShareFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.Previews.View())
}

func (s *Server) previewsView(w http.ResponseWriter, r *http.Request) {
	if s.Previews == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	writeJSON(w, http.StatusOK, s.Previews.View())
}

func (s *Server) previewsSave(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	s.previewsDo(w, r, func(p PreviewsAPI) error {
		if err := p.Save(body); err != nil {
			return &DocShareError{Code: http.StatusBadRequest, Msg: err.Error()}
		}
		return nil
	})
}

func (s *Server) previewsRemove(w http.ResponseWriter, r *http.Request) {
	s.previewsDo(w, r, func(p PreviewsAPI) error { return p.Remove() })
}

func (s *Server) previewsSetOn(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.previewsDo(w, r, func(p PreviewsAPI) error {
			if err := p.SetOn(on); err != nil {
				return &DocShareError{Code: http.StatusBadRequest, Msg: err.Error()}
			}
			return nil
		})
	}
}

func (s *Server) previewsCheck(w http.ResponseWriter, r *http.Request) {
	if s.Previews == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	writeJSON(w, http.StatusOK, s.Previews.Check(body))
}

func (s *Server) previewsStopPage(w http.ResponseWriter, r *http.Request) {
	s.previewsDo(w, r, func(p PreviewsAPI) error { return p.StopPage(r.PathValue("id")) })
}

func (s *Server) previewsSetup(w http.ResponseWriter, r *http.Request) {
	if s.DocShareSetup == nil {
		writeErr(w, http.StatusNotFound, errors.New("not here"))
		return
	}
	writeJSON(w, http.StatusOK, s.DocShareSetup())
}

// previewsHeld is what the hub asks of a room for a page of its share. The room answers it from its own snapshot.
func (s *Server) previewsHeld(w http.ResponseWriter, r *http.Request) {
	if s.Previews == nil {
		writeErr(w, http.StatusNotImplemented, errNoOverlays)
		return
	}
	s.Previews.ServeHeld(w, r, r.PathValue("id"), strings.TrimPrefix(r.PathValue("rest"), "/"))
}
