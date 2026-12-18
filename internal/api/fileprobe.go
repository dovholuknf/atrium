package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// Which of these words are actually files.
//
// The board underlines a path in a terminal so it can be clicked open, and the
// only hard part of that is NOT UNDERLINING EVERYTHING. A terminal is full of
// things shaped like a filename and not one: `v2.1.263`, `zrok.io`, `foo.bar()`,
// `Opus 5`. Every rule that tells them apart by looking is wrong somewhere, and
// wrong here means a page of noise with underlines under half the words.
//
// So the board does not decide. It finds candidates, sends them here, and this
// answers which ones exist. The rule becomes "it is a link if it is a file",
// which is the rule anybody would have asked for.
//
// A BATCH, because the alternative is one request per word on a line and the
// board asks on hover. Bounded on both axes: the batch and each path.
//
// IT NEVER LEAVES THE CARD except for an atrium path or an `open_paths` folder. A path that
// resolves outside those is simply absent from the answer, which is the
// same thing this says about a path that is not there, so it reports no more
// about the machine than `files/list` already does.

// maxProbe is how many candidates one request may carry. A terminal line at
// any sane width cannot hold more path-shaped words than this.
const maxProbe = 64

// maxProbePath is the longest candidate worth asking about. Past this it is
// not a path somebody is going to click, it is a line of output.
const maxProbePath = 512

// probeHit is one candidate that turned out to be real.
type probeHit struct {
	// Path is the candidate exactly as the board sent it, so the answer can be
	// matched back to the token on screen without re-deriving anything.
	Path string `json:"path"`
	// Rel is where it landed inside the card, which is what every other file
	// endpoint wants and what the board shows on hover.
	Rel string `json:"rel"`
	// Dir separates "open this in the editor" from "show me this directory",
	// which are different clicks.
	Dir bool `json:"dir"`
	// Outside marks a file under an open root and not in the card, and Rel is then its absolute path.
	Outside bool `json:"outside,omitempty"`
	// Size, for the hover. Zero for a directory.
	Size int64 `json:"size,omitempty"`
}

func (s *Server) probeFiles(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if strings.TrimSpace(task.Worktree) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}

	var body struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(body.Paths) > maxProbe {
		body.Paths = body.Paths[:maxProbe]
	}

	root := filepath.FromSlash(task.Worktree)
	var once sync.Once
	var roots []string
	open := func() []string {
		once.Do(func() { roots = s.openRoots() })
		return roots
	}
	var nearOnce sync.Once
	var near []string
	nearDirs := func() []string {
		nearOnce.Do(func() { near = touchedDirs(root) })
		return near
	}
	realCard, _ := safepath.Real(root)
	var wants []string
	seen := map[string]bool{}
	for _, want := range body.Paths {
		want = strings.TrimSpace(want)
		if want == "" || len(want) > maxProbePath || seen[want] {
			continue
		}
		seen[want] = true
		wants = append(wants, want)
	}
	// Each candidate is a few filesystem calls, so a row of one path and its folders is asked at once.
	found := make([]*probeHit, len(wants))
	var wg sync.WaitGroup
	gate := make(chan struct{}, probeWorkers)
	for i, want := range wants {
		wg.Add(1)
		gate <- struct{}{}
		go func() {
			defer func() { <-gate; wg.Done() }()
			if hit, ok := probeOne(root, realCard, want, open, nearDirs); ok {
				found[i] = &hit
			}
		}()
	}
	wg.Wait()
	hits := make([]probeHit, 0, len(wants))
	held := []map[string]string{}
	for i, h := range found {
		if h != nil {
			hits = append(hits, *h)
		} else if d := heldBy(wants[i], nearDirs()); d != "" {
			held = append(held, map[string]string{"path": wants[i], "folder": d})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"found": hits, "held": held})
}

// probeWorkers is how many candidates of one request are resolved at once.
const probeWorkers = 8

// under is an already-resolved path rebuilt from an already-resolved root it sits at or below, else "".
func under(root, p string) string {
	if !safepath.Within(root, p) {
		return ""
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || !filepath.IsLocal(rel) {
		rel = strings.TrimLeft(p[min(len(p), len(filepath.Clean(root))):], `/\`)
	}
	if !filepath.IsLocal(rel) {
		return ""
	}
	return filepath.Join(root, rel)
}

// probeAlias spells a path the way this machine does. An agent in WSL or Git Bash prints `/d/work/x` for
// `D:/work/x`, and any agent prints `~/x` for the home directory. Neither means anything to the Go filesystem
// calls, and both are only ever a way of naming a place the containment check then judges as usual.
func probeAlias(want string) string {
	if want == "~" || strings.HasPrefix(want, "~/") || strings.HasPrefix(want, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, want[1:])
		}
		return want
	}
	if runtime.GOOS == "windows" && len(want) >= 3 && want[0] == '/' && want[2] == '/' &&
		(want[1]|0x20 >= 'a' && want[1]|0x20 <= 'z') {
		return strings.ToUpper(want[1:2]) + ":" + want[2:]
	}
	return want
}

// probeOne answers for a single candidate.
//
// An absolute path is allowed IF IT LANDS INSIDE THE CARD, which is the common
// case worth supporting: a runner prints the full path far more often than a
// relative one. `safepath.Contained` is what decides, and it follows symlinks
// on both sides, so a link pointing out of the worktree is refused the same as
// a `..` would be.
func probeOne(root, realCard, want string, roots func() []string, near func() []string) (probeHit, bool) {
	var full string
	var outside bool
	var err error
	resolved := false
	if filepath.IsAbs(probeAlias(want)) && realCard != "" {
		// An absolute path is resolved once and judged against the card and the open roots, which are already
		// resolved. containedOrOpen would resolve the card and every root that could hold it again.
		res, rerr := safepath.Real(probeAlias(want))
		if errors.Is(rerr, fs.ErrNotExist) {
			return probeHit{}, false
		}
		if rerr == nil {
			full, resolved = under(realCard, res), true
			if full == "" {
				outside = true
				for _, r := range roots() {
					if full = under(r, res); full != "" {
						break
					}
				}
				if full == "" {
					return probeHit{}, false
				}
			}
		}
	}
	if !resolved {
		full, outside, err = containedOrOpen(root, probeAlias(want), roots)
	}
	var fi os.FileInfo
	if err == nil {
		fi, err = os.Lstat(full)
	}
	if err != nil {
		if full, fi = elsewhere(want, roots()); fi == nil {
			if full, fi = nearby(root, want, roots, near()); fi == nil {
				return probeHit{}, false
			}
		}
		outside = true
	}
	rel, err := filepath.Rel(root, full)
	if outside {
		rel, err = full, nil
	}
	if err != nil {
		return probeHit{}, false
	}
	out := probeHit{Path: want, Rel: filepath.ToSlash(rel), Dir: fi.IsDir(), Outside: outside}
	if !fi.IsDir() {
		out.Size = fi.Size()
	}
	return out, true
}

// elsewhere finds a relative path that is not in the card under another open root, where the agent works on a
// sibling worktree. The newest match wins, and safepath.Contained keeps every one inside its root.
func elsewhere(want string, roots []string) (string, os.FileInfo) {
	if filepath.IsAbs(want) || strings.HasPrefix(want, "~") || strings.Contains(want, "..") {
		return "", nil
	}
	var best string
	var bestFi os.FileInfo
	for _, r := range roots {
		// One stat per root, so a word that is nowhere does not resolve every root's links.
		if _, err := os.Lstat(filepath.Join(r, want)); err != nil {
			continue
		}
		full, err := safepath.Contained(r, want)
		if err != nil {
			continue
		}
		fi, err := os.Lstat(full)
		if err == nil && (bestFi == nil || fi.ModTime().After(bestFi.ModTime())) {
			best, bestFi = full, fi
		}
	}
	return best, bestFi
}

// nearby finds a relative path under a folder the session touched, and only where an open root holds that folder.
func nearby(root, want string, roots func() []string, near []string) (string, os.FileInfo) {
	if filepath.IsAbs(want) || strings.HasPrefix(want, "~") {
		return "", nil
	}
	for _, d := range near {
		full, _, err := containedOrOpen(root, filepath.Join(d, want), roots)
		if err != nil {
			continue
		}
		if fi, err := os.Lstat(full); err == nil {
			return full, fi
		}
	}
	return "", nil
}
