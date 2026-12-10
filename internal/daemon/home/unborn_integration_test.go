//go:build integration

package home

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAHomeOnARepoWithNoCommitsGetsItsOwnUnbornBranch(t *testing.T) {
	t.Parallel()
	clone := filepath.Join(t.TempDir(), "emptyrepo")
	if out, err := exec.Command("git", "init", "-q", "-b", "main", clone).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if !Unborn(clone) {
		t.Fatal("a fresh git init reads as having a commit")
	}
	dd := DirsOf(filepath.Join(t.TempDir(), "home"))
	branch, base, err := AddHomeWorktree(clone, dd, "", "", "first-card", nil)
	if err != nil {
		t.Fatalf("an empty repo refused the launch: %v", err)
	}
	if branch != "claude/first-card" || base != "" {
		t.Fatalf("branch %q base %q", branch, base)
	}
	out, err := exec.Command("git", "-C", dd.Work, "symbolic-ref", "--short", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(out)) != "claude/first-card" {
		t.Fatalf("the worktree is on %q (%v)", out, err)
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func TestAnUnbornMainWithOtherHistoryAndAMisspeltBaseNamesTheBranch(t *testing.T) {
	t.Parallel()
	clone := filepath.Join(t.TempDir(), "r")
	gitRun(t, filepath.Dir(clone), "init", "-q", "-b", "main", clone)
	gitRun(t, clone, "checkout", "-q", "--orphan", "claude/old")
	gitRun(t, clone, "commit", "-q", "--allow-empty", "-m", "root")
	gitRun(t, clone, "checkout", "-q", "--orphan", "main")
	gitRun(t, clone, "rm", "-rqf", "--ignore-unmatch", ".")
	if !HeadUnborn(clone) {
		t.Fatal("main is not unborn")
	}
	for _, base := range []string{"claude/mian", "main"} {
		dd := DirsOf(filepath.Join(t.TempDir(), "h"))
		_, _, err := AddHomeWorktree(clone, dd, "", base, "x", nil)
		if err == nil || !strings.Contains(err.Error(), "branch "+base+" does not exist") {
			t.Fatalf("base %s: err %v", base, err)
		}
	}
}

func TestAnUnbornCloneFetchesTheHubsClaudeMainBeforeItOrphans(t *testing.T) {
	t.Parallel()
	hub := filepath.Join(t.TempDir(), "hub")
	gitRun(t, filepath.Dir(hub), "init", "-q", "-b", "claude/main", hub)
	gitRun(t, hub, "commit", "-q", "--allow-empty", "-m", "one")
	clone := filepath.Join(t.TempDir(), "clone")
	gitRun(t, filepath.Dir(clone), "init", "-q", "-b", "main", clone)
	gitRun(t, clone, "remote", "add", "hub", hub)
	dd := DirsOf(filepath.Join(t.TempDir(), "h"))
	_, base, err := AddHomeWorktree(clone, dd, "", "", "x", nil)
	if err != nil || base != "hub/claude/main" {
		t.Fatalf("base %q err %v", base, err)
	}
}

func TestAMissingBaseOnARepoWithHistoryNamesTheBranchAndTheFix(t *testing.T) {
	t.Parallel()
	clone := filepath.Join(t.TempDir(), "r")
	gitRun(t, filepath.Dir(clone), "init", "-q", "-b", "claude/main", clone)
	gitRun(t, clone, "commit", "-q", "--allow-empty", "-m", "root")
	dd := DirsOf(filepath.Join(t.TempDir(), "h"))
	_, _, err := AddHomeWorktree(clone, dd, "", "nope", "x", nil)
	if err == nil || !strings.Contains(err.Error(), "branch nope does not exist") || !strings.Contains(err.Error(), "pick another base") {
		t.Fatalf("err %v", err)
	}
	if strings.Contains(err.Error(), "fatal") {
		t.Fatalf("raw git text leaked: %v", err)
	}
}
