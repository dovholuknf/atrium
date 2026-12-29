//go:build integration

package home

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestAHubThatDoesNotHoldTheRepoBasesTheCopyOnTheLocalBranchAndAnotherFailureStillRefuses(t *testing.T) {
	t.Parallel()
	hub := filepath.Join(t.TempDir(), "hub")
	gitT(t, filepath.Dir(hub), "init", "-q", "-b", "claude/main", hub)
	gitT(t, hub, "commit", "-q", "--allow-empty", "-m", "one")
	tip := gitT(t, hub, "rev-parse", "HEAD")
	if notOnHub(errors.New("fatal: unable to access 'x': Could not resolve host")) || notOnHub(errors.New("does not appear to be a git repository")) ||
		notOnHub(errors.New("fatal: 'C:\\Temp\\Test4040404\\hub.git' does not appear to be a git repository")) {
		t.Fatal("an unreachable hub read as not holding the repo")
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	clone := filepath.Join(t.TempDir(), "clone")
	gitT(t, filepath.Dir(clone), "clone", "-q", hub, clone)
	gitT(t, clone, "remote", "rename", "origin", "other")
	gitT(t, clone, "remote", "add", "hub", srv.URL+"/git/hub/github/o/r.git")
	dd := DirsOf(filepath.Join(t.TempDir(), "home"))
	_, base, err := AddHomeWorktree(clone, dd, "", "claude/main", "a", nil)
	if err != nil || base != "claude/main" || gitT(t, dd.Work, "rev-parse", "HEAD") != tip {
		t.Fatalf("a hub that does not hold the repo: base %q err %v, want the local claude/main", base, err)
	}
	gitT(t, clone, "remote", "set-url", "hub", "http://127.0.0.1:1/git/hub/github/o/r.git")
	if _, _, err := AddHomeWorktree(clone, DirsOf(filepath.Join(t.TempDir(), "home")), "", "claude/main", "b", nil); err == nil {
		t.Fatal("a hub that could not be reached did not refuse")
	}
}

func TestGitsDubiousOwnershipRefusalNamesTheFix(t *testing.T) {
	t.Parallel()
	err := gitRefusal(filepath.FromSlash("D:/g/atrium"), errors.New("fatal: detected dubious ownership in repository at 'D:/g/atrium'"))
	if !strings.Contains(err.Error(), "dubious ownership") || !strings.Contains(err.Error(), "git config --global --add safe.directory D:/g/atrium") {
		t.Fatalf("refusal %q names neither git's error nor the fix", err)
	}
	if strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("refusal %q reads as a missing branch", err)
	}
}

func TestAnExplicitClaudeMainBaseIsFetchedFromTheHubOrRefused(t *testing.T) {
	t.Parallel()
	hub := filepath.Join(t.TempDir(), "hub")
	gitT(t, filepath.Dir(hub), "init", "-q", "-b", "claude/main", hub)
	gitT(t, hub, "commit", "-q", "--allow-empty", "-m", "one")
	clone := filepath.Join(t.TempDir(), "clone")
	gitT(t, filepath.Dir(clone), "clone", "-q", hub, clone)
	gitT(t, clone, "remote", "rename", "origin", "hub")
	gitT(t, hub, "commit", "-q", "--allow-empty", "-m", "two")
	tip := gitT(t, hub, "rev-parse", "HEAD")

	dd := DirsOf(filepath.Join(t.TempDir(), "home"))
	_, base, err := AddHomeWorktree(clone, dd, "", "claude/main", "a", nil)
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	if got := gitT(t, dd.Work, "rev-parse", "HEAD"); got != tip || base != "hub/claude/main" {
		t.Fatalf("worktree at %s base %q, want the hub's %s", got, base, tip)
	}

	gitT(t, clone, "remote", "set-url", "hub", filepath.Join(t.TempDir(), "gone"))
	dd2 := DirsOf(filepath.Join(t.TempDir(), "home"))
	if _, _, err := AddHomeWorktree(clone, dd2, "", "claude/main", "b", nil); err == nil {
		t.Fatal("an unreachable hub did not refuse a launch based on claude/main")
	}
}
