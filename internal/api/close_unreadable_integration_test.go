//go:build integration

package api

import (
	"os"
	"path/filepath"
	"testing"
)

// Pass 1 bug 1: a close whose git check of the worktree fails must not delete the work in it.
func TestReproCloseDeletesWorkWhenGitStatusFails(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	oh, card, wt, _ := openForClose(t)
	wip := filepath.Join(filepath.FromSlash(wt), "wip.txt")
	if err := os.WriteFile(wip, []byte("unsaved work"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A corrupt index makes `git status` fail. The rest of git, and the removal, still work.
	index := git(t, filepath.FromSlash(wt), "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err := os.WriteFile(index, []byte("not an index"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := closeCall(t, oh, card, map[string]any{"confirm": true})
	if !exists(wip) {
		t.Fatalf("git status failed, yet the close answered %d closed=%v asks=%d and deleted wip.txt",
			code, out.Closed, len(out.Asks))
	}
}
