package gitsync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

// A LANDED BRANCH GOES, AND A BUNDLE OF IT STAYS. Once claude/main, or main in a repository with no claude/main,
// holds every change of a claude/* branch (an ancestor, or a squash or a cherry-pick that merging changes no file
// of, or a branch `git cherry` finds no `+` in whose merge commits are all clean) and its card is closed, the hub
// deletes it. Before each delete it writes a bundle of what the base does not have to
// `<hub dir>/git-bundles/<host>/<owner>/<repo>/`, kept `git.bundle_retention_days` (30 by default, 0 for never), so
// `git fetch <bundle> <ref>` gets it back. A branch whose tip is already under claude/main needs no bundle, since
// claude/main keeps every commit.
//
// A merge deletes its own branch and the stash copies of it through DeleteLanded. SweepLanded is the same by content
// for every other branch, once a day, and skips a branch pushed within sweepGrace, so a card that has only just cut
// one is not robbed. It has its own goroutine, since the first one on a big store takes many minutes. The sweep looks
// only at refs/heads/claude/, and never at claude/main. A card whose room cannot be asked keeps its branch.

// DefaultBundleRetentionDays is the retention when the setting was never written.
const DefaultBundleRetentionDays = 30

const (
	sweepGrace = 2 * 24 * time.Hour
	// SweepEvery is how often Start runs SweepAll.
	SweepEvery = 24 * time.Hour
)

// BundleRetention is the retention in days: BundleRetentionDays when set, else the default. 0 is never.
func (h *Hub) BundleRetention() int {
	if h.BundleRetentionDays == nil {
		return DefaultBundleRetentionDays
	}
	if n := h.BundleRetentionDays(); n >= 0 {
		return n
	}
	return DefaultBundleRetentionDays
}

// Unlanded is how many branches the last sweep found with work claude/main does not have.
func (h *Hub) Unlanded() int { return int(h.unlanded.Load()) }

// BundleDir is where the bundles of a repository's deleted branches are.
func (h *Hub) BundleDir(name string) string {
	ref, err := ParseName(name)
	if err != nil {
		return filepath.Join(h.Dir, "git-bundles", "refused")
	}
	return filepath.Join(h.Dir, "git-bundles", ref.Host, ref.Owner, ref.Repo)
}

// dropRef bundles ref at tip, then deletes it only if it is still at tip. The caller holds the repository's lock.
func (s *Store) dropRef(ctx context.Context, dir, name, ref, tip, base string) error {
	if under, err := s.isAncestor(ctx, dir, tip, base); err != nil {
		return err
	} else if !under {
		bd := s.h.BundleDir(name)
		if err := os.MkdirAll(bd, 0o755); err != nil {
			return err
		}
		file := fmt.Sprintf("%d-%s-%s.bundle", time.Now().Unix(), strings.ReplaceAll(strings.TrimPrefix(ref, headsPrefix), "/", "_"), tip[:8])
		if _, err := s.git(ctx, dir, gitexec.BundleCreate{File: filepath.Join(bd, file), Ref: ref, Exclude: base}); err != nil {
			return err
		}
	}
	_, err := s.git(ctx, dir, gitexec.DeleteRef{Ref: ref, Old: tip})
	return err
}

// dropStashCopies drops every stash/<card>/<branch> whose work claude/main holds, and answers the refs it dropped.
func (s *Store) dropStashCopies(ctx context.Context, dir, name, branch string) []string {
	text, err := s.git(ctx, dir, gitexec.ForEachRef{Format: "%(refname) %(objectname)", Patterns: []string{stashPrefix}})
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		if _, rest, _ := strings.Cut(strings.TrimPrefix(f[0], stashPrefix), "/"); rest != branch {
			continue
		}
		if !s.holdsAll(ctx, dir, f[1], ClaudeMainRef) || s.dropRef(ctx, dir, name, f[0], f[1], ClaudeMainRef) != nil {
			continue
		}
		out = append(out, f[0])
	}
	return out
}

// SweepResult is what one sweep of a repository did.
type SweepResult struct {
	Deleted []string
	// Unlanded are the branches whose work the base does not have, for the human to read.
	Unlanded []string
	// Recent, Open, Silent and Failed count the branches it left for another reason: pushed within sweepGrace, of a
	// card that is not closed, of a room that did not answer, and a delete that failed.
	Recent, Open, Silent, Failed int
}

// sweepBase is what a repository's branches land in: claude/main, or main when it has none.
func (s *Store) sweepBase(ctx context.Context, dir string) (string, error) {
	at, err := s.resolveTip(ctx, dir, ClaudeMainRef)
	if err != nil || at != "" {
		return ClaudeMainRef, err
	}
	return MainRef, nil
}

// cherryHeld says whether `git cherry` finds no commit of tip that base has no patch of. holdsAll says no to such a
// branch once the base has changed the same lines again. `git cherry` skips merge commits, and one can hold a
// conflict's fix, so each merge the base lacks must be one git makes again by itself.
func (s *Store) cherryHeld(ctx context.Context, dir, tip, base string) bool {
	at, err := s.resolveTip(ctx, dir, base)
	if err != nil || at == "" {
		return false
	}
	key := dir + "\x00" + tip
	a, ok := s.heldGet(key)
	if ok = ok && a.At == at; ok && a.Lacks {
		return false
	}
	out, err := s.git(ctx, dir, gitexec.Cherry{Upstream: at, Head: tip})
	if err != nil {
		return false
	}
	held := !strings.Contains("\n"+out, "\n+")
	if held {
		var sure bool
		if held, sure = s.cleanMerges(ctx, dir, at, tip); !sure {
			return false
		}
	}
	if !held && ok {
		a.Lacks = true
		s.heldPut(key, a)
	}
	return held
}

// cleanMerges says whether every merge commit of tip that base lacks is clean. sure is false when git could not say.
func (s *Store) cleanMerges(ctx context.Context, dir, base, tip string) (clean, sure bool) {
	revs, err := s.git(ctx, dir, gitexec.RevList{Revs: []string{base + ".." + tip}, Parents: true})
	if err != nil {
		return false, false
	}
	for _, l := range strings.Split(revs, "\n") {
		if f := strings.Fields(l); len(f) > 2 {
			if clean, sure := s.cleanMerge(ctx, dir, f[0], f[1:]); !clean || !sure {
				return false, sure
			}
		}
	}
	return true, true
}

// cleanMerge says whether a merge commit is exactly what git makes of its parents, so no hand wrote any of it. sure is
// false for a kill or a timeout. An answer is kept, since many branches share the merges they were cut from.
func (s *Store) cleanMerge(ctx context.Context, dir, sha string, parents []string) (clean, sure bool) {
	if len(parents) != 2 {
		return false, true
	}
	c := &s.landIdx
	key := dir + "\x00" + sha
	c.mu.Lock()
	clean, ok := c.clean[key]
	c.mu.Unlock()
	if ok {
		return clean, true
	}
	env, done, err := s.scratchEnv(dir)
	if err != nil {
		return false, false
	}
	defer done()
	have, err := s.git(ctx, dir, gitexec.RevParseVerify{Rev: sha + "^{tree}", Quiet: true})
	if err != nil {
		return false, false
	}
	made, err := s.h.runner().GitEnv(ctx, dir, env, gitexec.MergeTree{Branch1: parents[0], Branch2: parents[1]})
	if err != nil && exitCode(err) <= 0 {
		return false, false
	}
	clean = err == nil && strings.TrimSpace(made) == strings.TrimSpace(have)
	c.mu.Lock()
	if c.clean == nil || len(c.clean) > heldMax {
		c.clean = map[string]bool{}
	}
	c.clean[key] = clean
	c.mu.Unlock()
	return clean, true
}

// closedCards answers whether a card is closed, asking about each card once and never again of a room that failed.
// answered is false when the room could not say.
func (h *Hub) closedCards(ctx context.Context) func(room, card string) (closed, answered bool) {
	known, quiet := map[string]bool{}, map[string]bool{}
	return func(room, card string) (closed, answered bool) {
		key := ownerKey(room, card)
		if closed, ok := known[key]; ok {
			return closed, true
		}
		if h.Cards == nil || quiet[room] {
			return false, false
		}
		ctx, cancel := context.WithTimeout(ctx, cardAsk)
		defer cancel()
		st, err := h.Cards(ctx, room, card)
		gone := errors.Is(err, ErrCardGone)
		if err != nil && !gone {
			quiet[room] = true
			return false, false
		}
		known[key] = gone || st.Closed
		return known[key], true
	}
}

// SweepLanded deletes every claude/* branch of the repository whose work the base holds and whose card is closed, with
// a bundle of each, and lists those whose work it does not hold.
func (s *Store) SweepLanded(ctx context.Context, name string) (SweepResult, error) {
	var res SweepResult
	dir, err := s.bareFor(name)
	if err != nil || dir == "" {
		return res, err
	}
	defer s.saveHeld()
	text, err := s.git(ctx, dir, gitexec.ForEachRef{Format: "%(refname) %(objectname) %(committerdate:unix)",
		Patterns: []string{headsPrefix + "claude/"}})
	if err != nil {
		return res, err
	}
	cut := time.Now().Add(-sweepGrace)
	base, err := s.sweepBase(ctx, dir)
	if err != nil {
		return res, err
	}
	pushed := map[string]BranchRecord{}
	if s.h.PushLog != nil {
		recs, err := s.h.PushLog.Branches(ctx, name)
		if err != nil {
			return res, err
		}
		for _, r := range recs {
			pushed[r.Ref] = r
		}
	}
	var old [][2]string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[0] == ClaudeMainRef || !ValidSHA(f[1]) {
			continue
		}
		secs, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			continue
		}
		at := time.Unix(secs, 0)
		if p := pushed[f[0]].At; p.After(at) {
			at = p
		}
		if at.After(cut) {
			res.Recent++
			continue
		}
		old = append(old, [2]string{f[0], f[1]})
	}
	tips := make([]string, len(old))
	for i, o := range old {
		tips[i] = o[1]
	}
	s.heldAsk(ctx, dir, tips, base)
	closed := s.h.closedCards(ctx)
	for _, o := range old {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		ref, tip := o[0], o[1]
		by := pushed[ref]
		owned := by.Room != ""
		held := s.holdsAll(ctx, dir, tip, base)
		if owned {
			switch done, answered := closed(by.Room, by.Card); {
			case !answered:
				res.Silent++
				continue
			case !done:
				res.Open++
				continue
			}
		}
		if !held && !(owned && s.cherryHeld(ctx, dir, tip, base)) {
			res.Unlanded = append(res.Unlanded, strings.TrimPrefix(ref, headsPrefix))
			continue
		}
		if err := s.sweepDrop(ctx, dir, name, ref, tip, base); err != nil {
			log.Printf("[hub] sweep: could not delete %s %s: %v", name, ref, err)
			res.Failed++
			continue
		}
		log.Printf("[hub] sweep: deleted %s %s was %s room=%s card=%s", name, ref, tip, by.Room, by.Card)
		res.Deleted = append(res.Deleted, ref)
	}
	return res, ctx.Err()
}

func (s *Store) sweepDrop(ctx context.Context, dir, name, ref, tip, base string) error {
	unlock, err := s.lockMerge(name, dir)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.dropRef(ctx, dir, name, ref, tip, base); err != nil {
		return err
	}
	if s.h.PushLog != nil {
		_ = s.h.PushLog.Release(ctx, name, ref, "landed sweep")
	}
	return nil
}

// SweepAll is SweepLanded over every repository of the store, then the removal of bundles past their retention.
func (h *Hub) SweepAll(ctx context.Context) error {
	entries, err := h.Store().List()
	if err != nil {
		return err
	}
	if h.hk.inSweep != nil {
		h.hk.inSweep()
	}
	log.Printf("[hub] sweep: started over %d repositories", len(entries))
	start, total, deleted := time.Now(), 0, 0
	var errs []error
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := e.Ref.Name()
		// A pull request lands on the forge, and main here is behind it until something fetches.
		if base, err := h.Store().sweepBase(ctx, e.Dir); err == nil && base == MainRef {
			h.Store().refreshForge(ctx, e.Ref, e.Dir)
		}
		res, err := h.Store().SweepLanded(ctx, name)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
		total += len(res.Unlanded)
		for _, ref := range res.Deleted {
			h.audit("", "git-branch-swept", name+" "+ref)
		}
		deleted += len(res.Deleted)
		if n := len(res.Deleted) + len(res.Unlanded) + res.Recent + res.Open + res.Silent + res.Failed; n > 0 {
			log.Printf("[hub] sweep: %s deleted %d of %d branches. kept %d unlanded, %d of an open card, %d of a room that "+
				"did not answer, %d recent, %d whose delete failed", name, len(res.Deleted), n, len(res.Unlanded), res.Open,
				res.Silent, res.Recent, res.Failed)
		}
	}
	log.Printf("[hub] sweep: ended in %s, deleted %d branches, %d repositories failed",
		time.Since(start).Round(time.Second), deleted, len(errs))
	h.unlanded.Store(int64(total))
	return errors.Join(append(errs, h.ExpireBundles())...)
}

// ExpireBundles removes the bundles older than the retention. 0 keeps them all.
func (h *Hub) ExpireBundles() error {
	days := h.BundleRetention()
	if days == 0 {
		return nil
	}
	cut := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	return filepath.WalkDir(filepath.Join(h.Dir, "git-bundles"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".bundle") {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(cut) {
			if os.Remove(p) == nil {
				h.audit("", "git-bundle-expired", filepath.ToSlash(p))
			}
		}
		return nil
	})
}
