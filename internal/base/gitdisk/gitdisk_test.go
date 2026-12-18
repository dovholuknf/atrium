package gitdisk

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutAndWorktreeReadTheSameRepository(t *testing.T) {
	root := t.TempDir()
	main, wt := filepath.Join(root, "repo"), filepath.Join(root, "wt")
	write(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	admin := filepath.Join(main, ".git", "worktrees", "wt")
	write(t, filepath.Join(admin, "HEAD"), "ref: refs/heads/feature/x\n")
	write(t, filepath.Join(admin, "commondir"), "../..\n")
	write(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.ToSlash(admin)+"\n")

	g, linked := GitDir(main)
	if g != filepath.Join(main, ".git") || linked {
		t.Fatalf("checkout: %q %v", g, linked)
	}
	if b := HeadBranch(g); b != "main" {
		t.Fatalf("checkout branch %q", b)
	}
	if c := CommonDir(g); c != g {
		t.Fatalf("checkout common %q", c)
	}

	g, linked = GitDir(wt)
	if g != admin || !linked {
		t.Fatalf("worktree: %q %v", g, linked)
	}
	if b := HeadBranch(g); b != "feature/x" {
		t.Fatalf("worktree branch %q", b)
	}
	if c := CommonDir(g); c != filepath.Join(main, ".git") {
		t.Fatalf("worktree common %q", c)
	}
}

func TestAFileWithoutGitdirNamesNothing(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".git"), filepath.Join(dir, "elsewhere"))
	if g, _ := GitDir(dir); g != "" {
		t.Fatalf("got %q", g)
	}
	if g, _ := GitDir("relative"); g != "" {
		t.Fatalf("relative got %q", g)
	}
	if b := HeadBranch(""); b != "" {
		t.Fatalf("empty gitdir branch %q", b)
	}
}

func TestDetachedHeadIsReadableWithNoRef(t *testing.T) {
	g := t.TempDir()
	write(t, filepath.Join(g, "HEAD"), "0123456789abcdef0123456789abcdef01234567\n")
	if ref, ok := HeadRef(g); ref != "" || !ok {
		t.Fatalf("detached: %q %v", ref, ok)
	}
	if _, ok := HeadRef(filepath.Join(g, "missing")); ok {
		t.Fatal("a missing HEAD read as ok")
	}
}
