package claudeconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsIssues(t *testing.T) {
	cases := []struct {
		name, json, want string
	}{
		{"fine", `{"statusLine":{"type":"command","command":"/a/atrium statusline"},"autoCompactWindow":253000}`, ""},
		{"off", `{"statusLine":{"command":"/a/atrium.exe statusline"},"autoCompactEnabled":false}`, ""},
		{"window unset", `{"statusLine":{"command":"/a/atrium statusline"}}`, `"autoCompactWindow": 253000`},
		{"window too low", `{"statusLine":{"command":"/a/atrium statusline"},"autoCompactWindow":230000}`, `"autoCompactWindow": 253000`},
		{"window too high", `{"statusLine":{"command":"/a/atrium statusline"},"autoCompactWindow":400000}`, "never shows"},
		{"top of range", `{"statusLine":{"command":"/a/atrium statusline"},"autoCompactWindow":266000}`, ""},
		{"wrong status line", `{"statusLine":{"command":"bash ~/s.sh"},"autoCompactWindow":253000}`, "not atrium statusline"},
	}
	for _, c := range cases {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(c.json), 0o644); err != nil {
			t.Fatal(err)
		}
		got := strings.Join(SettingsIssues(home, 200, 33), "; ")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := SettingsIssues(t.TempDir(), 0, 33); len(got) != 0 {
		t.Errorf("no limit: %v", got)
	}
}
