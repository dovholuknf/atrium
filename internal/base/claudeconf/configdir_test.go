package claudeconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigDirHonorsTheVariable(t *testing.T) {
	want := filepath.Join(t.TempDir(), "cfg")
	t.Setenv("CLAUDE_CONFIG_DIR", want)
	got, err := ConfigDir()
	if err != nil || got != want {
		t.Fatalf("ConfigDir = %q, %v; want %q", got, err, want)
	}
	p, err := UserSettingsPath()
	if err != nil || p != filepath.Join(want, "settings.json") {
		t.Fatalf("UserSettingsPath = %q, %v", p, err)
	}
	if paths := SettingsPaths(""); len(paths) != 1 || paths[0] != p {
		t.Fatalf("SettingsPaths = %v", paths)
	}
}

func TestConfigDirDefaultsToHomeDotClaude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	h, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ConfigDir()
	if err != nil || got != filepath.Join(h, ".claude") {
		t.Fatalf("ConfigDir = %q, %v", got, err)
	}
}

func TestStatusLineIsSetOnlyWhenTheConfigDirHasNone(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if _, done, err := InstallStatusLineIfNone("C:/a/atrium.exe"); err != nil || !done {
		t.Fatalf("no status line: done %v, err %v", done, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if !strings.Contains(string(raw), "C:/a/atrium.exe statusline") {
		t.Fatalf("settings.json = %s", raw)
	}
	own := `{"statusLine":{"type":"command","command":"mine.sh"}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, done, err := InstallStatusLineIfNone("C:/a/atrium.exe"); err != nil || done {
		t.Fatalf("an existing status line: done %v, err %v", done, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "settings.json")); string(raw) != own {
		t.Fatalf("the operator's own status line was replaced: %s", raw)
	}
}
