//go:build integration

package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A ROOM WITH NO RECORD AND NO LOCK, whose ~/.claude is linked into a checkout of the pack, reports the pack installed at the
// checkout's HEAD, so the hub raises no "no agent pack installed".
func TestSetupCheckReportsALinkedCheckoutAsTheInstalledPack(t *testing.T) {
	root := t.TempDir()
	co := filepath.Join(root, "dotfiles")
	if err := os.MkdirAll(filepath.Join(co, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(co, "claude", "CLAUDE.md"), []byte("rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		c := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + t.TempDir(),
			"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		c.Dir = co
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("remote", "add", "origin", "https://github.com/dovholuknf/dotfiles.git")
	git("add", "-A")
	git("commit", "-qm", "x")
	head := git("rev-parse", "HEAD")

	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := installedPacks(home, func(string) string { return "" }); len(got) != 0 {
		t.Fatalf("a folder with no pack reported %+v", got)
	}
	if err := os.Symlink(filepath.Join(co, "claude", "CLAUDE.md"), filepath.Join(home, ".claude", "CLAUDE.md")); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	got := installedPacks(home, func(string) string { return "" })
	if len(got) != 1 || got[0].Runner != "claude" || got[0].Repo != "dovholuknf/dotfiles" || got[0].Commit != head {
		t.Fatalf("packs = %+v, want claude dovholuknf/dotfiles at %s", got, head)
	}
}
