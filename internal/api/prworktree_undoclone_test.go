package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A failed open leaves a folder that was there before the request, or a clone atrium did not mark as made, in place.
func TestUndoPRWorktreeKeepsFoldersItDidNotMake(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, tc := range []struct {
		name   string
		cloned bool
	}{{"existing folder", false}, {"clone without the made mark", true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "o", "r")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			undoPRWorktree(prWorktreeResult{Repo: filepath.ToSlash(dir), Cloned: tc.cloned})
			if _, err := os.Stat(dir); err != nil {
				t.Fatalf("the folder was removed: %v", err)
			}
		})
	}
}
