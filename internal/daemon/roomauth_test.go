package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

func TestRoomAuthEnvReachesOnlyItsRunnerAndNeverOverridesTheHarness(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".atrium", "room-auth")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "env"), []byte("CLAUDE_CODE_OAUTH_TOKEN=probe\r\nGEMINI_API_KEY=gk\nOTHER=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{}
	launch := func(cmd string, own map[string]string) map[string]string {
		atrium := map[string]string{}
		d.roomAuthEnv(&store.Harness{Cmd: cmd}, own, atrium)
		return atrium
	}
	if got := launch("claude", nil); got["CLAUDE_CODE_OAUTH_TOKEN"] != "probe" || len(got) != 1 {
		t.Fatalf("claude launch got %v", got)
	}
	if got := launch(`C:\x\claude.EXE`, nil); got["CLAUDE_CODE_OAUTH_TOKEN"] != "probe" {
		t.Fatalf("a full claude path got %v", got)
	}
	if got := launch("gemini", nil); got["GEMINI_API_KEY"] != "gk" || len(got) != 1 {
		t.Fatalf("gemini launch got %v", got)
	}
	if got := launch("codex", nil); len(got) != 0 {
		t.Fatalf("codex launch got %v", got)
	}
	if got := launch("claude", map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "row"}); len(got) != 0 {
		t.Fatalf("the harness's own value was overridden: %v", got)
	}
	env := childEnvFrom([]string{"CLAUDE_CODE_OAUTH_TOKEN=inherited"}, nil, launch("claude", nil))
	if len(env) != 1 || env[0] != "CLAUDE_CODE_OAUTH_TOKEN=probe" {
		t.Fatalf("the child env is %v", env)
	}
}
