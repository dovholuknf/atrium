package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/store"
)

// The hub branches a card pushed are deleted on the hub when it closes. A failed delete is reported and never stops the
// close.

// freeHubBranches deletes each live hub-branch row of the card on the hub. dir is where the push runs from, so it is
// called before the card's worktrees are removed.
func (s *Server) freeHubBranches(t *store.Task, rows []*store.CardResource, asked map[int]closeAsk,
	answers map[string]string, steps *closeSteps, failed func(*store.CardResource, error),
	freed func(*store.CardResource), warn func(string, ...any)) {
	var mine []*store.CardResource
	for _, r := range rows {
		if !r.Live() || r.Kind != store.ResHubBranch {
			continue
		}
		// A branch that is not merged was asked about, and keep leaves it on the hub and the card.
		if _, isAsked := asked[r.Seq]; isAsked && answers[strconv.Itoa(r.Seq)] == CloseKeep {
			continue
		}
		mine = append(mine, r)
	}
	if len(mine) == 0 {
		return
	}
	steps.begin("hubbranches", fmt.Sprintf("deleting %d %s on the hub", len(mine), plural(len(mine), "branch", "branches")))
	dir := hubPushDir(context.Background(), t, rows)
	for _, r := range mine {
		if s.HubDelete == nil {
			err := errors.New("this room has no hub remote to delete from")
			failed(r, err)
			warn("the hub branch %s was not deleted: %v", r.Ref, err)
			steps.problem("%v", err)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*closeGitWait)
		err := s.HubDelete(ctx, t.ID, dir, r.Detail, r.Ref)
		cancel()
		if err != nil {
			failed(r, err)
			warn("the hub branch %s was not deleted: %v", r.Ref, err)
			steps.problem("hub branch %s: %v", r.Ref, err)
			continue
		}
		freed(r)
	}
}

// hubBranchMerged says whether a branch is in the integration branch or the forge's main, by ancestry or an equivalent
// patch. One that cannot be read is not merged, so the close asks.
func hubBranchMerged(ctx context.Context, dir, branch string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, closeGitWait)
	defer cancel()
	tips := []string{"refs/heads/" + branch, "refs/remotes/hub/" + branch, "refs/remotes/atrium-hub/" + branch}
	bases := []string{"refs/heads/claude/main", "refs/remotes/hub/claude/main", "refs/remotes/atrium-hub/claude/main",
		"refs/heads/hub-main", "refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master"}
	have := commitRefs(ctx, dir, append(slices.Clone(tips), bases...))
	tip := ""
	for _, ref := range tips {
		if have[ref] {
			tip = ref
			break
		}
	}
	if tip == "" {
		return false
	}
	for _, base := range bases {
		if !have[base] {
			continue
		}
		if _, err := gitIn(ctx, dir, gitexec.IsAncestor{Commit: tip, Of: base}); err == nil {
			return true
		}
		if out, err := gitIn(ctx, dir, gitexec.Cherry{Upstream: base, Head: tip}); err == nil && !strings.Contains("\n"+out, "\n+") {
			return true
		}
	}
	return false
}

// hubPushDir is where a hub branch's delete is pushed from: a directory that is a repository, since the card's own
// folder can be an emptied worktree.
func hubPushDir(ctx context.Context, t *store.Task, rows []*store.CardResource) string {
	var tries []string
	for _, r := range rows {
		if r.Live() && r.Kind == store.ResWorktree {
			tries = append(tries, r.Ref, r.Detail)
		}
	}
	for _, d := range append(tries, t.Worktree) {
		if strings.TrimSpace(d) == "" {
			continue
		}
		if _, err := gitIn(ctx, d, gitexec.RevParseGitDirs{GitDir: true}); err == nil {
			return d
		}
	}
	return t.Worktree
}

// commitRefs says which of the named refs exist and are commits, in one git call. A clone that cannot be read has none.
func commitRefs(ctx context.Context, dir string, names []string) map[string]bool {
	out, err := gitIn(ctx, dir, gitexec.ForEachRef{Format: "%(refname) %(objecttype)", Patterns: names})
	have := map[string]bool{}
	if err != nil {
		return have
	}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == "commit" && slices.Contains(names, f[0]) {
			have[f[0]] = true
		}
	}
	return have
}

// hubBranchNote is what a preview says of a hub-branch row.
func hubBranchNote(r *store.CardResource) string {
	return "deleted on the hub " + strconv.Quote(r.Detail) + ", which takes it only if this card pushed it"
}
