package gitsync

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

// A CLOSE'S STASH GOES AFTER A WHILE. `stash/<card short id>/<branch>` is what a close pushes with the stash answer
// (internal/daemon/closestash.go), and nothing else on the hub removes one. Each pass of the hub's collect timer
// deletes the ones older than the `git.stash_retention_days` setting, 30 by default, 0 for never.
//
// AGE is the time of the stash's push or the commit's committer date, whichever is LATER. A stash of a clean worktree
// is an old commit, and the commit date alone would expire it the moment it landed. A stash the push log has no record
// of is KEPT, never aged by its commit date alone, and a push log that cannot be read expires nothing in that
// repository.
//
// A stash whose work claude/main does not hold is KEPT whatever its age.
//
// Only refs/heads/stash/ is ever looked at. Every expiry is logged and audited with the ref, the card and the sha, so
// the stash can be got back with `git branch <name> <sha>` until git's own gc drops the commit.

// DefaultStashRetentionDays is the retention when the setting was never written.
const DefaultStashRetentionDays = 30

// stashPrefix is where every stash is on the hub.
const stashPrefix = headsPrefix + "stash/"

// StashRetention is the retention in days: StashRetentionDays when set, else the default. 0 is never.
func (h *Hub) StashRetention() int {
	if h.StashRetentionDays == nil {
		return DefaultStashRetentionDays
	}
	if n := h.StashRetentionDays(); n >= 0 {
		return n
	}
	return DefaultStashRetentionDays
}

// ExpiredStash is one stash a pass removed.
type ExpiredStash struct {
	Repo, Ref, Card, SHA string
}

// ExpireStashes is one pass over every repository in the store, answering what it removed.
func (h *Hub) ExpireStashes(ctx context.Context) ([]ExpiredStash, error) {
	days := h.StashRetention()
	if days == 0 {
		return nil, nil
	}
	cut := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	entries, err := h.Store().List()
	if err != nil {
		return nil, err
	}
	defer h.Store().saveHeld()
	var out []ExpiredStash
	var errs []string
	for _, e := range entries {
		got, err := h.expireStashesIn(ctx, e, cut)
		out = append(out, got...)
		if err != nil {
			errs = append(errs, e.Ref.Name()+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return out, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return out, nil
}

func (h *Hub) expireStashesIn(ctx context.Context, e Entry, cut time.Time) ([]ExpiredStash, error) {
	name := e.Ref.Name()
	run := h.runner()
	text, err := run.Git(ctx, e.Dir, gitexec.ForEachRef{Format: "%(refname) %(objectname) %(committerdate:unix)",
		Patterns: []string{stashPrefix}})
	if err != nil {
		return nil, err
	}
	if h.PushLog == nil {
		return nil, nil
	}
	recs, err := h.PushLog.Branches(ctx, name)
	if err != nil {
		return nil, err
	}
	pushed := map[string]time.Time{}
	for _, r := range recs {
		pushed[r.Ref] = r.At
	}
	var out []ExpiredStash
	var old [][2]string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || !strings.HasPrefix(f[0], stashPrefix) {
			continue
		}
		ref, sha := f[0], f[1]
		secs, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			continue
		}
		p, ok := pushed[ref]
		if !ok {
			continue
		}
		at := time.Unix(secs, 0)
		if p.After(at) {
			at = p
		}
		if !at.After(cut) {
			old = append(old, [2]string{ref, sha})
		}
	}
	tips := make([]string, len(old))
	for i, o := range old {
		tips[i] = o[1]
	}
	h.Store().heldAsk(ctx, e.Dir, tips, ClaudeMainRef)
	for _, o := range old {
		ref, sha := o[0], o[1]
		if !h.Store().holdsAll(ctx, e.Dir, sha, ClaudeMainRef) {
			continue
		}
		// The old sha is given, so a stash pushed again between the listing and here is not taken. The lock is held
		// for one stash at a time, never across the pass, so a push waits for one delete at most.
		if err := h.expireOne(ctx, e.Dir, name, ref, sha); err != nil {
			return out, fmt.Errorf("%s: %w", ref, err)
		}
		card, _, _ := strings.Cut(strings.TrimPrefix(ref, stashPrefix), "/")
		msg := fmt.Sprintf("%s %s card=%s sha=%s", name, ref, card, sha)
		log.Printf("[hub] stash expired: %s", msg)
		h.audit("", "git-stash-expired", msg)
		out = append(out, ExpiredStash{Repo: name, Ref: ref, Card: card, SHA: sha})
	}
	return out, nil
}

func (h *Hub) expireOne(ctx context.Context, dir, name, ref, sha string) error {
	l := h.lock("store:" + strings.ToLower(name))
	l.Lock()
	defer h.holding(l, "stash expiry")()
	if err := h.Store().dropRef(ctx, dir, name, ref, sha, ClaudeMainRef); err != nil {
		return err
	}
	if h.PushLog != nil {
		_ = h.PushLog.Release(ctx, name, ref, "stash-expiry")
	}
	return nil
}
