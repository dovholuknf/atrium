package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

// GET /v1/usage/export?since=<RFC 3339>, default seven days ago: the usage rows, one JSON object per line.
func (s *Server) usageExport(w http.ResponseWriter, r *http.Request) {
	since := time.Now().UTC().Add(-7 * 24 * time.Hour)
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("since is not an RFC 3339 time"))
			return
		}
		since = t
	}
	enc := json.NewEncoder(w)
	started := false
	err := s.st.SessionUsageSince(since, func(u *store.SessionUsage) error {
		if !started {
			w.Header().Set("Content-Type", "application/x-ndjson")
			started = true
		}
		return enc.Encode(u)
	})
	if err != nil {
		if !started {
			s.fail(w, err)
			return
		}
		log.Printf("[api] usage export ended early: %v", err)
		return
	}
	if !started {
		w.Header().Set("Content-Type", "application/x-ndjson")
	}
}
