package runnersetup

import (
	"os"
	"path/filepath"
	"strings"
)

// RoomAuthEnv reads the NAME=value lines scripts/room-auth.ps1 stores in ~/.atrium/room-auth/env, owner only, for
// the account the room runs as. It is read at each launch, so a start route cannot miss it and the launch strip of
// CLAUDE_CODE_ variables (see InheritedTaint) cannot drop it. Only the names a runner signs in with are returned.
func RoomAuthEnv(home string) map[string]string {
	raw, err := os.ReadFile(filepath.Join(home, ".atrium", "room-auth", "env"))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && v != "" && (k == "CLAUDE_CODE_OAUTH_TOKEN" || k == "GEMINI_API_KEY") {
			out[k] = v
		}
	}
	return out
}

const claudeTokenName = "CLAUDE_CODE_OAUTH_TOKEN"

// SetRoomAuthToken stores the claude sign-in token in the room-auth env file, or removes its line when token is
// empty. Every other line stays as it was. The file is replaced by a rename, so a reader never sees half of it.
func SetRoomAuthToken(home, token string) error {
	dir := filepath.Join(home, ".atrium", "room-auth")
	path := filepath.Join(dir, "env")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, _ := os.ReadFile(path)
	var keep []string
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r", ""), "\n") {
		if k, _, _ := strings.Cut(line, "="); line != "" && k != claudeTokenName {
			keep = append(keep, line)
		}
	}
	if token != "" {
		keep = append(keep, claudeTokenName+"="+token)
	}
	if len(keep) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	tmp, err := os.CreateTemp(dir, "env.*.new")
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(strings.Join(keep, "\n") + "\n")
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o600)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
