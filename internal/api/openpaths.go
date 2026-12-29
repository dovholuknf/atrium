package api

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// SettingOpenPaths is the folders the board may open files from besides the card's own. One absolute directory per
// line, empty by default.
const SettingOpenPaths = "open_paths"

// normalizeOpenPaths is the setting as saved. A bare drive is `D:/`, because `d:` alone is the current folder on D
// and not the root of it, and the drive letter is upper case like the rest of a Windows path.
func normalizeOpenPaths(v string) string {
	lines := strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == '\r' || r == ';' })
	for i, p := range lines {
		p = strings.TrimSpace(p)
		if len(p) >= 2 && p[1] == ':' && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z') {
			p = strings.ToUpper(p[:1]) + p[1:]
			if rest := p[2:]; rest == "" || rest == `\` || rest == "/" {
				p = p[:2] + "/"
			}
		}
		lines[i] = p
	}
	return strings.Join(lines, "\n")
}

// openRoots is the folders the operator put in open_paths, resolved. Nothing else is open beside the asking card's
// own folder: another card's folder or checkout is reached through that card's own id.
func (s *Server) openRoots() []string {
	var raw []string
	if v, err := s.st.Setting(SettingOpenPaths); err == nil {
		for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == '\r' || r == ';' }) {
			raw = append(raw, strings.TrimSpace(p))
		}
	}
	return s.rootMemo.resolve(raw)
}

// openRootsFresh is how long a resolved root is reused. Resolving one follows every link up its path, which on a
// room with many cards cost more than the rest of a probe together.
const openRootsFresh = 20 * time.Second

type rootMemo struct {
	mu   sync.Mutex
	real map[string]memoRoot
	// calls and resolved count the asks and the roots resolved, so a test judges a probe by its work, not its time.
	calls, resolved int
}

type memoRoot struct {
	real string
	at   time.Time
}

// resolve is resolveRoots with each entry's answer, a miss too, kept for openRootsFresh.
func (m *rootMemo) resolve(raw []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	now := time.Now()
	next := make(map[string]memoRoot, len(raw))
	seen := map[string]bool{}
	var out []string
	for _, p := range raw {
		e, ok := next[p]
		if !ok {
			if e, ok = m.real[p]; !ok || now.Sub(e.at) > openRootsFresh {
				e = memoRoot{at: now}
				m.resolved++
				if r := resolveRoots([]string{p}); len(r) > 0 {
					e.real = r[0]
				}
			}
			next[p] = e
		}
		if e.real != "" && !seen[strings.ToLower(e.real)] {
			seen[strings.ToLower(e.real)] = true
			out = append(out, e.real)
		}
	}
	m.real = next
	sort.Strings(out)
	return out
}

// containedOrOpen resolves want inside the card, else, for an absolute path, inside an open root. Resolving follows
// symlinks on both sides, so a link or a `..` cannot leave a root. outside is true when the card did not hold it.
func containedOrOpen(card, want string, roots func() []string) (real string, outside bool, err error) {
	real, err = safepath.Contained(card, want)
	if err == nil || !filepath.IsAbs(want) {
		return real, false, err
	}
	resolved, werr := safepath.Real(want)
	for _, root := range roots() {
		// Resolved once here, so a root that cannot hold it is skipped without resolving every root's links again.
		rel, rerr := filepath.Rel(root, resolved)
		if werr == nil && (rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			continue
		}
		if r, rerr := safepath.Contained(root, want); rerr == nil {
			return r, true, nil
		}
	}
	return "", false, err
}

// ContainedOrOpen is containedOrOpen against this server's open roots, for the room to bound a path a card names.
func (s *Server) ContainedOrOpen(card, want string) (string, error) {
	real, _, err := containedOrOpen(card, want, s.openRoots)
	return real, err
}
