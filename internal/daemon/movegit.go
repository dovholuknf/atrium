package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/daemon/home"
	"github.com/dovholuknf/atrium/internal/daemon/hublink"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// moveGitPack is A's half of carrying the branch: a git bundle of the card's own commits, from the merge base with
// origin, or the whole branch with full. Only once frozen, so the tree is final.
func (d *Daemon) moveGitPack(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if f, _ := d.st.Frozen(t.ID); f == nil {
		small.WriteJSONErr(w, http.StatusConflict, store.ErrNotFrozen)
		return
	}
	if _, err := os.Stat(filepath.Join(t.Worktree, ".git")); err != nil {
		hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "skipped": moveNoWorktree})
		return
	}
	branch, err := moveBranch(t.Worktree)
	if err != nil {
		small.WriteJSONErr(w, http.StatusConflict, err)
		return
	}
	tip, err := moveGit(t.Worktree, gitexec.RevParse{Rev: "HEAD"})
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	tip = strings.TrimSpace(tip)
	origin, _ := moveGit(t.Worktree, gitexec.RemoteGetURL{Name: "origin"})
	base := ""
	if !in.Full {
		base = moveBase(t.Worktree)
	}
	ans := map[string]any{"ok": true, "branch": branch, "tip": tip, "base": base, "origin": strings.TrimSpace(origin), "hub_has": false}
	if base == tip {
		hublink.WriteJSONCode(w, http.StatusOK, ans)
		return
	}
	if !in.NoHub && !in.Full && moveRemoteHas(t.Worktree, branch, tip) {
		ans["hub_has"] = true
		hublink.WriteJSONCode(w, http.StatusOK, ans)
		return
	}
	dir, err := os.MkdirTemp("", "atrium-gitpack-")
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.ToSlash(filepath.Join(dir, "card.bundle"))
	revs := []string{branch}
	if base != "" {
		revs = append(revs, "^"+base)
	}
	if _, err := moveGit(t.Worktree, gitexec.BundleRevs{File: file, Revs: revs}); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	budget := int64(maxMoveBundle)
	data, err := readCapped(file, &budget)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errTooLarge) {
			code = http.StatusRequestEntityTooLarge
		}
		small.WriteJSONErr(w, code, fmt.Errorf("git bundle of %s: %w", branch, err))
		return
	}
	ans["git"] = data
	hublink.WriteJSONCode(w, http.StatusOK, ans)
}

const moveNoWorktree = "not a git worktree"

func moveBranch(dir string) (string, error) {
	branch, err := moveGit(dir, gitexec.RevParseAbbrevRef{Rev: "HEAD"})
	branch = strings.TrimSpace(branch)
	if err != nil || branch == "" || branch == "HEAD" {
		return "", errors.New("the card is not on a branch")
	}
	return branch, nil
}

// moveBase is the newest merge base of HEAD with the integration branch, read from every remote the worktree has, so a
// clone with only a hub remote still finds it. "" when none is known.
func moveBase(dir string) string {
	out, _ := moveGit(dir, gitexec.RemoteList{})
	base := ""
	for _, remote := range strings.Fields(out) {
		for _, name := range []string{"HEAD", "main", "master", "claude/main"} {
			got, err := moveGit(dir, gitexec.MergeBase{A: "HEAD", B: "refs/remotes/" + remote + "/" + name})
			got = strings.TrimSpace(got)
			if err != nil || got == "" || got == base {
				continue
			}
			if _, err := moveGit(dir, gitexec.IsAncestor{Commit: base, Of: got}); base == "" || err == nil {
				base = got
			}
		}
	}
	return base
}

// moveRemoteHas is whether any remote of the worktree already has the branch at tip, asked of the remote itself.
func moveRemoteHas(dir, branch, tip string) bool {
	out, _ := moveGit(dir, gitexec.RemoteList{})
	for _, remote := range strings.Fields(out) {
		got, err := moveGit(dir, gitexec.LsRemote{Remote: remote, Refs: []string{"refs/heads/" + branch}})
		if err == nil && strings.HasPrefix(strings.TrimSpace(got), tip) {
			return true
		}
	}
	return false
}

// moveWorktree is B's half: the branch lands in this room's clone of the repo and gets a worktree in a card home under
// the card root, as a launch with repo and branch does, so the launch that follows is not refused for its folder. A room
// with no usable card root keeps its worktree layout. The answer is the successor's cwd.
func (d *Daemon) moveWorktree(w http.ResponseWriter, r *http.Request, in *moveAsk) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	branch, base := strings.TrimSpace(in.Branch), strings.TrimSpace(in.Base)
	var made store.CardHome
	place := func(clone string) (string, error) {
		if _, err := d.CardRoot(); err != nil {
			return "", nil
		}
		clone = filepath.FromSlash(clone)
		row, _, err := d.MakeFlatHome(store.CardHomeWorktree, strings.TrimPrefix(branch, "claude/"), filepath.Base(clone), home.ClonePlace(clone)...)
		if err != nil {
			return "", err
		}
		made = row
		return row.Path, d.st.CardHomeWorktree(row.Path, filepath.ToSlash(clone), branch, base)
	}
	path, created, branchCreated, status, err := d.ap.MoveWorktree(ctx, in.Repo, branch, base, in.Git, strings.TrimSpace(in.Tip), in.Hub, place)
	if err != nil {
		if made.Path != "" {
			d.ReclaimHome(nil, made, true)
		}
		small.WriteJSONErr(w, status, err)
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "cwd": path, "created": created, "branch_created": branchCreated})
}

// moveUnworktree removes a worktree moveWorktree made, on an undo. With branch, the branch goes too. Refused while a live card sits in it.
func (d *Daemon) moveUnworktree(w http.ResponseWriter, r *http.Request, in *moveAsk) {
	cwd := strings.TrimSpace(in.Cwd)
	if cwd == "" {
		small.WriteJSONErr(w, http.StatusBadRequest, errors.New("say which worktree"))
		return
	}
	if _, err := os.Stat(cwd); err != nil {
		hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "gone": true})
		return
	}
	if ts, err := d.st.List(); err == nil {
		for _, t := range ts {
			if t.Status != store.StatusDone && t.Status != store.StatusDead && samePath(t.Worktree, cwd) {
				small.WriteJSONErr(w, http.StatusConflict, fmt.Errorf("card %s is still in %s", t.ID, cwd))
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if err := d.ap.RemoveMoveWorktree(ctx, cwd, strings.TrimSpace(in.Branch)); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	if row, ok, _ := d.st.CardHomeByPath(filepath.ToSlash(cwd)); ok {
		d.ReclaimHome(nil, row, true)
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true})
}
