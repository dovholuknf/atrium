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
	if len(res.Deleted) != 2 || len(res.Unlanded) != 2 {
		t.Fatalf("result = %+v", res)
	}
	left := strings.Join(refsOf(t, dir), " ")
	for _, want := range []string{"refs/heads/claude/main", "claude/uniq", "stash/abc12345/claude/uniq"} {
		if !strings.Contains(left, want) {
			t.Errorf("%s was deleted: %s", want, left)
		}
	}
	if strings.Contains(left, "claude/sq") {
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
		if err != nil || len(res.Unlanded) != 2 {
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
	if err != nil || len(res.Deleted) != 2 {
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
		if err != nil || len(res.Unlanded) != 2 {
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
	if n, res := sweep(); n > 12 || len(res.Unlanded) != 63 {
		t.Fatalf("a cold sweep of 65 branches, two of them landed, ran %d git commands, want a handful: %+v", n, res)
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
		t.Fatalf("a claude/main move over 63 branches ran %d git commands, want a handful", n)
	}
	if strings.Join(res.Deleted, " ") != "refs/heads/claude/same" || len(res.Unlanded) != 62 {
		t.Fatalf("after the move: %+v", res)
	}
}

func TestSweepSkipsABranchPushedJustNow(t *testing.T) {
	h, dir := hygieneRepo(t)
	h.PushLog = seedPushes(t, map[string]time.Duration{"refs/heads/claude/sq": time.Hour})
	res, err := h.Store().SweepLanded(context.Background(), "github/o/r")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(refsOf(t, dir), " "), "refs/heads/claude/sq") || len(res.Deleted) != 1 {
		t.Errorf("result = %+v, refs = %v", res, refsOf(t, dir))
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
		filepath.WalkDir(filepath.Join(dir, "objects"), func(p string, d os.DirEntry, err error) error {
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
