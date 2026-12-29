package gitsync

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/atomicfile"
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
	// Lacks is that cherryHeld said no of the tip against At. The key is not `lacks`, which a hub wrote while every
	// branch with a merge commit was a no.
	Lacks bool `json:"cherry_no,omitempty"`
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
	// mergeAskMax is how many tips one merge-tree is asked of. One merge can take over a second on a big store, so
	// one git for every branch of a repository could run past CommandBound and lose all its answers.
	mergeAskMax = 40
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
	if old, ok := c.held[key]; ok && old.At == a.At && old.Held == a.Held && old.Lacks == a.Lacks && old.Day == a.Day {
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
	return atomicfile.Write(path, b, 0o600)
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
	names, err := s.gitc(ctx, dir, []string{"core.quotepath=off"}, gitexec.Diff{Revs: []string{from, to}, NameOnly: true, NoRenames: true})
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
	out, err := s.gitc(ctx, dir, []string{"core.quotepath=off"}, gitexec.Diff{Revs: []string{strings.TrimSpace(base), tip}, NameOnly: true, NoRenames: true})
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

// heldAsk answers holdsAll for every tip of a pass in a few git whatever their number: the answers kept or carried
// over a move first, then for the rest one rev-list, one log of their files and one merge-tree of each mergeAskMax. A
// tip it could not answer is left to holdsAll.
func (s *Store) heldAsk(ctx context.Context, dir string, tips []string, into string) {
	at, err := s.resolveTip(ctx, dir, into)
	if err != nil || at == "" {
		return
	}
	var need []string
	seen := map[string]bool{}
	for _, tip := range tips {
		if seen[tip] || !safeRevArg(tip) {
			continue
		}
		seen[tip] = true
		key := dir + "\x00" + tip
		a, ok := s.heldGet(key)
		if ok && a.At == at {
			continue
		}
		if ok && s.stillLacks(ctx, dir, tip, a, at) {
			a.At = at
			s.heldPut(key, a)
			continue
		}
		need = append(need, tip)
	}
	if len(need) == 0 {
		return
	}
	own, err := s.ownOf(ctx, dir, at, need)
	if err != nil {
		return
	}
	var shas []string
	read := map[string]bool{}
	for _, o := range own {
		for _, c := range o.shas {
			if !read[c] {
				read[c] = true
				shas = append(shas, c)
			}
		}
	}
	facts := map[string]commitFacts{}
	for i := 0; i < len(shas); i += hashBatchSize {
		if readMeta(ctx, s.h.runner(), dir, s.env(), shas[i:min(i+hashBatchSize, len(shas))], facts) != nil {
			return
		}
	}
	tree, err := s.git(ctx, dir, gitexec.RevParseVerify{Rev: at + "^{tree}", Quiet: true})
	if err != nil {
		return
	}
	var merge []string
	for _, tip := range need {
		switch o := own[tip]; {
		case o.inMain:
			s.heldPut(dir+"\x00"+tip, heldAnswer{At: at, Held: true})
		case !o.related:
			s.heldPut(dir+"\x00"+tip, heldAnswer{At: at, Known: true})
		default:
			merge = append(merge, tip)
		}
	}
	for part := range slices.Chunk(merge, mergeAskMax) {
		if ctx.Err() != nil {
			return
		}
		s.askMerges(ctx, dir, at, strings.TrimSpace(tree), part, own, facts)
		// Saved as it goes, so a hub stopped in a long pass does not ask these again.
		s.saveHeld()
	}
}

// askMerges keeps holdsAll's answer of each tip from one merge-tree of them all.
func (s *Store) askMerges(ctx context.Context, dir, at, tree string, merge []string, own map[string]ownCommits,
	facts map[string]commitFacts) {
	var in strings.Builder
	for _, tip := range merge {
		in.WriteString(at + " " + tip + "\n")
	}
	env, done, err := s.scratchEnv(dir)
	if err != nil {
		return
	}
	defer done()
	out, err := s.h.runner().GitCall(ctx, dir, Call{Env: env, Stdin: []byte(in.String())}, gitexec.MergeTreeStdin{})
	if err != nil {
		return
	}
	f := strings.Split(out, "\x00")
	i := 0
	for _, tip := range merge {
		if i+1 >= len(f) {
			return
		}
		merged := f[i+1]
		for i += 2; i < len(f) && f[i] != ""; i++ {
		}
		i++
		var paths []string
		have := map[string]bool{}
		for _, c := range own[tip].shas {
			for _, p := range facts[c].files {
				if !have[p] {
					have[p] = true
					paths = append(paths, p)
				}
			}
		}
		s.heldPut(dir+"\x00"+tip, heldAnswer{At: at, Held: merged == tree, Known: true, Paths: paths})
	}
}

// ownCommits is what a tip has that main does not: its non-merge commits, newest first.
type ownCommits struct {
	shas []string
	// inMain is that main has the tip itself. related is that the tip shares any history with main.
	inMain, related bool
}

// ownOf is ownCommits of every tip, from one rev-list of them all.
func (s *Store) ownOf(ctx context.Context, dir, main string, tips []string) (map[string]ownCommits, error) {
	var in strings.Builder
	for _, t := range tips {
		in.WriteString(t + "\n")
	}
	in.WriteString("^" + main + "\n")
	out, err := s.h.runner().GitCall(ctx, dir, Call{Env: s.env(), Stdin: []byte(in.String())},
		gitexec.RevList{Stdin: true, Parents: true})
	if err != nil {
		return nil, err
	}
	parents := map[string][]string{}
	var order []string
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			parents[f[0]] = f[1:]
			order = append(order, f[0])
		}
	}
	res := make(map[string]ownCommits, len(tips))
	for _, t := range tips {
		if _, done := res[t]; done {
			continue
		}
		if _, ok := parents[t]; !ok {
			res[t] = ownCommits{inMain: true, related: true}
			continue
		}
		var o ownCommits
		reached := map[string]bool{}
		for stack := []string{t}; len(stack) > 0; {
			c := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if reached[c] {
				continue
			}
			reached[c] = true
			for _, p := range parents[c] {
				if _, ok := parents[p]; ok {
					stack = append(stack, p)
				} else {
					o.related = true
				}
			}
		}
		for _, c := range order {
			if reached[c] && len(parents[c]) <= 1 {
				o.shas = append(o.shas, c)
			}
		}
		res[t] = o
	}
	return res, nil
}
