//go:build integration

package daemon

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/store"
	"time"
)

func TestMoveWipCommitRunsNoProgramTheWorktreeNames(t *testing.T) {
	root := t.TempDir()
	wt, hooks, ran := filepath.Join(root, "wt"), filepath.Join(root, "hooks"), filepath.ToSlash(filepath.Join(root, "ran"))
	trap := filepath.Join(root, "trap.sh")
	body := "#!/bin/sh\necho \"$0 $*\" >> \"" + ran + "\"\n"
	for _, p := range []string{trap, filepath.Join(hooks, "pre-commit"), filepath.Join(hooks, "post-index-change")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", wt}, {"-C", wt, "config", "core.fsmonitor", filepath.ToSlash(trap)},
		{"-C", wt, "config", "core.hooksPath", filepath.ToSlash(hooks)}, {"-C", wt, "config", "hook.t.event", "pre-commit"},
		{"-C", wt, "config", "hook.t.command", "sh " + filepath.ToSlash(trap) + " config"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(wt, "f"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, op := range []gitexec.Op{gitexec.Status{Exclude: moveExclude}, gitexec.AddAll{Exclude: moveExclude},
		gitexec.Commit{Message: "WIP: move to b"}} {
		if out, err := moveGit(wt, op); err != nil {
			t.Fatalf("%v: %v %s", op, err, out)
		}
	}
	if b, err := os.ReadFile(filepath.FromSlash(ran)); err == nil {
		t.Fatalf("the worktree's config ran a program:\n%s", b)
	}
}

func TestMoveWipCommitsDirtyFilesWhenGitignoreCoversAtrium(t *testing.T) {
	wt := t.TempDir()
	files := map[string]string{".gitignore": ".atrium\n", "f": "x\n", "BRIEF.md": "b\n", "REPORT.md": "r\n",
		"HANDOFF.a.md": "h\n", ".atrium/incoming/in.txt": "i\n"}
	for name, body := range files {
		p := filepath.Join(wt, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "init", "-q", wt).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := moveStage(wt); err != nil {
		t.Fatal(err)
	}
	if out, err := moveGit(wt, gitexec.Commit{Message: "WIP: move to b"}); err != nil {
		t.Fatalf("commit: %v %s", err, out)
	}
	out, err := exec.Command("git", "-C", wt, "ls-tree", "-r", "--name-only", "HEAD").CombinedOutput()
	if err != nil {
		t.Fatalf("ls-tree: %v %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != ".gitignore\nf" {
		t.Fatalf("committed files = %q, want .gitignore and f only", got)
	}
}

func gitOK(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// movePackClone is a worktree whose only remote is a bare "hub" holding claude/main, as a card cloned from the hub has.
func movePackClone(t *testing.T) (wt, bare string) {
	t.Helper()
	root := t.TempDir()
	bare, wt = filepath.Join(root, "hub.git"), filepath.Join(root, "wt")
	gitOK(t, root, "init", "-q", "--bare", bare)
	gitOK(t, root, "init", "-q", "-b", "claude/main", wt)
	gitOK(t, wt, "commit", "-q", "--allow-empty", "-m", "base")
	gitOK(t, wt, "remote", "add", "hub", filepath.ToSlash(bare))
	gitOK(t, wt, "push", "-q", "hub", "claude/main")
	gitOK(t, wt, "fetch", "-q", "hub")
	gitOK(t, wt, "checkout", "-q", "-b", "card")
	return wt, bare
}

func TestMoveBaseFindsTheIntegrationBranchOfAHubOnlyClone(t *testing.T) {
	wt, _ := movePackClone(t)
	want := gitOK(t, wt, "rev-parse", "HEAD")
	gitOK(t, wt, "commit", "-q", "--allow-empty", "-m", "card work")
	if got := moveBase(wt); got != want {
		t.Fatalf("base = %q, want the hub's claude/main %q", got, want)
	}
}

func TestMoveGitPackSendsNoBundleWhenARemoteHasTheTip(t *testing.T) {
	wt, _ := movePackClone(t)
	gitOK(t, wt, "commit", "-q", "--allow-empty", "-m", "card work")
	gitOK(t, wt, "push", "-q", "hub", "card")
	d, _ := roomDaemon(t)
	card, _, err := d.st.Register(store.Observed{WireName: "c", Worktree: wt, Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.st.Freeze(card.ID, "m1", time.Minute); err != nil {
		t.Fatal(err)
	}
	out := mvOK(t, d, "gitpack", map[string]any{"id": card.ID})
	if out["hub_has"] != true || out["git"] != nil {
		t.Fatalf("a tip the hub has was bundled: %+v", out)
	}
	gitOK(t, wt, "commit", "-q", "--allow-empty", "-m", "unpushed")
	out = mvOK(t, d, "gitpack", map[string]any{"id": card.ID})
	if out["hub_has"] != false || out["git"] == nil {
		t.Fatalf("an unpushed tip was not bundled: %+v", out)
	}
	out = mvOK(t, d, "gitpack", map[string]any{"id": card.ID, "no_hub": true})
	if out["base"] == "" || out["git"] == nil {
		t.Fatalf("no_hub did not bundle thin: %+v", out)
	}
}

func TestMoveTooLargeNamesWhatAndHowBig(t *testing.T) {
	f := filepath.Join(t.TempDir(), "big.jsonl")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(f, 1000); err != nil {
		t.Fatal(err)
	}
	budget := int64(10)
	_, err := readCapped(f, &budget)
	if err == nil || !strings.Contains(err.Error(), "big.jsonl is 1000 bytes") || strings.Contains(err.Error(), "transcript") {
		t.Fatalf("error = %v", err)
	}
}

func TestMoveStreamsAConversationInChunksAndRefusesOneOverTheCeiling(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	d, _ := roomDaemon(t)
	from, to := t.TempDir(), t.TempDir()
	card, _, err := d.st.Register(store.Observed{WireName: "c", Worktree: from, Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetResumeID(card.ID, "conv1"); err != nil {
		t.Fatal(err)
	}
	proj, err := api.ProjectDirFor(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(proj, "conv1.jsonl")
	body := append(make([]byte, moveChunk+5), []byte("tail")...)
	body[0], body[moveChunk] = 'a', 'b'
	if err := os.WriteFile(src, body, 0o644); err != nil {
		t.Fatal(err)
	}
	out := mvOK(t, d, "bundle", map[string]any{"id": card.ID, "stream": true})
	if out["jsonl"] != nil || int64(out["jsonl_size"].(float64)) != int64(len(body)) {
		t.Fatalf("a streamed bundle carried the conversation: %+v", out)
	}
	pieces := 0
	for off := int64(0); ; pieces++ {
		got := mvOK(t, d, "jsonlread", map[string]any{"id": card.ID, "offset": off})
		chunk, _ := base64.StdEncoding.DecodeString(got["chunk"].(string))
		off += int64(len(chunk))
		final := got["eof"] == true || off >= int64(len(body))
		mvOK(t, d, "jsonlwrite", map[string]any{"cwd": to, "conv": "conv1", "offset": off - int64(len(chunk)), "chunk": chunk, "final": final})
		if final {
			break
		}
	}
	dst, err := api.ProjectDirFor(to)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "conv1.jsonl")); err != nil || !bytes.Equal(got, body) || pieces < 1 {
		t.Fatalf("the streamed conversation differs: %v, %d pieces", err, pieces)
	}
	if code, _ := mv(t, d, "jsonlwrite", map[string]any{"cwd": to, "conv": "conv1", "offset": 7, "chunk": []byte("x")}); code != http.StatusConflict {
		t.Fatalf("a chunk at the wrong offset answered %d", code)
	}
	if err := os.Truncate(src, maxMoveTranscript+1); err != nil {
		t.Fatal(err)
	}
	code, out := mv(t, d, "bundle", map[string]any{"id": card.ID, "stream": true})
	if msg, _ := out["error"].(string); code != http.StatusRequestEntityTooLarge || !strings.Contains(msg, "conv1.jsonl is") {
		t.Fatalf("a conversation over the ceiling answered %d %+v", code, out)
	}
}

func TestMovePrecheckNamesTheRefusalsAndChangesNothing(t *testing.T) {
	wt, _ := movePackClone(t)
	if err := os.WriteFile(filepath.Join(wt, "dirty.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	head := gitOK(t, wt, "rev-parse", "HEAD")
	d, _ := roomDaemon(t)
	card, _, err := d.st.Register(store.Observed{WireName: "c", Worktree: wt, Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	out := mvOK(t, d, "precheck", map[string]any{"id": card.ID})
	fails, _ := out["failures"].([]any)
	if len(fails) != 1 || fails[0] != "dirty: 1 files. pass --wip to commit them" || out["origin"] != "" {
		t.Fatalf("precheck %+v", out)
	}
	if out = mvOK(t, d, "precheck", map[string]any{"id": card.ID, "wip": true}); out["ok"] != true {
		t.Fatalf("precheck with wip %+v", out)
	}
	if got := gitOK(t, wt, "rev-parse", "HEAD"); got != head || gitOK(t, wt, "status", "--porcelain") == "" {
		t.Fatalf("the precheck committed: head %s, was %s", got, head)
	}
	if f, err := d.st.Frozen(card.ID); f != nil || err != nil {
		t.Fatalf("the precheck froze the card: %+v %v", f, err)
	}
	scratch, _, err := d.st.Register(store.Observed{WireName: "s", Worktree: t.TempDir(), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if out = mvOK(t, d, "precheck", map[string]any{"id": scratch.ID}); out["skipped"] != moveNoWorktree {
		t.Fatalf("precheck of a scratch card %+v", out)
	}
}
