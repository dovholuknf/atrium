package daemon

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFindToolOrAltAcceptsAnyCompilerName(t *testing.T) {
	dir := t.TempDir()
	fakeTool(t, dir, "clang")
	if findToolOrAlt("cc", dir) == "" || findToolOrAlt("gcc", dir) == "" || findToolOrAlt("c++", dir) != "" {
		t.Fatal("alternates not honoured")
	}
}

func TestToolsLineNamesTheCompilerAndItsEnv(t *testing.T) {
	dir := t.TempDir()
	fakeTool(t, dir, "gcc")
	fakeTool(t, dir, "g++")
	got := toolsLine(dir)
	cc := filepath.ToSlash(filepath.Join(dir, "gcc"))
	for _, want := range []string{"cc=" + cc, "c++=", "CC=" + cc, "CXX=", "CGO_ENABLED=1", "yours to install", "never report it as a blocker"} {
		if !strings.Contains(got, want) {
			t.Fatalf("toolsLine lacks %q: %s", want, got)
		}
	}
}

func TestWithToolDirsHandsOverCCButNotOverAnOperatorsOwn(t *testing.T) {
	dir := t.TempDir()
	fakeTool(t, dir, "gcc")
	got := strings.Join(withToolDirs([]string{"PATH=x"}, dir), "\n")
	if !strings.Contains(got, "CC=") || !strings.Contains(got, "CGO_ENABLED=1") {
		t.Fatalf("env = %s", got)
	}
	got = strings.Join(withToolDirs([]string{"PATH=x", "CC=mine"}, dir), "\n")
	if strings.Count(got, "CC=") != 1 {
		t.Fatalf("env = %s", got)
	}
}

func TestToolsLineSaysToInstallOnThePathNotAToolsJSON(t *testing.T) {
	dir := t.TempDir()
	fakeTool(t, dir, "go")
	got := toolsLine(dir)
	if strings.Contains(got, "tools.json") || !strings.Contains(got, "put it in a folder on the room's PATH") {
		t.Fatalf("toolsLine = %s", got)
	}
}

func TestPathRecordFirstPutsTheRecordInFrontOnce(t *testing.T) {
	if got := pathRecordFirst("\r\n", `C:\Windows;C:\bin`); got != `C:\Windows;C:\bin` {
		t.Fatalf("an empty record changed PATH: %s", got)
	}
	record := `C:\tools\go\bin` + "\r\n\r\n  " + `C:\tools\node` + "  \r\n"
	got := pathRecordFirst(record, `C:\Windows;c:\TOOLS\node;C:\bin`)
	if want := `C:\tools\go\bin;C:\tools\node;C:\Windows;C:\bin`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if again := pathRecordFirst(record, got); again != got {
		t.Fatalf("a second start grew PATH: %s", again)
	}
}
