package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
)

// cardReplyTime takes the phone page's own clock for one reply, sent only while its replytime switch is on, and puts
// it in the daemon log as one `[replytime]` line.
func (s *Server) cardReplyTime(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<15))
	if err != nil || !json.Valid(raw) {
		writeErr(w, http.StatusBadRequest, errReplyTime)
		return
	}
	var one bytes.Buffer
	if json.Compact(&one, raw) != nil {
		writeErr(w, http.StatusBadRequest, errReplyTime)
		return
	}
	log.Printf("[replytime] card=%s %s", r.PathValue("id"), one.String())
	w.WriteHeader(http.StatusNoContent)
}

var errReplyTime = errors.New("body must be one JSON value under 32 KB")
