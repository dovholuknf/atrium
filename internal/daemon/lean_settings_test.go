package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadUserSettingsMissingIsNothing(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	b, err := readUserSettings()
	if err != nil || b != nil {
		t.Fatalf("missing file = %q, %v, want nothing", b, err)
	}
}

func TestReadUserSettingsUnreadableIsRefused(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	p := filepath.Join(dir, "settings.json")
	if err := os.Mkdir(p, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := readUserSettings()
	if err == nil || !strings.Contains(err.Error(), p) {
		t.Fatalf("unreadable file error = %v, want one naming %s", err, p)
	}
}
