package api

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/cardroot"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/store"
)

// A worktree the card works in but its inventory does not list is recorded first, then freed under the same rules.

// adoptWorktree adds the card's own worktree and its branch to the inventory when they are missing. It adopts only a
// linked worktree of an agent-launched card, never a main checkout, a protected branch or a card the operator started.
func (s *Server) adoptWorktree(ctx context.Context, t *store.Task, rows []*store.CardResource) []*store.CardResource {
	if !slices.Contains(t.Tags, "origin:agent") {
		return rows
	}
	return s.adoptLinked(ctx, t, rows)
}

// adoptLinked is adoptWorktree for any card, for a close asked to remove the card's worktree as well.
func (s *Server) adoptLinked(ctx context.Context, t *store.Task, rows []*store.CardResource) []*store.CardResource {
	wt := strings.TrimSpace(t.Worktree)
	if wt == "" {
		return rows
	}
	for _, r := range rows {
		if r.Live() && r.Kind == store.ResWorktree && samePathFold(r.Ref, wt) {
			return rows
		}
	}
	if all, err := s.st.List(); err == nil {
		for _, o := range all {
			if o.ID != t.ID && o.ArchivedAt == nil && samePathFold(o.Worktree, wt) {
				return rows
			}
		}
	}
	dir := filepath.FromSlash(wt)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return rows
	}
	gctx, cancel := context.WithTimeout(ctx, closeGitWait)
	defer cancel()
	gitDir, err := gitIn(gctx, dir, gitexec.RevParseGitDirs{Absolute: true, GitDir: true})
	if err != nil {
		return rows
	}
	common, err := gitIn(gctx, dir, gitexec.RevParseGitDirs{Absolute: true, Common: true})
	if err != nil {
		return rows
	}
	gitDir, common = strings.TrimSpace(gitDir), strings.TrimSpace(common)
	if samePathFold(gitDir, common) {
		return rows
	}
	repo := filepath.ToSlash(filepath.Dir(filepath.Clean(common)))
	if _, err := s.st.AddResource(t.ID, store.ResWorktree, wt, repo); err != nil {
		return rows
	}
	if b, err := gitIn(gctx, dir, gitexec.SymbolicRef{Name: "HEAD", Short: true}); err == nil {
		b = strings.TrimSpace(b)
		switch strings.ToLower(b) {
		case "", "main", "master", "claude/main", "hub-main":
		default:
			live := false
			for _, r := range rows {
				live = live || (r.Live() && r.Kind == store.ResBranch && r.Ref == b && samePathFold(r.Detail, repo))
			}
			if !live {
				_, _ = s.st.AddResource(t.ID, store.ResBranch, b, repo)
			}
		}
	}
	if fresh, err := s.st.Resources(t.ID); err == nil {
		return fresh
	}
	return rows
}

// closeForeign is the card's folder when its inventory does not list it. Atrium did not make it, so a close keeps it
// unless asked to remove it as well. Why says why removing it is not offered.
type closeForeign struct {
	Path     string `json:"path"`
	Branch   string `json:"branch,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Main     bool   `json:"main,omitempty"`
	Dirty    int    `json:"dirty"`
	Unpushed int    `json:"unpushed"`
	Why      string `json:"why,omitempty"`
	// Tangent is a folder with no git, a tangent's scratch folder or a plain one, which terminate and clean up deletes.
	Tangent bool `json:"tangent,omitempty"`
	// InCardRoot is a worktree inside the room's card root, where only cards work, so its removal is offered ticked.
	InCardRoot bool `json:"in_card_root,omitempty"`
}

// inCardRoot says whether the folder lies inside this room's card root, links followed on both sides. False when
// either cannot be read.
func (s *Server) inCardRoot(dir string) bool {
	set, err := s.st.Setting(cardroot.Setting)
	if err != nil {
		return false
	}
	scm, _ := s.st.Setting(gitsync.SettingSCMRoot)
	root, err := cardroot.Resolve(set, gitsync.EffectiveSCMRoot(scm))
	if err != nil {
		return false
	}
	realRoot, err := safepath.Real(root)
	if err != nil {
		return false
	}
	real, err := safepath.Real(dir)
	return err == nil && insideOn(runtime.GOOS, realRoot, real)
}

// insideOn says whether p lies under root and is not root itself, on a machine whose GOOS is goos.
func insideOn(goos, root, p string) bool {
	return safepath.WithinOn(goos, root, p) && !safepath.SameOn(goos, root, p)
}

// plainDir is the Detail of a ResDir row for a plain folder outside the scratch root that clean up adopted.
const plainDir = "plain"

// plainKeep says why a plain folder, no git, is not deleted by clean up, or "" when it may be.
func (s *Server) plainKeep(path string) string {
	dir := filepath.Clean(filepath.FromSlash(path))
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return "it is not a git worktree"
	}
	under := func(a, b string) bool {
		return safepath.Within(b, a)
	}
	state := strings.TrimSpace(s.StateDir)
	if state != "" && under(dir, state) {
		return "it is in atrium's own folder"
	}
	home, _ := os.UserHomeDir()
	set, _ := s.st.Setting(cardroot.Setting)
	for _, root := range []string{home, s.scratchRoot(), state, strings.TrimSpace(set)} {
		if root != "" && under(filepath.Clean(filepath.FromSlash(root)), dir) {
			return "it holds " + filepath.ToSlash(root)
		}
	}
	return ""
}

// otherCardIn says another open card works in the folder, or "".
func (s *Server) otherCardIn(card, wt string) string {
	if all, err := s.st.List(); err == nil {
		for _, o := range all {
			if o.ID != card && o.ArchivedAt == nil && samePathFold(o.Worktree, wt) {
				return "another open card works in it"
			}
		}
	}
	return ""
}

// foreignWorktree describes the card's folder for a close whose inventory does not list it, or nil when it does.
func (s *Server) foreignWorktree(ctx context.Context, t *store.Task, rows []*store.CardResource) *closeForeign {
	wt := strings.TrimSpace(t.Worktree)
	if wt == "" {
		return nil
	}
	for _, r := range rows {
		if r.Live() && r.Kind == store.ResWorktree && samePathFold(r.Ref, wt) {
			return nil
		}
	}
	f := &closeForeign{Path: wt, Branch: strings.TrimSpace(t.Branch)}
	dir := filepath.FromSlash(wt)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		f.Why = "it is not on disk"
		return f
	}
	if slices.Contains(t.Tags, "tangent") && s.inScratch(wt) != "" {
		f.Tangent = true
		if all, err := s.st.List(); err == nil {
			for _, o := range all {
				if o.ID != t.ID && o.ArchivedAt == nil && samePathFold(o.Worktree, wt) {
					f.Why = "another open card works in it"
				}
			}
		}
		return f
	}
	gctx, cancel := context.WithTimeout(ctx, closeGitWait)
	defer cancel()
	gitDir, err := gitIn(gctx, dir, gitexec.RevParseGitDirs{Absolute: true, GitDir: true})
	common, err2 := gitIn(gctx, dir, gitexec.RevParseGitDirs{Absolute: true, Common: true})
	if err != nil || err2 != nil {
		f.Why = s.plainKeep(wt)
		if f.Why == "" {
			f.Tangent = true
			f.Why = s.otherCardIn(t.ID, wt)
		}
		return f
	}
	gitDir, common = strings.TrimSpace(gitDir), strings.TrimSpace(common)
	f.Repo = filepath.ToSlash(filepath.Dir(filepath.Clean(common)))
	f.Dirty, f.Unpushed, f.Branch = worktreeWork(ctx, wt)
	if samePathFold(gitDir, common) {
		f.Main, f.Why = true, "it is the repository's main checkout"
		return f
	}
	// adoptLinked never takes a protected branch, so the tick names only the folder.
	switch strings.ToLower(f.Branch) {
	case "main", "master", "claude/main", "hub-main":
		f.Branch = ""
	}
	if all, err := s.st.List(); err == nil {
		for _, o := range all {
			if o.ID != t.ID && o.ArchivedAt == nil && samePathFold(o.Worktree, wt) {
				f.Why = "another open card works in it"
				return f
			}
		}
	}
	f.InCardRoot = s.inCardRoot(dir)
	return f
}
