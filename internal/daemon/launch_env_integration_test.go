//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/inputlag"
	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/store"
)

// TestHelperEnvDump is the runner in TestALaunchedRunnerDoesNotInheritTheRoomsDebugSwitches.
// It writes its own environment to the absolute path ATRIUM_TEST_ENV_DUMP names, and exits.
// It once wrote into its working directory, and a launch that started it in the package
// directory left a dump of the whole environment, card token and all, in the source tree.
func TestHelperEnvDump(t *testing.T) {
	t.Parallel()
	path := os.Getenv(envDumpVar)
	if path == "" {
		t.Skip("not the helper")
	}
	if !filepath.IsAbs(path) {
		os.Exit(3)
	}
	body := strings.Join(os.Environ(), "\n")
	if err := os.WriteFile(path+".part", []byte(body), 0o600); err != nil {
		os.Exit(4)
	}
	if err := os.Rename(path+".part", path); err != nil {
		os.Exit(5)
	}
	os.Exit(0)
}

// envDumpVar names the file TestHelperEnvDump writes its environment to.
const envDumpVar = "ATRIUM_TEST_ENV_DUMP"

// dumpEnvTo has the next TestHelperEnvDump runner write its environment into a file under dir,
// a t.TempDir, and answers that file's path. Never the source tree.
func dumpEnvTo(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "env.txt")
	t.Setenv(envDumpVar, path)
	return path
}

// The live scripts start the room with ATRIUM_DEBUG_INPUTLAG=1 for the room's
// own lag log. A runner the room launched inherited it, so its `go test` failed
// in internal/link and every atrium binary it ran logged lag. Launched for real
// through the pty path, the runner's own environment must lack every inherited
// ATRIUM_DEBUG_ switch, and still carry one its harness names.
func TestALaunchedRunnerDoesNotInheritTheRoomsDebugSwitches(t *testing.T) {
	d := testDaemon(t)
	dump := dumpEnvTo(t, t.TempDir())
	t.Setenv(inputlag.Env, "1")
	t.Setenv("ATRIUM_DEBUG_SOMETHING_ELSE", "1")
	if _, err := d.st.SaveHarness(store.Harness{
		ID: "envdump", Label: "env dump", Enabled: true, LaunchMode: store.LaunchPTY,
		Cmd: os.Args[0], Args: []string{"-test.run=^TestHelperEnvDump$"},
		Env: map[string]string{"ATRIUM_DEBUG_ASKED_FOR": "yes"},
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// The helper exits at once, so the launch may say it never settled. What
	// is checked is the environment it started with.
	_, _ = d.Launch(shared.LaunchRequest{Harness: "envdump", Cwd: dir, SpawnedBy: store.HumanLauncher})

	var raw []byte
	testwait.Eventually(t, 10*time.Second, "the runner to write its environment", func() bool {
		b, err := os.ReadFile(dump)
		raw = b
		return err == nil
	})
	seen := map[string]string{}
	for _, kv := range strings.Split(string(raw), "\n") {
		if i := strings.Index(kv, "="); i > 0 {
			seen[strings.ToUpper(kv[:i])] = kv[i+1:]
		}
	}
	for _, gone := range []string{inputlag.Env, "ATRIUM_DEBUG_SOMETHING_ELSE"} {
		if v, ok := seen[gone]; ok {
			t.Errorf("the launched runner inherited %s=%s from the room", gone, v)
		}
	}
	if seen["ATRIUM_DEBUG_ASKED_FOR"] != "yes" {
		t.Error("a debug switch the harness named itself did not reach the runner")
	}
	if seen[envDumpVar] != dump {
		t.Error("an unrelated inherited variable was dropped")
	}
}

// scripts/room-auth.ps1 stores the claude token in ~/.atrium/room-auth/env. The launch strips every inherited
// CLAUDE_CODE_ variable, so the room itself has to pass the stored one on to a runner it launches, and only to claude.
func TestALaunchedClaudeRunnerGetsTheStoredRoomAuthToken(t *testing.T) {
	d := testDaemon(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "inherited")
	dir := filepath.Join(home, ".atrium", "room-auth")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "env"), []byte("CLAUDE_CODE_OAUTH_TOKEN=probe-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bash := filepath.Join(t.TempDir(), "bash.exe")
	if err := os.WriteFile(bash, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	seenFor := func(id, cmd string) map[string]string {
		if _, err := d.st.SaveHarness(store.Harness{
			ID: id, Label: id, Enabled: true, LaunchMode: store.LaunchPTY,
			Cmd: cmd, BinPath: os.Args[0], Args: []string{"-test.run=^TestHelperEnvDump$"}, Env: map[string]string{"CLAUDE_CODE_GIT_BASH_PATH": bash},
		}); err != nil {
			t.Fatal(err)
		}
		cwd := t.TempDir()
		dump := dumpEnvTo(t, t.TempDir())
		_, _ = d.Launch(shared.LaunchRequest{Harness: id, Cwd: cwd, SpawnedBy: store.HumanLauncher})
		var raw []byte
		testwait.Eventually(t, 10*time.Second, "the runner to write its environment", func() bool {
			b, err := os.ReadFile(dump)
			raw = b
			return err == nil
		})
		seen := map[string]string{}
		for _, kv := range strings.Split(string(raw), "\n") {
			if i := strings.Index(kv, "="); i > 0 {
				seen[kv[:i]] = kv[i+1:]
			}
		}
		return seen
	}
	if got := seenFor("claude-probe", "claude")["CLAUDE_CODE_OAUTH_TOKEN"]; got != "probe-token" {
		t.Fatalf("the claude runner has CLAUDE_CODE_OAUTH_TOKEN=%q, want the stored one", got)
	}
	if got, ok := seenFor("other-probe", "other")["CLAUDE_CODE_OAUTH_TOKEN"]; ok {
		t.Fatalf("a runner that is not claude got CLAUDE_CODE_OAUTH_TOKEN=%q", got)
	}
}
