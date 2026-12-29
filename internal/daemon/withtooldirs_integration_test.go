//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// withoutGit drops the Git for Windows dirs that withToolDirs puts first when the machine has one installed.
func withoutGit(kv, roomPath string) string {
	sep := string(os.PathListSeparator)
	for _, d := range gitForWindowsDirs(roomPath) {
		kv = strings.Replace(kv, d+sep, "", 1)
	}
	return kv
}

func TestWithToolDirsPrependsOnlyWhatTheRunnerLacks(t *testing.T) {
	roomDir, runnerDir := t.TempDir(), t.TempDir()
	fakeTool(t, roomDir, "go")
	fakeTool(t, roomDir, "node")
	fakeTool(t, runnerDir, "node")
	sep := string(os.PathListSeparator)
	got := withToolDirs([]string{"A=1", "PATH=" + runnerDir}, roomDir+sep+runnerDir)
	if withoutGit(got[1], roomDir+sep+runnerDir) != "PATH="+roomDir+sep+runnerDir {
		t.Fatalf("env = %v", got)
	}
	same := withToolDirs([]string{"PATH=" + roomDir}, roomDir)
	if withoutGit(same[0], roomDir) != "PATH="+roomDir {
		t.Fatalf("env = %v", same)
	}
}

func TestWithToolDirsPutsAnOffPathGitBashAheadOfTheWSLStub(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Git for Windows only")
	}
	pf := t.TempDir()
	bin := filepath.Join(pf, "Git", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeTool(t, bin, "bash")
	t.Setenv("ProgramFiles", pf)
	stub := t.TempDir()
	fakeTool(t, stub, "bash")
	got := withToolDirs([]string{"PATH=" + stub}, stub)
	want := "PATH=" + filepath.Join(pf, "Git", "cmd") + string(os.PathListSeparator) + bin + string(os.PathListSeparator) + stub
	if got[0] != want {
		t.Fatalf("env = %v, want %s", got, want)
	}
}

func TestWithToolDirsPutsGitForWindowsAheadOfAnEarlierGit(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Git for Windows only")
	}
	root, cyg := t.TempDir(), filepath.Join(t.TempDir(), "cygwin", "bin")
	cmd, bin := filepath.Join(root, "cmd"), filepath.Join(root, "bin")
	for _, d := range []string{cmd, bin, cyg} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fakeTool(t, cmd, "git")
	fakeTool(t, bin, "bash")
	fakeTool(t, cyg, "git")
	fakeTool(t, cyg, "bash")
	sep := string(os.PathListSeparator)
	p := cyg + sep + cmd
	got := withToolDirs([]string{"PATH=" + p}, p)
	if want := "PATH=" + cmd + sep + bin + sep + p; got[0] != want {
		t.Fatalf("env = %v, want %s", got, want)
	}
}
