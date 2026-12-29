package claudeconf

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/atomicfile"
)

// StatusLineIssues is what is wrong with the status line under home, empty when it is fine. exe is this room's atrium.
// A status line that is not `atrium statusline` is accepted as it is: whatever it is, only whether it posts usage
// matters, and the caller checks that. One that runs an atrium that is not there is reported.
func StatusLineIssues(home, exe string) []string {
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		return []string{"no status line: claude settings.json has none"}
	}
	var doc struct {
		StatusLine struct {
			Command string `json:"command"`
		} `json:"statusLine"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	f := commandWords(doc.StatusLine.Command)
	if len(f) == 0 {
		return []string{"no status line: claude settings.json has none"}
	}
	prog := strings.ToLower(filepath.Base(filepath.ToSlash(f[0])))
	if len(f) < 2 || f[1] != "statusline" || strings.TrimSuffix(prog, ".exe") != "atrium" {
		return nil
	}
	if _, err := os.Stat(f[0]); err != nil && !strings.EqualFold(filepath.ToSlash(f[0]), filepath.ToSlash(exe)) {
		return []string{"status line runs " + f[0] + ", which is not there"}
	}
	return nil
}

// commandWords splits a command line on spaces, keeping a double-quoted word whole and taking its quotes off.
func commandWords(cmd string) []string {
	var out []string
	var cur strings.Builder
	quoted, any := false, false
	for _, r := range cmd {
		switch {
		case r == '"':
			quoted, any = !quoted, true
		case r == ' ' && !quoted:
			if any {
				out = append(out, cur.String())
				cur.Reset()
				any = false
			}
		default:
			cur.WriteRune(r)
			any = true
		}
	}
	if any {
		out = append(out, cur.String())
	}
	return out
}

// InstallStatusLine sets statusLine in the settings.json under home to `<exe> statusline` and touches no other key. An
// existing file is copied to settings.json.statusline-<stamp>.bak first, and one that is not JSON is left alone. It
// returns the backup's path, empty when the file was new.
func InstallStatusLine(home, exe string) (string, error) {
	return installStatusLineAt(filepath.Join(home, ".claude", "settings.json"), exe)
}

// InstallStatusLineIfNone is InstallStatusLine for claude's settings.json as claude reads it, which honors
// CLAUDE_CONFIG_DIR, and only when that file has no status line of the operator's. It says whether it wrote one.
func InstallStatusLineIfNone(exe string) (backup string, installed bool, err error) {
	path, err := UserSettingsPath()
	if err != nil || statusLineSet(path) {
		return "", false, err
	}
	backup, err = installStatusLineAt(path, exe)
	return backup, err == nil, err
}

// statusLineSet is whether the settings file at path already names a status line. A file that is not JSON counts as
// set, because nothing is written over a file that cannot be read back.
func statusLineSet(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var doc struct {
		StatusLine struct {
			Command string `json:"command"`
		} `json:"statusLine"`
	}
	return json.Unmarshal(raw, &doc) != nil || strings.TrimSpace(doc.StatusLine.Command) != ""
}

func installStatusLineAt(path, exe string) (string, error) {
	doc := map[string]json.RawMessage{}
	backup := ""
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if json.Unmarshal(raw, &doc) != nil {
			return "", errors.New(path + " is not JSON, so it was left as it is")
		}
		backup = path + ".statusline-" + time.Now().Format("20060102-150405") + ".bak"
		if err := os.WriteFile(backup, raw, 0o600); err != nil {
			return "", err
		}
	case !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	cmd := filepath.ToSlash(exe) + " statusline"
	if strings.Contains(exe, " ") {
		cmd = `"` + filepath.ToSlash(exe) + `" statusline`
	}
	doc["statusLine"], _ = json.Marshal(map[string]string{"type": "command", "command": cmd})
	out, err := marshalInOrder(raw, doc)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	// Through a symlink, not over it: settings.json is often a link into a dotfiles repo the rename would detach.
	target := path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		target = real
	}
	return backup, atomicfile.Write(target, out, keptMode(target, 0o644))
}
