//go:build integration

package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeNewListRm(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "repo")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", main}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	run("init", "-b", "claude/main")
	run("-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "x")
	if err := os.WriteFile(filepath.Join(dir, "target.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "target.md"), filepath.Join(main, "CLAUDE.md")); err != nil {
		t.Skip("no symlinks")
	}
	t.Chdir(main)

	var out bytes.Buffer
	root := filepath.Join(dir, "wts")
	if err := worktreeNew(&out, "w1", "claude/main", root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(filepath.Join(root, "w1", "CLAUDE.md")); err != nil {
		t.Fatalf("CLAUDE.md not linked: %v", err)
	}
	if err := worktreeNew(&out, "w1", "claude/main", root); err == nil {
		t.Fatal("second new should be refused")
	}
	out.Reset()
	if err := worktreeList(&out, "claude/main"); err != nil || !strings.Contains(out.String(), "claude/w1") {
		t.Fatalf("list: %v %q", err, out.String())
	}
	if err := worktreeRm(&out, "w1", "claude/main"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "w1")); !os.IsNotExist(err) {
		t.Fatal("worktree still there")
	}
	if _, err := exec.Command("git", "-C", main, "rev-parse", "--verify", "claude/w1").Output(); err == nil {
		t.Fatal("merged branch not deleted")
	}
}

// audit asks this room with the caller's name, prints the room's text, and refuses prefix and path together before
// asking.
func TestWorktreeAuditAsksThisRoomAsTheCaller(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/worktrees/audit" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "wt/a  claude/a  removable\n"})
	}))
	t.Cleanup(srv.Close)
	loc := filepath.Join(t.TempDir(), "daemon.json")
	raw, _ := json.Marshal(map[string]any{"board": srv.URL, "pid": os.Getpid()})
	if err := os.WriteFile(loc, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATRIUM_LOCATION", loc)
	t.Setenv("ATRIUM_SHARED_LOCATION", "-")
	t.Setenv("ATRIUM_AGENT_NAME", "sa1")

	out, err := runHuman(t, "worktree", "audit", "--prefix", "wt/")
	if err != nil || out != "wt/a  claude/a  removable\n" || got["caller"] != "sa1" || got["prefix"] != "wt/" {
		t.Fatalf("printed %q, asked %v, %v", out, got, err)
	}
	got = nil
	if _, err := runHuman(t, "worktree", "audit", "--prefix", "a", "--path", "b"); err == nil || got != nil {
		t.Fatalf("prefix and path together: %v, asked %v", err, got)
	}
}
