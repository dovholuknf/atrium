package claudeconf

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/rolebin"
)

// Which binary goes into settings.json: the running daemon's, not os.Executable(). Outside the daemon that is whatever
// build somebody typed, and every hook would then point away from the daemon.
//
// Resolution, in order:
//
//  1. `ATRIUM_HOOK_EXE`.
//  2. The running daemon's own path, from ATRIUM_LOCATION's file or the default location file.
//  3. The caller's own path, when there is no daemon to ask.
//
// Never an error: no daemon running is normal during setup.

// HookExeEnv names the override.
const HookExeEnv = "ATRIUM_HOOK_EXE"

// HookExe is the path to write into a settings file, and to compare a registered command against. fallback is what to
// use when no daemon is known. Empty means this process's own executable.
func HookExe(fallback string) string { return hookExeWith(locationPath, fallback) }

// locationPath is the room this caller belongs to: ATRIUM_LOCATION, which a room gives every session it starts, else
// the default.
func locationPath() (string, error) {
	if p := strings.TrimSpace(os.Getenv("ATRIUM_LOCATION")); p != "" {
		return p, nil
	}
	return defaultLocationPath()
}

// hookExeWith is HookExe with the daemon found by `locate`.
func hookExeWith(locate func() (string, error), fallback string) string {
	if v := strings.TrimSpace(os.Getenv(HookExeEnv)); v != "" {
		return normalizeExe(v)
	}
	if exe := runningDaemonExe(locate); exe != "" {
		return exe
	}
	if strings.TrimSpace(fallback) != "" {
		return normalizeExe(fallback)
	}
	self := rolebin.Installed()
	if self == "" {
		return ""
	}
	return normalizeExe(self)
}

// runningDaemonExe reads the location file and returns the daemon's binary.
//
// Empty for every failure, which covers the two ordinary cases: no daemon has
// run on this machine, and a daemon older than this field wrote the file.
func runningDaemonExe(locate func() (string, error)) string {
	path, err := locate()
	if err != nil || path == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var loc struct {
		Exe string `json:"exe"`
	}
	if err := json.Unmarshal(raw, &loc); err != nil {
		return ""
	}
	if strings.TrimSpace(loc.Exe) == "" {
		return ""
	}
	// A hook naming a missing binary fails silently, so fall through to the caller's own path.
	if _, err := os.Stat(filepath.FromSlash(loc.Exe)); err != nil {
		return ""
	}
	return normalizeExe(loc.Exe)
}

// normalizeExe resolves symlinks, so a hook keeps working when a shim moves, and uses forward slashes, which need no
// escape in JSON.
func normalizeExe(p string) string {
	p = filepath.FromSlash(strings.TrimSpace(p))
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return filepath.ToSlash(p)
}

// LocationPathForTest exposes defaultLocationPath, so a test can assert that it agrees with the daemon's LocationPath.
// The path is duplicated here because internal/daemon imports this package.
func LocationPathForTest() (string, error) { return defaultLocationPath() }

func defaultLocationPath() (string, error) {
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
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "atrium", "daemon.json"), nil
}
