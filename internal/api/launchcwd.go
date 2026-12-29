package api

import (
	"errors"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// GET /v1/launch/cwd?path=<dir>: is that a directory on this machine. The hub asks before it places an unscoped launch.
// A boolean only, which `POST /v1/launch` already gives away. See internal/link/launchroute.go.
func (s *Server) launchCwd(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("path"))
	// a share or device path is refused before any Stat: on Windows that opens SMB and hands the named host an NTLM hash
	if safepath.Network(raw) {
		writeErr(w, http.StatusBadRequest, errors.New("a network path is not a place to run"))
		return
	}
	// A relative path is relative to this daemon's own directory, which is not
	// what the caller meant by it. Not a directory, rather than a guess, and so is one that climbs with "..".
	path := filepath.FromSlash(raw)
	if raw == "" || !filepath.IsAbs(path) || strings.Contains(path, "..") {
		writeJSON(w, http.StatusOK, map[string]bool{"exists": false, "dir": false})
		return
	}
	fi, err := os.Stat(safepath.NoNUL(path))
	writeJSON(w, http.StatusOK, map[string]bool{
		"exists": err == nil,
		"dir":    err == nil && fi.IsDir(),
	})
}
