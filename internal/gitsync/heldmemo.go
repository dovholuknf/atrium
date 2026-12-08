package gitsync

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

// A NO OUTLIVES A RESTART AND A MERGE. holdsAll's answer for a tip is kept in `<hub dir>/git-held.json`, so a hub start
// asks git nothing about a branch it already answered. A no against one claude/main is still a no against a later one
// when the move is a fast-forward, the tip holds no commit the move brought, and no file the tip changes since its
// merge base is a file the move changed: every file the merge would change is then as it was. So a merge costs a few
// git for the move, and a merge-tree only for a branch that touches a file the merge did.

type heldAnswer struct {
	At   string `json:"at"`
	Held bool   `json:"held"`
	// Known is that Paths was read: the files tip changes since its merge base with At, none with no merge base.
	Known bool     `json:"known,omitempty"`
	Paths []string `json:"paths,omitempty"`
	// Day is the last day it was asked. A save drops an answer not asked for heldKeepDays.
	Day int64 `json:"day"`
}

type heldMove struct {
	ok    bool
	paths map[string]bool
	// tips are the branch tips holding a commit the move brought.
	tips map[string]bool
}

const (
	heldFile     = "git-held.json"
	heldKeepDays = 7
	// moveMaxCommits and moveMaxRoots bound a move read to carry answers over, past which every answer is asked again.
	moveMaxCommits = 5000
	moveMaxRoots   = 16
	movesMax       = 64
)

func heldDay() int64 { return time.Now().Unix() / 86400 }

func (s *Store) heldGet(key string) (heldAnswer, bool) {
	c := &s.landIdx
	c.heldOnce.Do(s.loadHeld)
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.held[key]
	return a, ok
}

func (s *Store) heldPut(key string, a heldAnswer) {
	c := &s.landIdx
	a.Day = heldDay()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held == nil || len(c.held) > heldMax {
		c.held = map[string]heldAnswer{}
	}
	if old, ok := c.held[key]; ok && old.At == a.At && old.Held == a.Held && old.Day == a.Day {
		return
	}
	c.held[key] = a
	c.heldDirty = true
}

func (s *Store) loadHeld() {
	if s.h.Dir == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(s.h.Dir, heldFile))
	if err != nil {
		return
	}
	var m map[string]heldAnswer
	if json.Unmarshal(b, &m) != nil {
		return
	}
	c := &s.landIdx
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held == nil {
		c.held = map[string]heldAnswer{}
	}
	for k, a := range m {
		if _, ok := c.held[k]; !ok {
			c.held[k] = a
		}
	}
}

// saveHeld writes holdsAll's answers when a pass changed one. A failed write costs only the git a restart then asks.
func (s *Store) saveHeld() {
	c := &s.landIdx
	if s.h.Dir == "" {
		return
	}
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	if !c.heldDirty {
		c.mu.Unlock()
		return
	}
	cut := heldDay() - heldKeepDays
	for k, a := range c.held {
		if a.Day < cut {
			delete(c.held, k)
		}
	}
	b, err := json.Marshal(c.held)
	c.heldDirty = false
	c.mu.Unlock()
	if err == nil {
		err = writeHeld(filepath.Join(s.h.Dir, heldFile), b)
	}
	if err != nil {
		log.Printf("[hub] could not keep the answers of which branches landed: %v", err)
		c.mu.Lock()
		c.heldDirty = true
		c.mu.Unlock()
	}
}

func writeHeld(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), heldFile+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// stillLacks says whether a no answered against a.At is still a no against at, without a merge-tree.
func (s *Store) stillLacks(ctx context.Context, dir, tip string, a heldAnswer, at string) bool {
	if a.Held || !a.Known {
		return false
	}
	m := s.heldMove(ctx, dir, a.At, at)
	if !m.ok || m.tips[tip] {
		return false
	}
	for _, p := range a.Paths {
		if m.paths[p] {
			return false
		}
	}
	return true
}

func (s *Store) heldMove(ctx context.Context, dir, from, to string) heldMove {
	c := &s.landIdx
	key := dir + "\x00" + from + "\x00" + to
	c.mu.Lock()
	m, ok := c.moves[key]
	c.mu.Unlock()
	if ok {
		return m
	}
	m = s.readMove(ctx, dir, from, to)
	if ctx.Err() != nil {
		return m
	}
	c.mu.Lock()
	if c.moves == nil || len(c.moves) > movesMax {
		c.moves = map[string]heldMove{}
	}
	c.moves[key] = m
	c.mu.Unlock()
	return m
}

func (s *Store) readMove(ctx context.Context, dir, from, to string) heldMove {
	if ok, err := s.isAncestor(ctx, dir, from, to); err != nil || !ok {
		return heldMove{}
	}
	out, err := s.git(ctx, dir, gitexec.RevList{Revs: []string{from + ".." + to}, Parents: true})
	if err != nil {
		return heldMove{}
	}
	var commits [][]string
	in := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			commits = append(commits, f)
			in[f[0]] = true
		}
	}
	if len(commits) > moveMaxCommits {
		return heldMove{}
	}
	m := heldMove{tips: map[string]bool{}, paths: map[string]bool{}}
	roots := 0
	for _, f := range commits {
		root := true
		for _, p := range f[1:] {
			root = root && !in[p]
		}
		if !root {
			continue
		}
		if roots++; roots > moveMaxRoots {
			return heldMove{}
		}
		refs, err := s.git(ctx, dir, gitexec.ForEachRef{Format: "%(objectname)", Contains: f[0], Patterns: []string{headsPrefix}})
		if err != nil {
			return heldMove{}
		}
		for _, t := range strings.Fields(refs) {
			m.tips[t] = true
		}
	}
	names, err := s.git(ctx, dir, gitexec.Diff{Revs: []string{from, to}, NameOnly: true, NoRenames: true})
	if err != nil {
		return heldMove{}
	}
	for _, p := range strings.Split(names, "\n") {
		if p != "" {
			m.paths[p] = true
		}
	}
	m.ok = true
	return m
}

// tipPaths are the files tip changes since its merge base with at, none when they share no history. known is false
// when git could not say.
func (s *Store) tipPaths(ctx context.Context, dir, tip, at string) (known bool, paths []string) {
	base, err := s.git(ctx, dir, gitexec.MergeBase{A: at, B: tip})
	if err != nil {
		return exitCode(err) == 1, nil
	}
	out, err := s.git(ctx, dir, gitexec.Diff{Revs: []string{strings.TrimSpace(base), tip}, NameOnly: true, NoRenames: true})
	if err != nil {
		return false, nil
	}
	for _, p := range strings.Split(out, "\n") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return true, paths
}
