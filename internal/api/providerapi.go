package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/store"
)

// The routes a provider answers on. Every refusal runs before any write, so a refused body changes nothing.

// makeWorktreeDeadline bounds `git worktree add`, which can check out a large tree or wait on a credential prompt.
const makeWorktreeDeadline = 3 * time.Minute

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request) {
	rows, err := s.st.Providers()
	if err != nil {
		s.fail(w, err)
		return
	}
	if rows == nil {
		rows = []*store.Provider{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": rows})
}

// saveProvider creates or updates one. Refused, before any write, when worktrees go off while their directory holds
// something, or the root nests in another provider's.
func (s *Server) saveProvider(w http.ResponseWriter, r *http.Request) {
	var p store.Provider
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	p.Name = r.PathValue("name")

	all, err := s.st.Providers()
	if err != nil {
		s.fail(w, err)
		return
	}
	var had *store.Provider
	for _, x := range all {
		if strings.EqualFold(x.Name, p.Name) {
			had = x
		}
	}

	// Only turning worktrees off reads the filesystem: turning them on orphans nothing.
	if had != nil && had.Worktrees && !p.Worktrees {
		blockers, err := worktreeRootBlockers(had.WorktreeRoot)
		if err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
		if len(blockers) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":    blockerMessage(had.Name, had.WorktreeRoot, blockers),
				"blockers": blockers,
			})
			return
		}
	}
	if err := providerOverlap(all, p); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	saved, err := s.st.SaveProvider(p)
	if err != nil {
		if halted, _ := s.st.Halted(); halted {
			s.fail(w, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.Broadcast("providers", saved)
	writeJSON(w, http.StatusOK, saved)
}

// deleteProvider removes a provider. Refused while its worktree support is on, or those directories would be described
// by nothing.
func (s *Server) deleteProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p, err := s.st.Provider(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, errNoProvider)
		return
	}
	if p.Worktrees {
		blockers, err := worktreeRootBlockers(p.WorktreeRoot)
		if err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
		if len(blockers) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":    blockerMessage(p.Name, p.WorktreeRoot, blockers),
				"blockers": blockers,
			})
			return
		}
	}
	if err := s.st.DeleteProvider(name); err != nil {
		s.fail(w, err)
		return
	}
	// No card is touched: its directory outlives the row that describes it.
	s.Broadcast("providers", map[string]any{"deleted": p.Name})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// checkWorktrees asks the refusal's question without saving anything, so
// somebody clearing the directory can find out whether they are done yet.
func (s *Server) checkWorktrees(w http.ResponseWriter, r *http.Request) {
	p, err := s.st.Provider(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errNoProvider)
		return
	}
	blockers, err := worktreeRootBlockers(p.WorktreeRoot)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"clear": false, "error": err.Error(), "blockers": []blocker{},
		})
		return
	}
	if blockers == nil {
		blockers = []blocker{}
	}
	out := map[string]any{"clear": len(blockers) == 0, "blockers": blockers}
	if len(blockers) > 0 {
		out["error"] = blockerMessage(p.Name, p.WorktreeRoot, blockers)
	}
	writeJSON(w, http.StatusOK, out)
}

// discoverNow adopts what is under the root. A root it could not read is a 200 with the error in the body, since the
// rows are untouched.
func (s *Server) discoverNow(w http.ResponseWriter, r *http.Request) {
	p, err := s.st.Provider(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errNoProvider)
		return
	}
	d := discoverProvider(s.st, p)
	if err := s.st.RecordProviderScan(p.Name, d.Summary, d.Error); err != nil {
		s.fail(w, err)
		return
	}
	s.Broadcast("providers", map[string]any{"scanned": p.Name})
	writeJSON(w, http.StatusOK, d)
}

// listProviderRepos answers with the rows and whether each is on disk right
// now. Presence is computed here on every read and stored nowhere.
func (s *Server) listProviderRepos(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	repos, err := s.st.ProviderRepos(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, errNoProvider)
		return
	}
	fillPresence(repos)
	orgs, _ := s.st.ProviderOrgs(name)
	if repos == nil {
		repos = []*store.ProviderRepo{}
	}
	if orgs == nil {
		orgs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos, "orgs": orgs})
}

// saveProviderRepo adds or updates one row. It may name a repo not yet on disk.
func (s *Server) saveProviderRepo(w http.ResponseWriter, r *http.Request) {
	var rec store.ProviderRepo
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&rec); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rec.Provider = r.PathValue("name")
	saved, err := s.st.SaveProviderRepo(rec)
	if err != nil {
		if halted, _ := s.st.Halted(); halted {
			s.fail(w, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	one := []*store.ProviderRepo{saved}
	fillPresence(one)
	s.Broadcast("providers", map[string]any{"repo": saved})
	writeJSON(w, http.StatusOK, one[0])
}

// forgetProviderRepo is the only thing that deletes a row. Discovery never does, so it is safe while a root is missing.
func (s *Server) forgetProviderRepo(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	org, repo := r.URL.Query().Get("org"), r.URL.Query().Get("repo")
	if repo == "" {
		writeErr(w, http.StatusBadRequest, errors.New("which repository"))
		return
	}
	if hide := r.URL.Query().Get("hide"); hide != "" {
		if err := s.st.HideProviderRepo(name, org, repo, hide == "1" || hide == "true"); err != nil {
			s.fail(w, err)
			return
		}
	} else if err := s.st.ForgetProviderRepo(name, org, repo); err != nil {
		s.fail(w, err)
		return
	}
	s.Broadcast("providers", map[string]any{"repos": name})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// listRepoWorktrees asks git what worktrees one repository has. Apart from the repository list, because it costs a
// process per repository.
func (s *Server) listRepoWorktrees(w http.ResponseWriter, r *http.Request) {
	p, err := s.st.Provider(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errNoProvider)
		return
	}
	repoPath := store.ProviderPath(p.Root, r.URL.Query().Get("org"), r.URL.Query().Get("repo"))
	out := worktreesOf(repoPath)
	if out == nil {
		// Not an error: the checkout is still a directory a card can start in.
		out = []projectWorktree{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"worktrees": out})
}

// ── making a worktree ───────────────────────────────────

type worktreeRequest struct {
	Org    string `json:"org"`
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
}

// makeProviderWorktree runs `git worktree add` as an argv, with no shell. Atrium chooses the path from the declared
// layout.
func (s *Server) makeProviderWorktree(w http.ResponseWriter, r *http.Request) {
	p, err := s.st.Provider(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errNoProvider)
		return
	}
	var req worktreeRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !p.Worktrees {
		writeErr(w, http.StatusBadRequest, errors.New(
			"worktree support is off for "+p.Name+". turn it on and give it a folder first"))
		return
	}
	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		writeErr(w, http.StatusBadRequest, errors.New("which branch"))
		return
	}

	if climbs(req.Org) || climbs(req.Repo) || checkBranchName(r.Context(), branch) != nil {
		writeErr(w, http.StatusBadRequest, errors.New("that org, repository or branch is not a name"))
		return
	}

	repoPath := store.ProviderPath(p.Root, req.Org, req.Repo)
	if repoPath == "" {
		writeErr(w, http.StatusBadRequest, errors.New("which repository"))
		return
	}
	slug := strings.Trim(strings.TrimSpace(req.Repo), "/")
	if org := strings.Trim(strings.TrimSpace(req.Org), "/"); org != "" {
		slug = org + "/" + slug
	}
	if !gitsync.ValidName(slug) {
		writeErr(w, http.StatusBadRequest, errors.New(slug+" is not a repository name"))
		return
	}
	if err := checkBranchName(r.Context(), branch); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Atrium does not clone here: a repository that is not there is a refusal.
	if !isCheckout(filepath.FromSlash(repoPath)) {
		writeErr(w, http.StatusBadRequest, errors.New(
			repoPath+" is not a git checkout, so there is nothing to make a worktree of. "+
				"atrium does not clone"))
		return
	}

	// Already there is the answer, not an error, so pressing make twice works.
	for _, wt := range worktreesOf(repoPath) {
		if strings.EqualFold(wt.Branch, branch) {
			writeJSON(w, http.StatusOK, map[string]any{
				"path": wt.Path, "existed": true, "branch": wt.Branch,
			})
			return
		}
	}

	dest := worktreeDest(p.WorktreeRoot, req.Org, req.Repo, branch)
	if dest == "" {
		writeErr(w, http.StatusBadRequest, errors.New("which repository"))
		return
	}
	if _, err := os.Stat(safepath.NoNUL(filepath.FromSlash(dest))); err == nil {
		// Two branch names can land on one directory: see `flattenBranch`.
		writeErr(w, http.StatusConflict, errors.New(
			dest+" already exists but is not a worktree of that branch. "+
				"move it aside, or use a different branch name"))
		return
	}
	// A provider's root is never created: a typo would become a directory that discovery calls empty.
	if err := os.MkdirAll(safepath.NoNUL(filepath.Dir(filepath.FromSlash(dest))), 0o755); err != nil {
		s.fail(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), makeWorktreeDeadline)
	defer cancel()

	// A missing branch is made off the repository's own HEAD, since repositories under one root disagree about main and
	// master.
	made := !branchExists(ctx, repoPath, branch)
	add := gitexec.WorktreeAdd{Path: filepath.FromSlash(dest), Commitish: branch}
	if made {
		add = gitexec.WorktreeAdd{Path: filepath.FromSlash(dest), NewBranch: branch}
	}
	out, err := gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(repoPath), Combined: true}, add)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New(
			"git could not make that worktree: "+strings.TrimSpace(tailLines(string(out)))))
		return
	}
	s.scopeHub(filepath.FromSlash(dest))
	s.setupWorktree(ctx, p.Host, req.Org, req.Repo, dest)
	writeJSON(w, http.StatusOK, map[string]any{
		"path": dest, "existed": false, "branch": branch, "created_branch": made,
	})
}

// worktreeDest is `<worktree_root>/<org>/<repo>/<branch>`, which is the layout
// already on this machine.
func worktreeDest(root, org, repo, branch string) string {
	base := store.ProviderPath(root, org, repo)
	if base == "" {
		return ""
	}
	dest := base + "/" + flattenBranch(branch)
	if strings.Contains(dest, "..") {
		return ""
	}
	return dest
}

// climbs is whether a name has a `.` or `..` segment, which would leave the folder it is joined under.
func climbs(name string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(name, "\\", "/"), "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// flattenBranch turns `feature/thing` into `feature-thing`, so a removed worktree leaves no empty parent that would
// block the toggle. The caller reports a collision of `a/b` and `a-b`.
func flattenBranch(b string) string {
	b = strings.TrimSpace(b)
	b = strings.ReplaceAll(b, "\\", "/")
	return strings.Trim(strings.ReplaceAll(b, "/", "-"), "-")
}

// branchExists asks git, so a name that is already a branch is checked out
// rather than refused as a duplicate.
func branchExists(ctx context.Context, repo, branch string) bool {
	_, err := gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(repo)}, gitexec.RevParseVerify{Rev: "refs/heads/" + branch, Quiet: true})
	return err == nil
}

// tailLines keeps the end of a command's output, which is where git puts the
// reason, bounded so an error is a message rather than a transcript.
func tailLines(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\r\n"), "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	return strings.Join(lines, "\n")
}

// scopeHub stamps this room's forwarder on a worktree just made. See Server.ScopeHub.
func (s *Server) scopeHub(dir string) {
	if s.ScopeHub != nil {
		s.ScopeHub(dir)
	}
}
