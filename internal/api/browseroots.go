package api

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// Where the directory picker may look. Bounded because a published board's requests all arrive from 127.0.0.1. The
// default is the home directory and every directory atrium was pointed at. `SettingBrowseRoots` widens it.
const SettingBrowseRoots = "browse_roots"

// SettingSharedLocation is a second file the daemon writes its address to, for callers running as another account.
// Empty means only the per-user file. See `daemon.sharedLocation`.
const SettingSharedLocation = "shared_location"

// SettingShellCommand names the shell a pane opens. Empty means the one `internal/shellpick` finds.
const SettingShellCommand = "shell_command"

// SettingLoginCommand is stored on the room it logs in, and empty means the board's default ssh line.
const SettingLoginCommand = "login_command"

// browseRootsFor is the allowed set, resolved through symlinks. A root that cannot be resolved is dropped.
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

// browseRootsShown is the resolved set for display. Cached by the unresolved list, since resolving 160 worktrees took
// 100ms. `/v1/browse` resolves fresh, because there the set is a permission.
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
		// Every directory atrium was pointed at. The picker is opened from the launch form, a source, a fixture and a
		// harness.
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
	return safepath.Same(a, b)
}

// insideARoot reports whether a path is inside any allowed root, and its resolved path. One answer for outside, missing
// and unreadable.
func insideARoot(roots []string, path string) (string, bool) {
	for _, root := range roots {
		if real, err := safepath.Contained(root, path); err == nil {
			return real, true
		}
	}
	return "", false
}

// browseRootEntries is what the picker shows when nothing is open yet: the allowed roots.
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
