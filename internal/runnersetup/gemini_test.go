package runnersetup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

func TestForMatchesOnTheCommandLeaf(t *testing.T) {
	for cmd, want := range map[string]*Adapter{
		"gemini": Gemini, `C:\Users\x\AppData\Roaming\npm\gemini.cmd`: Gemini, "claude": Claude,
		"codex": Codex, "ollama": nil,
	} {
		if got := For(&store.Harness{Cmd: cmd}); got != want {
			t.Errorf("For(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestWorkspaceRootsSkipsDisabledAndWorktreesOff(t *testing.T) {
	got := WorkspaceRoots([]*store.Provider{
		{Root: "D:/git/github", Enabled: true, Worktrees: true, WorktreeRoot: "D:/worktrees"},
		{Root: "E:/off", Enabled: false},
		{Root: "F:/src", Enabled: true, WorktreeRoot: "F:/ignored"},
	})
	want := []string{"D:/git/github", "D:/worktrees", "F:/src"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPiLaunchWritesItsExtensionOnceAndKeepsItCurrent(t *testing.T) {
	home := t.TempDir()
	env := Env{Home: home}
	if got := For(&store.Harness{Cmd: "pi"}); got != Pi {
		t.Fatalf("For(pi) = %v", got)
	}
	note, err := piLaunch(env, home)
	if err != nil || note == "" {
		t.Fatalf("first launch: note %q, err %v", note, err)
	}
	p := piExtensionPath(env)
	if note, err := piLaunch(env, home); err != nil || note != "" {
		t.Fatalf("second launch rewrote it: note %q, err %v", note, err)
	}
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if note, _ := piLaunch(env, home); note == "" {
		t.Fatal("a stale extension was left")
	}
	env.Getenv = func(k string) string { return map[string]string{"PI_CODING_AGENT_DIR": home + "/agent"}[k] }
	if got := piExtensionPath(env); !strings.HasPrefix(got, filepath.ToSlash(home)+"/agent") && !strings.HasPrefix(got, home+string(filepath.Separator)+"agent") {
		t.Fatalf("PI_CODING_AGENT_DIR ignored: %s", got)
	}
}
