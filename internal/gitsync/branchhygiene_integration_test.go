//go:build integration && git

package gitsync

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hygieneRepo is stashRepo with claude/main holding a file, a branch with the same change as a squash (a different
// commit), a branch with a change main lacks, and a stash copy of each.
func hygieneRepo(t *testing.T) (*Hub, string) {
	t.Helper()
	h, dir := stashRepo(t, nil)
	git := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2020-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(parent, file, text string) string {
		tmp := filepath.Join(t.TempDir(), "f")
		if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		b := git("hash-object", "-w", tmp)
		c := exec.Command("git", "mktree")
		c.Dir = dir
		c.Stdin = strings.NewReader("100644 blob " + b + "\t" + file + "\n")
		out, err := c.Output()
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"commit-tree", "-m", file, strings.TrimSpace(string(out))}
		if parent != "" {
			args = append(args, "-p", parent)
		}
		return git(args...)
	}
	base := commit("", "a", "base\n")
	landed := commit(base, "b", "landed\n")
	git("update-ref", "refs/heads/claude/main", landed)
	squash := commit(base, "b", "landed\n")
	squash = git("commit-tree", "-m", "squashed", squash+"^{tree}", "-p", base)
	unique := commit(landed, "c", "only here\n")
	git("update-ref", "refs/heads/claude/sq", squash)
	git("update-ref", "refs/heads/claude/uniq", unique)
	git("update-ref", "refs/heads/stash/abc12345/claude/sq", squash)
	git("update-ref", "refs/heads/stash/abc12345/claude/uniq", unique)
	return h, dir
}

func TestDeleteLandedBundlesTheBranchAndDropsItsStashCopy(t *testing.T) {
	h, dir := hygieneRepo(t)
	st := h.Store()
	sq := strings.TrimSpace(gitOut(t, dir, "rev-parse", "refs/heads/claude/sq"))
	if ok, err := st.DeleteLanded(context.Background(), "github/o/r", "claude/sq", sq); err != nil || !ok {
		t.Fatalf("deleted = %v, %v", ok, err)
	}
	left := strings.Join(refsOf(t, dir), " ")
	if strings.Contains(left, "claude/sq") {
		t.Errorf("the branch or its stash copy is still there: %s", left)
	}
	if !strings.Contains(left, "claude/uniq") || !strings.Contains(left, "stash/abc12345/claude/uniq") {
		t.Errorf("an unlanded branch was touched: %s", left)
	}
	files, _ := filepath.Glob(filepath.Join(h.BundleDir("github/o/r"), "*.bundle"))
	if len(files) < 1 {
		t.Fatalf("no bundle in %s", h.BundleDir("github/o/r"))
	}
	if out := gitOut(t, dir, "bundle", "verify", files[0]); !strings.Contains(out, "okay") {
		t.Errorf("bundle verify: %s", out)
	}
}

func TestSweepLandedDeletesByContentAndListsTheRest(t *testing.T) {
	h, dir := hygieneRepo(t)
	res, err := h.Store().SweepLanded(context.Background(), "github/o/r")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 || len(res.Unlanded) != 1 {
		t.Fatalf("result = %+v", res)
	}
	left := strings.Join(refsOf(t, dir), " ")
	for _, want := range []string{"refs/heads/claude/main", "claude/uniq", "stash/abc12345/claude/sq", "stash/abc12345/claude/uniq"} {
		if !strings.Contains(left, want) {
			t.Errorf("%s was deleted: %s", want, left)
		}
	}
	if strings.Contains(left, "refs/heads/claude/sq") {
		t.Errorf("a landed branch is still there: %s", left)
	}
}

// AN UNLANDED BRANCH IS NOT ASKED AGAIN UNTIL IT OR CLAUDE/MAIN MOVES. Every hub start swept a store of 767 old
// branches with three git each, a merge-tree a second, for twenty minutes.
func TestSweepAsksGitOncePerBranchUntilClaudeMainMoves(t *testing.T) {
	h, dir := hygieneRepo(t)
	st := h.Store()
	run := h.runner()
	sweep := func() int64 {
		before := run.Spawned.Load()
		res, err := st.SweepLanded(context.Background(), "github/o/r")
		if err != nil || len(res.Unlanded) != 1 {
			t.Fatalf("result = %+v, %v", res, err)
		}
		return run.Spawned.Load() - before
	}
	sweep()
	sweep()
	if n := sweep(); n != 1 {
		t.Fatalf("a sweep with no ref moved ran %d git commands, want the one listing", n)
	}
	c := exec.Command("git", "update-ref", "refs/heads/claude/main", "refs/heads/claude/uniq")
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	res, err := st.SweepLanded(context.Background(), "github/o/r")
	if err != nil || len(res.Deleted) != 1 {
		t.Fatalf("claude/main moved and the sweep did not ask again: %+v, %v", res, err)
	}
}

// A HUB START AND A MERGE OF OTHER FILES ASK NO GIT PER OLD BRANCH. Each start swept 767 branches cold, and each
// merge emptied the answers kept per claude/main sha.
func TestSweepKeepsItsAnswersThroughARestartAndAMergeOfOtherFiles(t *testing.T) {
	h, dir := hygieneRepo(t)
	if _, err := h.Store().SweepLanded(context.Background(), "github/o/r"); err != nil {
		t.Fatal(err)
	}
	h2 := &Hub{Dir: h.Dir, StoreRoot: h.StoreRoot, Runner: NewRunner()}
	sweep := func() int64 {
		before := h2.runner().Spawned.Load()
		res, err := h2.Store().SweepLanded(context.Background(), "github/o/r")
		if err != nil || len(res.Unlanded) != 1 {
			t.Fatalf("result = %+v, %v", res, err)
		}
		return h2.runner().Spawned.Load() - before
	}
	if n := sweep(); n != 2 {
		t.Fatalf("a restarted hub's sweep ran %d git commands, want the listing and claude/main's sha", n)
	}
	main := strings.TrimSpace(gitOut(t, dir, "rev-parse", "refs/heads/claude/main"))
	tmp := filepath.Join(t.TempDir(), "d")
	if err := os.WriteFile(tmp, []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blob := strings.TrimSpace(gitOut(t, dir, "hash-object", "-w", tmp))
	c := exec.Command("git", "mktree")
	c.Dir = dir
	c.Stdin = strings.NewReader(gitOut(t, dir, "ls-tree", main) + "100644 blob " + blob + "\td\n")
	tree, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	c = exec.Command("git", "commit-tree", "-m", "d", "-p", main, strings.TrimSpace(string(tree)))
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	moved, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "update-ref", "refs/heads/claude/main", strings.TrimSpace(string(moved)))
	if n := sweep(); n > 6 {
		t.Fatalf("a merge of a file no branch touches cost %d git commands, want the move read once", n)
	}
	if n := sweep(); n != 1 {
		t.Fatalf("a sweep with no ref moved ran %d git commands, want the one listing", n)
	}
}

// A CLAUDE/MAIN MOVE THAT TOUCHES EVERY BRANCH'S FILES ASKS A HANDFUL OF GIT, NOT SOME PER BRANCH. On a store of 767
// old branches each move re-asked most of them, a merge-tree, a merge-base and a diff each.
func TestSweepAsksAFewGitForAnyNumberOfBranches(t *testing.T) {
	h, dir := hygieneRepo(t)
	main := strings.TrimSpace(gitOut(t, dir, "rev-parse", "refs/heads/claude/main"))
	var fi strings.Builder
	for i := 0; i < 60; i++ {
		body := fmt.Sprintf("branch %d\n", i)
		fmt.Fprintf(&fi, "commit refs/heads/claude/many%d\ncommitter t <t@t> 1577836800 +0000\ndata 1\nm\nfrom %s\n"+
			"M 100644 inline b\ndata %d\n%s\n", i, main, len(body), body)
	}
	fmt.Fprintf(&fi, "commit refs/heads/claude/same\ncommitter t <t@t> 1577836800 +0000\ndata 1\nm\nfrom %s\n"+
		"M 100644 inline b\ndata 6\nmoved\n\n", main)
	c := exec.Command("git", "fast-import", "--quiet")
	c.Dir, c.Stdin = dir, strings.NewReader(fi.String())
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	st := h.Store()
	sweep := func() (int64, SweepResult) {
		before := h.runner().Spawned.Load()
		res, err := st.SweepLanded(context.Background(), "github/o/r")
		if err != nil {
			t.Fatal(err)
		}
		return h.runner().Spawned.Load() - before, res
	}
	if n, res := sweep(); n > 12 || len(res.Unlanded) != 62 {
		t.Fatalf("a cold sweep of 63 branches, one of them landed, ran %d git commands, want a handful: %+v", n, res)
	}
	c = exec.Command("git", "fast-import", "--quiet", "--force")
	c.Dir = dir
	c.Stdin = strings.NewReader(fmt.Sprintf("commit refs/heads/claude/main\ncommitter t <t@t> 1577836800 +0000\ndata 1\nm\n"+
		"from %s\nM 100644 inline b\ndata 6\nmoved\n\n", main))
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	n, res := sweep()
	if n > 14 {
		t.Fatalf("a claude/main move over 62 branches ran %d git commands, want a handful", n)
	}
	if strings.Join(res.Deleted, " ") != "refs/heads/claude/same" || len(res.Unlanded) != 61 {
		t.Fatalf("after the move: %+v", res)
	}
}

func TestSweepSkipsABranchPushedJustNow(t *testing.T) {
	h, dir := hygieneRepo(t)
	h.PushLog = seedPushes(t, map[string]time.Duration{"refs/heads/claude/sq": time.Hour})
	h.Cards = cardSays(CardState{}, ErrCardGone)
	res, err := h.Store().SweepLanded(context.Background(), "github/o/r")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(refsOf(t, dir), " "), "refs/heads/claude/sq") || len(res.Deleted) != 0 {
		t.Errorf("result = %+v, refs = %v", res, refsOf(t, dir))
	}
}

func cardSays(st CardState, err error) CardLookup {
	return func(context.Context, string, string) (CardState, error) { return st, err }
}

func TestSweepDeletesALandedBranchOnlyOnceItsCardIsClosed(t *testing.T) {
	for _, c := range []struct {
		name string
		st   CardState
		err  error
		gone bool
	}{
		{"running", CardState{Status: "running"}, nil, false},
		{"done and not closed", CardState{Status: "done", IdleSeconds: 90 * 86400}, nil, false},
		{"room away", CardState{}, ErrRoomUnreachable, false},
		{"closed", CardState{Status: "done", Closed: true}, nil, true},
		{"gone", CardState{}, ErrCardGone, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, dir := hygieneRepo(t)
			h.PushLog = seedPushes(t, map[string]time.Duration{"refs/heads/claude/sq": 5 * day, "refs/heads/claude/uniq": 5 * day})
			h.Cards = cardSays(c.st, c.err)
			if _, err := h.Store().SweepLanded(context.Background(), "github/o/r"); err != nil {
				t.Fatal(err)
			}
			left := strings.Join(refsOf(t, dir), " ")
			if strings.Contains(left, "refs/heads/claude/sq") == c.gone {
				t.Errorf("deleted should be %v: %s", c.gone, left)
			}
			if !strings.Contains(left, "refs/heads/claude/uniq") {
				t.Errorf("an unlanded branch was deleted: %s", left)
			}
		})
	}
}

func TestSweepMeasuresAgainstMainWhereThereIsNoClaudeMain(t *testing.T) {
	h, dir := hygieneRepo(t)
	gitOut(t, dir, "update-ref", "refs/heads/main", "refs/heads/claude/main")
	gitOut(t, dir, "update-ref", "-d", "refs/heads/claude/main")
	res, err := h.Store().SweepLanded(context.Background(), "github/o/r")
	if err != nil || strings.Join(res.Deleted, " ") != "refs/heads/claude/sq" || len(res.Unlanded) != 1 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if files, _ := filepath.Glob(filepath.Join(h.BundleDir("github/o/r"), "*.bundle")); len(files) != 1 {
		t.Errorf("bundles = %v", files)
	}
	if !strings.Contains(strings.Join(refsOf(t, dir), " "), "refs/heads/main") {
		t.Error("main was deleted")
	}
}

// The base changed the landed lines again, so a merge conflicts and only the patch ids say the branch landed.
func TestSweepDeletesACherryPickedBranchTheBaseHasSinceChanged(t *testing.T) {
	h, dir := hygieneRepo(t)
	c := exec.Command("git", "fast-import", "--quiet", "--force")
	c.Dir = dir
	c.Stdin = strings.NewReader("commit refs/heads/claude/main\ncommitter t <t@t> 1577836800 +0000\ndata 1\nm\n" +
		"from refs/heads/claude/main^0\nM 100644 inline b\ndata 8\nchanged\n\n")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	h.PushLog = seedPushes(t, map[string]time.Duration{"refs/heads/claude/sq": 5 * day, "refs/heads/claude/uniq": 5 * day})
	sweep := func() SweepResult {
		res, err := h.Store().SweepLanded(context.Background(), "github/o/r")
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	h.Cards = cardSays(CardState{Status: "running"}, nil)
	if res := sweep(); len(res.Deleted) != 0 {
		t.Fatalf("an open card's branch was deleted: %+v", res)
	}
	h.Cards = cardSays(CardState{Closed: true}, nil)
	if res := sweep(); strings.Join(res.Deleted, " ") != "refs/heads/claude/sq" || strings.Join(res.Unlanded, " ") != "claude/uniq" {
		t.Fatalf("result = %+v", res)
	}
	before := h.runner().Spawned.Load()
	sweep()
	if n := h.runner().Spawned.Load() - before; n != 1 {
		t.Errorf("a sweep with no ref moved ran %d git commands, want the one listing", n)
	}
}

// `git cherry` lists no merge commit, so a conflict's fix made in one is work it cannot see. A merge git makes again by
// itself holds none.
func TestSweepJudgesABranchWithAMergeByWhetherGitMakesTheMergeAgain(t *testing.T) {
	for _, c := range []struct{ name, edit, want string }{
		{"a fix in the merge", "M 100644 inline b\ndata 6\nfixed\n\n", ""},
		{"a clean merge", "\n", "refs/heads/claude/sq"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, dir := hygieneRepo(t)
			// Merging the parent of the landed commit, not the commit, leaves `git cherry` its match.
			old := strings.TrimSpace(gitOut(t, dir, "rev-parse", "claude/main~1"))
			cmd := exec.Command("git", "fast-import", "--quiet", "--force")
			cmd.Dir = dir
			cmd.Stdin = strings.NewReader("commit refs/heads/claude/main\ncommitter t <t@t> 1577836800 +0000\ndata 1\nm\n" +
				"from refs/heads/claude/main^0\nM 100644 inline b\ndata 8\nchanged\n\n" +
				"commit refs/heads/claude/sq\ncommitter t <t@t> 1577836800 +0000\ndata 1\nm\n" +
				"from refs/heads/claude/sq^0\nmerge " + old + "\n" + c.edit)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			if out := gitOut(t, dir, "cherry", "claude/main", "claude/sq"); strings.Contains(out, "+") {
				t.Fatalf("git cherry sees the merge: %s", out)
			}
			h.PushLog = seedPushes(t, map[string]time.Duration{"refs/heads/claude/sq": 5 * day, "refs/heads/claude/uniq": 5 * day})
			h.Cards = cardSays(CardState{Closed: true}, nil)
			res, err := h.Store().SweepLanded(context.Background(), "github/o/r")
			if err != nil || strings.Join(res.Deleted, " ") != c.want || len(res.Deleted)+len(res.Unlanded) != 2 {
				t.Fatalf("result = %+v, %v", res, err)
			}
		})
	}
}

func TestSweepCountsWhyItKeptABranch(t *testing.T) {
	for _, c := range []struct {
		name  string
		age   time.Duration
		cards CardLookup
		want  SweepResult
	}{
		{"open", 5 * day, cardSays(CardState{Status: "running"}, nil), SweepResult{Open: 2}},
		{"silent", 5 * day, cardSays(CardState{}, ErrRoomUnreachable), SweepResult{Silent: 2}},
		{"recent", time.Hour, cardSays(CardState{Closed: true}, nil), SweepResult{Recent: 2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _ := hygieneRepo(t)
			h.PushLog = seedPushes(t, map[string]time.Duration{"refs/heads/claude/sq": c.age, "refs/heads/claude/uniq": c.age})
			h.Cards = c.cards
			res, err := h.Store().SweepLanded(context.Background(), "github/o/r")
			if err != nil || fmt.Sprintf("%+v", res) != fmt.Sprintf("%+v", c.want) {
				t.Fatalf("result = %+v, %v, want %+v", res, err, c.want)
			}
		})
	}
}

func TestHeldAskAnswersMoreTipsThanOneMergeTreeTakes(t *testing.T) {
	h, dir := hygieneRepo(t)
	base := strings.TrimSpace(gitOut(t, dir, "rev-parse", "claude/main~1"))
	var in strings.Builder
	for i := range mergeAskMax + 1 {
		fmt.Fprintf(&in, "commit refs/heads/claude/n%d\ncommitter t <t@t> 1577836800 +0000\ndata 1\nm\nfrom %s\n"+
			"M 100644 inline n%d\ndata 1\nn\n\n", i, base, i)
	}
	cmd := exec.Command("git", "fast-import", "--quiet", "--force")
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(in.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	tips := strings.Fields(gitOut(t, dir, "for-each-ref", "--format=%(objectname)", "refs/heads/claude/n*",
		"refs/heads/claude/sq"))
	h.Store().heldAsk(context.Background(), dir, tips, ClaudeMainRef)
	held := 0
	for _, tip := range tips {
		a, ok := h.Store().heldGet(dir + "\x00" + tip)
		if !ok {
			t.Fatalf("%s has no answer", tip)
		}
		if a.Held {
			held++
		}
	}
	if len(tips) != mergeAskMax+2 || held != 1 {
		t.Errorf("%d of %d tips held, want only claude/sq", held, len(tips))
	}
}

func TestASlowSweepDoesNotStopTheCollectTimer(t *testing.T) {
	h, _ := hygieneRepo(t)
	h.Rooms, h.Repos = passRooms{}, func() ([]Repo, error) { return nil, nil }
	h.CollectEvery, h.MirrorEvery = 5*time.Millisecond, time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	sweeping, ticks := make(chan struct{}), make(chan struct{})
	h.hk.inSweep = func() { close(sweeping); <-ctx.Done() }
	h.Observed = func() {
		select {
		case ticks <- struct{}{}:
		case <-ctx.Done():
		}
	}
	defer h.Runner.Stop(10 * time.Second)
	defer cancel()
	h.Start(ctx, 10*time.Second)
	bound := time.After(30 * time.Second)
	for began, after := (<-chan struct{})(sweeping), 0; after < 3; {
		select {
		case <-began:
			began = nil
		case <-ticks:
			if began == nil {
				after++
			}
		case <-bound:
			t.Fatal("the collect timer stopped while a sweep ran")
		}
	}
}

func TestSweepAllGoesOnPastARepositoryThatFails(t *testing.T) {
	h, dir := hygieneRepo(t)
	bad := filepath.Join(h.Dir, "github", "a", "bad.git")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, Marker), []byte("made by test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.SweepAll(context.Background()); err == nil || !strings.Contains(err.Error(), "github/a/bad") {
		t.Errorf("err = %v", err)
	}
	if left := strings.Join(refsOf(t, dir), " "); strings.Contains(left, "refs/heads/claude/sq") {
		t.Errorf("the repository after the failing one was not swept: %s", left)
	}
}

func TestABundleOlderThanTheRetentionIsRemoved(t *testing.T) {
	h, _ := hygieneRepo(t)
	h.BundleRetentionDays = func() int { return 30 }
	bd := h.BundleDir("github/o/r")
	if err := os.MkdirAll(bd, 0o755); err != nil {
		t.Fatal(err)
	}
	old, young := filepath.Join(bd, "old.bundle"), filepath.Join(bd, "young.bundle")
	for _, p := range []string{old, young} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(old, time.Now(), time.Now().Add(-40*day)); err != nil {
		t.Fatal(err)
	}
	if err := h.ExpireBundles(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the old bundle is still there")
	}
	if _, err := os.Stat(young); err != nil {
		t.Error("the young bundle was removed")
	}
	h.BundleRetentionDays = func() int { return 0 }
	if err := os.Chtimes(young, time.Now(), time.Now().Add(-400*day)); err != nil {
		t.Fatal(err)
	}
	_ = h.ExpireBundles()
	if _, err := os.Stat(young); err != nil {
		t.Error("retention 0 removed a bundle")
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// A SWEEP WRITES NO LOOSE OBJECT TO THE STORE: merge-tree --write-tree made trees nothing referenced, hundreds of
// thousands a day on the hub.
func TestSweepWritesNoLooseObjects(t *testing.T) {
	h, dir := hygieneRepo(t)
	loose := func() int {
		n := 0
		_ = filepath.WalkDir(filepath.Join(dir, "objects"), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && len(filepath.Base(filepath.Dir(p))) == 2 {
				n++
			}
			return nil
		})
		return n
	}
	run := func(stdin string, args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Stdin = strings.NewReader(stdin)
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	blob := run("only on a side\n", "hash-object", "-w", "--stdin")
	main := run("", "rev-parse", "refs/heads/claude/main")
	tree := run("100644 blob "+blob+"\td\n"+run("", "ls-tree", main+"~1"), "mktree")
	side := run("", "commit-tree", "-m", "side", tree, "-p", main+"~1")
	run("", "update-ref", "refs/heads/claude/side", side)
	before := loose()
	if _, err := h.Store().SweepLanded(context.Background(), "github/o/r"); err != nil {
		t.Fatal(err)
	}
	if after := loose(); after != before {
		t.Fatalf("loose objects %d before the sweep, %d after", before, after)
	}
}
