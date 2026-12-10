package api

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// Where the directory picker may look.
//
// A BOUND EXISTS BECAUSE THE BOARD CAN BE PUBLISHED. A share terminates on this
// machine, so every request over one presents as `127.0.0.1` and nothing can be
// decided by source address. Unbounded, `GET /v1/browse` over a share is an
// unauthenticated recursive directory listing of the whole machine. It
// enumerates rather than discloses, since nothing reads file contents through
// it, which is why this is a bound rather than an incident.
//
// Everything outside the root set is refused the same way whether or not it
// exists. The default keeps the picker useful without being the machine:
//
//   - the home directory
//   - every directory a card, fixture, source or harness already names, which
//     are directories atrium has already been pointed at
//
// `SettingBrowseRoots` widens it for anyone whose work is somewhere else. It
// is a setting rather than a flag because it is a fact about one machine's
// layout, and it is a list rather than a boolean because "off" would mean the
// old behaviour and there is no good reason to keep that reachable.
const SettingBrowseRoots = "browse_roots"

// SettingSharedLocation is a second file the daemon writes its address to, for
// callers running as another account.
//
// The per-user location file is unreadable to anybody but the account the
// daemon runs as, so a script running as the human cannot find the board and
// ends up with somebody's profile path hardcoded in it. Naming a directory
// both accounts can reach fixes that. `%WORKTREE_ROOT%\atrium\daemon.json` is
// the obvious one, since a caller launching against a worktree already has it.
//
// Empty means only the per-user file is written, which is right for a machine
// where the daemon and its callers are the same person.
//
// It lives in this package rather than beside `whereami.go` because the
// settings endpoint is here and the daemon already imports this. See
// `daemon.sharedLocation`, which reads it.
const SettingSharedLocation = "shared_location"

// SettingShellCommand names the shell a pane opens, and empty means the one
// `internal/shellpick` finds.
//
// HERE FOR THE SAME REASON `SettingSharedLocation` is: the settings endpoint
// is in this package and the daemon already imports it. It lived in
// `daemon/shell.go` beside the code that reads it, which is the tidier place
// and is why it never reached the settings surface. It was documented,
// carried by the config export, and settable only by editing the database.
//
// That mattered more than an ordinary gap, because this setting was the
// WORKAROUND for a shell that always came up as cmd. The escape hatch was
// unreachable by exactly the person who needed it.
const SettingShellCommand = "shell_command"

// SettingLoginCommand is stored on the room it logs in, and empty means the board's default ssh line.
const SettingLoginCommand = "login_command"

// browseRootsFor is the allowed set, resolved.
//
// Resolved rather than compared as text, because the whole point of the check
// below is that a symlink is not a string. A root that cannot be resolved is
// dropped: a configured path that does not exist is not a permission to
// anything.
func (s *Server) browseRootsFor() []string {
	return resolveRoots(s.browseRootsRaw())
}

// rootsShown is one resolved set and what it was resolved from.
type rootsShown struct {
	rootsKey string
	rootsAt  time.Time
	roots    []string
}

// How long the settings answer may show a resolved set before resolving again.
const rootsShownFor = 30 * time.Second

// browseRootsShown is the resolved set for DISPLAY, in the settings answer.
//
// Resolving is one `EvalSymlinks` per root, and by default there is a root per
// worktree, so a machine with 160 of them spent over 100ms of every settings
// read on a list only the settings dialog shows. The unresolved list is cheap,
// so it is built each time and is the key: a new card, fixture or saved root
// shows at once. Only a symlink moved under an existing root waits out the
// window. `/v1/browse` never reads this and resolves fresh, because there the
// set is a permission.
func (s *Server) browseRootsShown() []string {
	raw := s.browseRootsRaw()
	key := strings.Join(raw, "\n")
	s.rootsMu.Lock()
	defer s.rootsMu.Unlock()
	if s.roots != nil && s.rootsKey == key && time.Since(s.rootsAt) < rootsShownFor {
		return s.roots
	}
	s.rootsShown = rootsShown{rootsKey: key, rootsAt: time.Now(), roots: resolveRoots(raw)}
	return s.roots
}

// browseRootsRaw is the allowed set as configured, before any resolving.
func (s *Server) browseRootsRaw() []string {
	var raw []string

	if v, err := s.st.Setting(SettingBrowseRoots); err == nil && strings.TrimSpace(v) != "" {
		// Newlines or semicolons. Not the platform's list separator: that is
		// `;` on Windows and `:` on Unix, and `:` is in every Windows path.
		for _, p := range strings.FieldsFunc(v, func(r rune) bool {
			return r == '\n' || r == '\r' || r == ';'
		}) {
			raw = append(raw, strings.TrimSpace(p))
		}
	}

	if len(raw) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			raw = append(raw, home)
		}
		// EVERY DIRECTORY ATRIUM HAS ALREADY BEEN POINTED AT, and that is four
		// kinds of row rather than one.
		//
		// The picker is opened from four fields: the launch form, a source, a
		// fixture and a harness. Taking only task worktrees looked right and
		// broke three of the four: a fixture whose directory is outside home
		// could not browse to its own directory, and the board's `browseTo`
		// catches the refusal and silently drops back to the root list, so it
		// reads as the picker forgetting where it was.
		if tasks, err := s.st.List(); err == nil {
			for _, t := range tasks {
				raw = append(raw, filepath.FromSlash(t.Worktree))
			}
		}
		if fixtures, err := s.st.Fixtures(); err == nil {
			for _, f := range fixtures {
				raw = append(raw, filepath.FromSlash(f.Cwd))
			}
		}
		if sources, err := s.st.Sources(); err == nil {
			for _, src := range sources {
				raw = append(raw, filepath.FromSlash(src.Cwd))
			}
		}
		if harnesses, err := s.st.Harnesses(); err == nil {
			for _, h := range harnesses {
				raw = append(raw, filepath.FromSlash(h.Cwd))
			}
		}
	}
	return raw
}

// resolveRoots makes each root absolute and resolved, and drops the ones that
// do not resolve and the repeats.
func resolveRoots(raw []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range raw {
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil || !filepath.IsAbs(filepath.FromSlash(p)) {
			continue
		}
		// `Contained(p, p)` is the cheapest way to get the resolved form
		// through the same code path everything else is checked with.
		real, err := safepath.Contained(abs, abs)
		if err != nil || seen[strings.ToLower(real)] {
			continue
		}
		seen[strings.ToLower(real)] = true
		out = append(out, real)
	}
	sort.Strings(out)
	return out
}

// errOutsideRoots is the one refusal this endpoint gives. It names the setting,
// because "not allowed" with no way to change it reads as a bug.
var errOutsideRoots = browseErr("that directory is outside the places atrium may browse. " +
	"it lists your home directory and every directory a card already uses. " +
	"add others under settings, this machine, browse roots")

type browseErr string

func (e browseErr) Error() string { return string(e) }

// eqPath compares two paths the way the platform does.
func eqPath(a, b string) bool {
	if filepath.Separator == '\\' {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// insideARoot reports whether a path is inside any allowed root, and returns
// the resolved path when it is.
//
// One answer for outside, missing and unreadable, which is the same posture
// every other path endpoint here takes: a refusal that distinguishes them is an
// oracle for what is on the machine.
func insideARoot(roots []string, path string) (string, bool) {
	for _, root := range roots {
		if real, err := safepath.Contained(root, path); err == nil {
			return real, true
		}
	}
	return "", false
}

// browseRootEntries is what the picker shows when nothing is open yet.
//
// The allowed roots themselves, rather than the machine's drives. On a machine
// where the roots are the home directory and three worktrees, that is a better
// starting list than `C: D:` anyway: it is where the work is.
func browseRootEntries(roots []string) []browseEntry {
	out := make([]browseEntry, 0, len(roots))
	for _, r := range roots {
		name := filepath.Base(r)
		if name == "" || name == string(filepath.Separator) {
			name = r
		}
		repo := false
		if _, err := os.Stat(filepath.Join(r, ".git")); err == nil {
			repo = true
		}
		out = append(out, browseEntry{
			Name: name, Path: filepath.ToSlash(r), Repo: repo,
		})
	}
	return out
}
