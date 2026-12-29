package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/rules"
)

// GET /v1/scm/has?repo=host/org/repo says whether this room holds a checkout, so the hub can place a link there. A 404
// from an older room reads as "does not know".
func (s *Server) scmHas(w http.ResponseWriter, r *http.Request) {
	slug := strings.Trim(strings.TrimSpace(r.URL.Query().Get("repo")), "/")
	if !rules.RepoSlug(slug) {
		writeErr(w, http.StatusBadRequest, errors.New("repo is host/org/repo, like github.com/openziti/ziti"))
		return
	}
	parts := strings.Split(slug, "/")
	host, org, repo := strings.ToLower(parts[0]), parts[1], parts[2]
	writeJSON(w, http.StatusOK, map[string]bool{"has": s.haveCheckout(s.providerByHost(host), host, org, repo)})
}
