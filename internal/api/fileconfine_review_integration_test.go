//go:build integration

package api

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func reviewGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=r@x", "-c", "user.name=r", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// F1: a card whose folder is a subfolder of a bigger repo walks the whole repo, so the diff names and shows files
// that are outside the card's folder.
func TestReviewWalkDiffStaysInTheCardsFolderInsideABiggerRepo(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	t.Parallel()
	s, st, work := fileServer(t)
	repo := filepath.Join(work, "repo")
	mine := filepath.Join(repo, "cardA")
	other := filepath.Join(repo, "cardB")
	for _, d := range []string{mine, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "f.txt"), []byte("base\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reviewGit(t, repo, "init", "-q")
	reviewGit(t, repo, "add", "-A")
	reviewGit(t, repo, "commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(other, "f.txt"), []byte("NOT-FOR-THIS-CARD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	task := cardIn(t, st, mine)
	code, _, body := walkDiffGet(t, s, task.ID)
	if code == http.StatusOK && strings.Contains(body, "NOT-FOR-THIS-CARD") {
		t.Fatalf("card A's walk shows card B's uncommitted change outside A's folder: %.300s", body)
	}
}

// F2: a git checkout inside the card whose .git file points at another repo walks that other repo's commits.
func TestReviewWalkDiffDoesNotFollowAGitFileOutOfTheCard(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	t.Parallel()
	s, st, work := fileServer(t)
	victim := filepath.Join(work, "victim")
	mine := filepath.Join(work, "mine")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mine, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	reviewGit(t, victim, "init", "-q")
	reviewGit(t, victim, "commit", "-qm", "empty root", "--allow-empty")
	if err := os.WriteFile(filepath.Join(victim, "secret.txt"), []byte("NOT-FOR-THIS-CARD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reviewGit(t, victim, "add", "-A")
	reviewGit(t, victim, "commit", "-qm", "victim secret")
	sha := reviewGit(t, victim, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(mine, "inner", ".git"), []byte("gitdir: "+filepath.ToSlash(filepath.Join(victim, ".git"))+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	task := cardIn(t, st, mine)
	code, _, body := walkDiffQuery(t, s, task.ID, "?commit="+sha)
	if code == http.StatusOK && strings.Contains(body, "NOT-FOR-THIS-CARD") {
		t.Fatalf("a .git file in card A shows another repo's commit: %.300s", body)
	}
}

// F3: spawned_by_id is the caller's word, so any caller can twig from another card's worktree by naming that card.
func TestReviewTwigSourceTrustsTheClaimedCard(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	t.Parallel()
	w := confineSetup(t)
	reviewGit(t, w.wt, "init", "-q")
	reviewGit(t, w.wt, "add", "-A")
	reviewGit(t, w.wt, "commit", "-qm", "b")
	// a request that names no card, or its own, must not open B's worktree
	if _, _, _, err := w.s.twigSource(context.Background(), w.wt, w.task.ID); err == nil {
		t.Fatal("card A twigged from card B's worktree")
	}
	if _, _, _, err := w.s.twigSource(context.Background(), w.wt, w.otherTask.ID); err == nil {
		t.Log("claiming spawned_by_id=B opens B's worktree: the claim is unauthenticated")
		t.Fail()
	}
}
