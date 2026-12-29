package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGuardOnReadsTheSettingsFile(t *testing.T) {
	const reg = `{"hooks":{"PreToolUse":[{"hooks":[{"command":"/b/atrium hook --event pre-tool-all"}]}]}}`
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	t.Setenv("ATRIUM_GUARD", "")
	if guardOn(path) {
		t.Fatal("no settings file, guard on")
	}
	if err := os.WriteFile(path, []byte(reg), 0o600); err != nil {
		t.Fatal(err)
	}
	if guardOn(path) {
		t.Fatal("hook registered but ATRIUM_GUARD off, guard on")
	}
	t.Setenv("ATRIUM_GUARD", "on")
	if !guardOn(path) {
		t.Fatal("hook registered and ATRIUM_GUARD on, guard off")
	}
}
