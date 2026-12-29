package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

// roomUsage is the whole room's spend in buckets, for the usage tab. Bounded in SQL.
func (s *Server) roomUsage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	until := time.Now().UTC()
	if v := q.Get("until"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("until is not an RFC 3339 time"))
			return
		}
		until = t
	}
	since := until.Add(-time.Hour)
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("since is not an RFC 3339 time"))
			return
		}
		since = t
	}
	bucket := 60
	if v := q.Get("bucket"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, errors.New("bucket is a number of seconds, at least 1"))
			return
		}
		bucket = n
	}
	group := q.Get("group")
	if group != "" && group != store.UsageByDept && group != store.UsageByLauncher {
		writeErr(w, http.StatusBadRequest, errors.New("group is dept or launcher"))
		return
	}
	out, err := s.st.UsageBucketsBy(since, until, bucket, q.Get("card"), group)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// A card's token use on record, for its details and nowhere else. The daemon
// owns the reading and the rows. See internal/daemon/usage.go.
func (s *Server) cardUsage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.st.Get(id); err != nil {
		s.fail(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	v, err := s.UsageOf(id, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
