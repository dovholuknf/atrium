package runnersetup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRoomAuthEnvReadsOnlySignInNamesAndTheCheckCountsIt(t *testing.T) {
	home := t.TempDir()
	if RoomAuthEnv(home) != nil {
		t.Fatal("no file should read as nothing")
	}
	dir := filepath.Join(home, ".atrium", "room-auth")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "env"), []byte("CLAUDE_CODE_OAUTH_TOKEN=probe\r\nOTHER=x\nGEMINI_API_KEY=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := RoomAuthEnv(home)
	if len(got) != 1 || got["CLAUDE_CODE_OAUTH_TOKEN"] != "probe" {
		t.Fatalf("got %v", got)
	}
	env := Env{Home: home, Getenv: func(string) string { return "" }, GOOS: "windows"}
	if r := claudeAuthCheck(env); r.State != OK {
		t.Fatalf("a token in the file is a sign-in the launch passes on, got %+v", r)
	}
}
