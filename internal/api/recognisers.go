package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/dovholuknf/atrium/internal/base/rules"
)

// The recognisers: rows that say what a URL means, by a pattern and templates somebody wrote. See
// docs/runtime/scm-design.md.

func (s *Server) listRecognisers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.st.Recognisers()
	if err != nil {
		s.fail(w, err)
		return
	}
	if rows == nil {
		rows = []*rules.Recogniser{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"recognisers": rows})
}

func (s *Server) saveRecogniser(w http.ResponseWriter, r *http.Request) {
	var rec rules.Recogniser
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&rec); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rec.ID = r.PathValue("id")
	saved, err := s.st.SaveRecogniser(rec)
	if err != nil {
		if halted, _ := s.st.Halted(); halted {
			s.fail(w, err)
			return
		}
		// A pattern that does not compile is the caller's mistake, and the message names the position.
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.Broadcast("recognisers", saved)
	writeJSON(w, http.StatusOK, saved)
}

// deleteRecogniser removes a row. The cards it filled in stay.
func (s *Server) deleteRecogniser(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteRecogniser(r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.Broadcast("recognisers", map[string]string{"removed": r.PathValue("id")})
	w.WriteHeader(http.StatusNoContent)
}

// recognise turns one URL into the contents of a launch dialog. It starts nothing, so a browser can safely be pointed
// at it. A URL no row matches is a 404.
func (s *Server) recognise(w http.ResponseWriter, r *http.Request) {
	if s.Recognise == nil {
		writeErr(w, http.StatusNotImplemented, fmt.Errorf("no daemon wired"))
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, err := s.Recognise(body.URL)
	if errors.Is(err, rules.ErrNoRecogniser) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
