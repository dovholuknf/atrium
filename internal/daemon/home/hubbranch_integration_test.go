//go:build integration

package home

import (
	"path/filepath"
	"testing"
)

func TestALaunchFetchesABaseOrBranchTheCloneLacksFromTheHub(t *testing.T) {
	t.Parallel()
	hub := filepath.Join(t.TempDir(), "hub")
	gitT(t, filepath.Dir(hub), "init", "-q", "-b", "claude/main", hub)
	gitT(t, hub, "commit", "-q", "--allow-empty", "-m", "one")
	clone := filepath.Join(t.TempDir(), "clone")
	gitT(t, filepath.Dir(clone), "clone", "-q", hub, clone)
	gitT(t, clone, "remote", "rename", "origin", "hub")
	gitT(t, hub, "checkout", "-q", "-b", "claude/design")
	gitT(t, hub, "commit", "-q", "--allow-empty", "-m", "design")
	design := gitT(t, hub, "rev-parse", "HEAD")
	gitT(t, hub, "checkout", "-q", "-b", "claude/share-previews")
	gitT(t, hub, "commit", "-q", "--allow-empty", "-m", "previews")
	previews := gitT(t, hub, "rev-parse", "HEAD")
	gitT(t, hub, "checkout", "-q", "claude/main")

	dd := DirsOf(filepath.Join(t.TempDir(), "home"))
	branch, base, err := AddHomeWorktree(clone, dd, "", "claude/design", "a", nil)
	if err != nil {
		t.Fatalf("a base only the hub has refused the launch: %v", err)
	}
	if got := gitT(t, dd.Work, "rev-parse", "HEAD"); got != design || base != "hub/claude/design" || branch != "claude/a" {
		t.Fatalf("worktree at %s on %s base %q, want claude/a from the hub's claude/design %s", got, branch, base, design)
	}

	dd2 := DirsOf(filepath.Join(t.TempDir(), "home"))
	branch, _, err = AddHomeWorktree(clone, dd2, "claude/share-previews", "", "b", nil)
	if err != nil {
		t.Fatalf("a branch only the hub has refused the launch: %v", err)
	}
	if got := gitT(t, dd2.Work, "rev-parse", "HEAD"); got != previews || branch != "claude/share-previews" {
		t.Fatalf("worktree at %s on %s, want the hub's claude/share-previews %s", got, branch, previews)
	}

	dd3 := DirsOf(filepath.Join(t.TempDir(), "home"))
	if _, _, err := AddHomeWorktree(clone, dd3, "", "claude/nowhere", "c", nil); err == nil {
		t.Fatal("a base neither the clone nor the hub has did not refuse the launch")
	}
}

func TestOriginRefReadsAHubOnlyClone(t *testing.T) {
	t.Parallel()
	clone := filepath.Join(t.TempDir(), "clone")
	gitT(t, filepath.Dir(clone), "init", "-q", clone)
	gitT(t, clone, "remote", "add", "hub", "http://127.0.0.1:7777/git/hub/github/dovholuknf/atrium.git")
	ref, ok := OriginRef(clone)
	if !ok || ref.Name() != "github/dovholuknf/atrium" {
		t.Fatalf("OriginRef = %+v %v, want github/dovholuknf/atrium", ref, ok)
	}
}
