// Package addrfile finds the daemon: the address file it writes and the paths it is written to. It imports nothing of
// atrium so the statusline and the hooks can read it.
package addrfile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The file that says where the daemon is, for hooks, CLI calls and MCP tools.
//
// A daemon killed outright leaves a stale file behind. That is safe: the connection is refused at once, and every hook
// already handles an unreachable daemon.

// Location is what a caller needs to reach a running daemon.
type Location struct {
	// Agent is the listener hooks and runners post to.
	Agent string `json:"agent"`
	// Board is the human side, for anything printing a link.
	Board string `json:"board"`
	// AgentListen and BoardListen are the addresses this daemon bound, as given (`127.0.0.1:7778`, `0.0.0.0:7778`).
	// Agent and Board are where to reach it and lose the host, so a restart cannot rebuild its bind from them.
	AgentListen string `json:"agent_listen,omitempty"`
	BoardListen string `json:"board_listen,omitempty"`
	// Room is set when this process is a room (`atrium room`) and empty for a
	// plain `atrium daemon`. A restart reads it to come back as the same mode.
	Room string `json:"room,omitempty"`
	// RoomDir is the room's --dir, so a room started outside the default
	// directory restarts in the same one.
	RoomDir string `json:"room_dir,omitempty"`
	// Service is set when the SCM runs this room, so a restart goes through the SCM and never a detached respawn.
	Service bool `json:"service,omitempty"`
	PID     int  `json:"pid"`
	// Since dates the file, so a stale one can be recognized by a human
	// reading it even though nothing acts on it.
	Since string `json:"since"`
	// DB is which database this daemon opened. Two daemons on one machine is
	// a mistake worth being able to see.
	DB string `json:"db"`
	// Exe is the binary this daemon is running. A hook must name it to count as wired. Read by
	// internal/base/claudeconf/whichexe.go.
	Exe string `json:"exe,omitempty"`
	// HubDialToken lets a command of this user use the room's hub door. Never in the shared file.
	HubDialToken string `json:"hubdial_token,omitempty"`
}

// LocationPath is the per-user file for local runtime state.
//
// It must not roam: a localhost port synced to another machine points a hook at the wrong place. So Windows uses
// os.UserCacheDir (`%LocalAppData%`) and not os.UserConfigDir. Linux uses XDG_RUNTIME_DIR, which is emptied when the
// session ends, and falls back to the state directory.
func LocationPath() (string, error) {
	// ATRIUM_LOCATION names the file outright, so a second atrium on one machine does not take the first one's hooks.
	// Runners inherit the variable, so their hooks report to the room that started them. See
	// docs/ui/preview-design.md.
	if p := strings.TrimSpace(os.Getenv("ATRIUM_LOCATION")); p != "" {
		return p, nil
	}
	return DefaultLocationPath()
}

// DefaultLocationPath is the machine's one place for the address file, the
// answer `LocationPath` gives when `ATRIUM_LOCATION` names nothing. A room that
// is the machine's only daemon records itself here, so a hook in a session
// atrium did not start finds it without being told.
func DefaultLocationPath() (string, error) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
			return filepath.Join(d, "atrium", "daemon.json"), nil
		}
		if d := os.Getenv("XDG_STATE_HOME"); d != "" {
			return filepath.Join(d, "atrium", "daemon.json"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "state", "atrium", "daemon.json"), nil
	}
	// Windows: %LocalAppData%. macOS: ~/Library/Caches. Both local to the
	// machine, which is the requirement.
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "atrium", "daemon.json"), nil
}

// SharedLocationPath is the second place the address is written, for callers running as another account, which cannot
// read the daemon's per-user file.
//
// It sits under `%WORKTREE_ROOT%`, which those accounts already share. When that is unset, no shared file is written.
// ATRIUM_SHARED_LOCATION names the file outright.
func SharedLocationPath() string {
	if p := strings.TrimSpace(os.Getenv("ATRIUM_SHARED_LOCATION")); p != "" {
		// `-` means none, so a second atrium does not publish itself as the machine's. Unsetting the variable falls
		// back to `%WORKTREE_ROOT%`, where the first atrium wrote.
		if p == "-" {
			return ""
		}
		return p
	}
	root := strings.TrimSpace(os.Getenv("WORKTREE_ROOT"))
	if root == "" {
		return ""
	}
	return filepath.Join(root, "atrium", "daemon.json")
}

// ReadLocation finds a running daemon: the per-user file first, then the shared one, which may be another person's
// daemon.
//
// Every failure is an absent Location and not an error, because a hook must work when atrium is not running.
func ReadLocation() (Location, bool) {
	tries := make([]string, 0, 2)
	if p, err := LocationPath(); err == nil {
		tries = append(tries, p)
	}
	if p := SharedLocationPath(); p != "" {
		tries = append(tries, p)
	}
	for _, p := range tries {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var loc Location
		if err := json.Unmarshal(raw, &loc); err != nil {
			continue
		}
		if strings.TrimSpace(loc.Agent) == "" && strings.TrimSpace(loc.Board) == "" {
			continue
		}
		return loc, true
	}
	return Location{}, false
}
