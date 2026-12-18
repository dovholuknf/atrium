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
)

func TestPackAllPacksARepositoryWithManyLooseObjects(t *testing.T) {
	h, dir := stashRepo(t, nil)
	gitOut(t, dir, "config", "gc.auto", "256")
	var paths strings.Builder
	for i := 0; i < 2000; i++ {
		f := filepath.Join(t.TempDir(), "f")
		if err := os.WriteFile(f, []byte(fmt.Sprintf("blob %d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		paths.WriteString(f + "\n")
	}
	c := exec.Command("git", "hash-object", "-w", "--stdin-paths")
	c.Dir = dir
	c.Stdin = strings.NewReader(paths.String())
	shas, err := c.Output()
	if err != nil {
		t.Fatalf("hash-object: %v", err)
	}
	var tree strings.Builder
	for i, sha := range strings.Fields(string(shas)) {
		fmt.Fprintf(&tree, "100644 blob %s\tf%d\n", sha, i)
	}
	c = exec.Command("git", "mktree")
	c.Dir = dir
	c.Stdin = strings.NewReader(tree.String())
	root, err := c.Output()
	if err != nil {
		t.Fatalf("mktree: %v", err)
	}
	commit := gitOut(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit-tree", "-m", "m", strings.TrimSpace(string(root)))
	gitOut(t, dir, "update-ref", "refs/heads/claude/x", strings.TrimSpace(commit))
	if out := gitOut(t, dir, "count-objects", "-v"); !strings.Contains(out, "packs: 0") {
		t.Fatalf("setup: %s", out)
	}
	h.PackAll(context.Background())
	out := gitOut(t, dir, "count-objects", "-v")
	if strings.Contains(out, "in-pack: 0") {
		t.Fatalf("not packed:\n%s", out)
	}
}
