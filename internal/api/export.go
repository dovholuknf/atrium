package api

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// Atrium's configuration, out to a file and back.

// exportLimit bounds what will be read as a configuration.
const exportLimit = 4 << 20

// exportConfig writes this atrium's configuration, under a dated filename.
func (s *Server) exportConfig(w http.ResponseWriter, r *http.Request) {
	if s.BuildExport == nil {
		writeErr(w, http.StatusNotImplemented, overlayErr("this daemon cannot export its configuration"))
		return
	}
	out, err := s.BuildExport()
	if err != nil {
		// The export refuses when something looks like a credential, which is the operator's to fix.
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := "atrium-config-" + time.Now().UTC().Format("20060102") + ".json"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	enc := json.NewEncoder(w)
	// Indented, because this is going into a repository and a diff of one long
	// line is not a diff anybody can read.
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}

// importConfig says what reading one back would do. `?apply=1` writes and `?force=1` overwrites what is already set.
func (s *Server) importConfig(w http.ResponseWriter, r *http.Request) {
	if s.ApplyImport == nil {
		writeErr(w, http.StatusNotImplemented, overlayErr("this daemon cannot import a configuration"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, exportLimit))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	q := r.URL.Query()
	out, err := s.ApplyImport(body, q.Get("apply") == "1", q.Get("force") == "1")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
