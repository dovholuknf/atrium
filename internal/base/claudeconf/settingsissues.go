package claudeconf

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SettingsIssues is what in the settings.json under home keeps atrium's context handoff from working, with the key and
// value that fix it. limitK is the room's context limit and reserveK is how far below its window claude compacts, both in
// thousands of tokens. A missing status line is StatusLineIssues' to say, and a file that is not JSON says nothing.
func SettingsIssues(home string, limitK, reserveK int) []string {
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		raw = []byte("{}")
	}
	var doc struct {
		StatusLine struct {
			Command string `json:"command"`
		} `json:"statusLine"`
		Window  *float64 `json:"autoCompactWindow"`
		Enabled *bool    `json:"autoCompactEnabled"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	var out []string
	if f := commandWords(doc.StatusLine.Command); len(f) > 0 &&
		(len(f) < 2 || f[1] != "statusline" || strings.TrimSuffix(strings.ToLower(filepath.Base(filepath.ToSlash(f[0]))), ".exe") != "atrium") {
		out = append(out, fmt.Sprintf(`statusLine.command runs %q, not atrium statusline, so this room gets no context percent. set statusLine to {"type": "command", "command": "<atrium> statusline"}`, doc.StatusLine.Command))
	}
	if limitK <= 0 || (doc.Enabled != nil && !*doc.Enabled) {
		return out
	}
	want := limitK*11/10 + reserveK
	switch {
	case doc.Window == nil || *doc.Window < 1000:
		out = append(out, fmt.Sprintf("autoCompactWindow is not set, so claude compacts near its own default, under the %dk context limit. set \"autoCompactWindow\": %d", limitK, want*1000))
	case int(*doc.Window/1000) <= limitK+reserveK:
		out = append(out, fmt.Sprintf("autoCompactWindow is %d, so claude compacts at %dk, under the %dk context limit. set \"autoCompactWindow\": %d",
			int(*doc.Window), int(*doc.Window/1000)-reserveK, limitK, want*1000))
	case *doc.Window*3/4 > float64(limitK*1000):
		out = append(out, fmt.Sprintf("autoCompactWindow is %d, so the status line's yellow at 75%% comes after the %dk context limit and never shows. set \"autoCompactWindow\": %d",
			int(*doc.Window), limitK, want*1000))
	}
	return out
}
