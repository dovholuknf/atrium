//go:build integration

package roomspec

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + t.TempDir(), "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A RUNNER FOLDER LINKED INTO A CHECKOUT OF THE PACK is the pack run live: it is found at the checkout's HEAD, with the
// repository its origin names. A real agents folder or a link elsewhere does not stop it.
func TestLinkedCheckoutFindsAFolderRunLiveFromACheckout(t *testing.T) {
	co := filepath.Join(t.TempDir(), "dotfiles")
	write(t, filepath.Join(co, "claude", "CLAUDE.md"), "rules")
	write(t, filepath.Join(co, "claude", "skills", "s", "SKILL.md"), "skill")
	gitIn(t, co, "init", "-q")
	gitIn(t, co, "remote", "add", "origin", "git@github.com:dovholuknf/dotfiles.git")
	gitIn(t, co, "add", "-A")
	gitIn(t, co, "commit", "-qm", "x")
	head := gitIn(t, co, "rev-parse", "HEAD")

	dir := filepath.Join(t.TempDir(), ".claude")
	write(t, filepath.Join(dir, "agents", "mine.md"), "a real agent")
	if err := os.MkdirAll(filepath.Join(dir, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := LinkedCheckout(dir); ok {
		t.Fatal("a folder with no link was called linked")
	}
	if err := os.Symlink(filepath.Join(co, "claude", "CLAUDE.md"), filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	if err := os.Symlink(filepath.Join(co, "claude", "skills", "s"), filepath.Join(dir, "skills", "s")); err != nil {
		t.Fatal(err)
	}
	got, ok := LinkedCheckout(dir)
	if !ok || got.Repo != "dovholuknf/dotfiles" || got.Commit != head || got.Branch == "" {
		t.Fatalf("linked = %+v %v", got, ok)
	}
	gitIn(t, co, "pack-refs", "--all")
	if again, ok := LinkedCheckout(dir); !ok || again != got {
		t.Fatalf("after pack-refs: %+v %v, was %+v", again, ok, got)
	}
	if !SameRepo(got.Repo, "DovholukNF/Dotfiles") {
		t.Fatal("repo names are compared without case")
	}
	st, d := linkedStatus(got, "dovholuknf/dotfiles", "main", head)
	if st != StatusOK || !strings.Contains(d, "nothing was written") {
		t.Fatalf("at the tip: %s %s", st, d)
	}
	if st, _ = linkedStatus(got, "dovholuknf/dotfiles", "main", "deadbeefdeadbeef"); st != StatusWarn {
		t.Fatalf("behind the tip: %s", st)
	}

	// a link out of any checkout, and a dangling one, are ignored: the operator's folder holds other links
	other := t.TempDir()
	write(t, filepath.Join(other, "x.md"), "x")
	if err := os.Symlink(filepath.Join(other, "x.md"), filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "gone"), filepath.Join(dir, "hooks")); err != nil {
		t.Fatal(err)
	}
	if again, ok := LinkedCheckout(dir); !ok || again != got {
		t.Fatalf("with other links: %+v %v", again, ok)
	}
	// links only out of any checkout are not a linked pack, and neither is a folder with none
	if err := os.Remove(filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "skills", "s")); err != nil {
		t.Fatal(err)
	}
	if _, ok := LinkedCheckout(dir); ok {
		t.Fatal("links out of every checkout were called linked")
	}
}
