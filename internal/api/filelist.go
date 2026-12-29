package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// Listing a card's own files so one can be taken back out. Contained to the card, unlike `browse.go`.

// maxListEntries bounds one directory listing.
const maxListEntries = 500

// fileEntry is one row in the panel.
type fileEntry struct {
	Name string `json:"name"`
	// Path is the full path, in the daemon's forward-slash form, ready to hand
	// straight back as `?path=` without the caller reassembling anything.
	Path  string `json:"path"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size,omitempty"`
	Mtime string `json:"mtime,omitempty"`
}

// listFiles answers what is in one directory under a card.
func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	root, inScratch, found := s.fileRoot(r, task)
	if inScratch && !found {
		writeErr(w, http.StatusNotFound, errors.New("this card has no scratch folder"))
		return
	}
	if strings.TrimSpace(root) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}

	// No path means the card's own directory, except that the interesting
	// place is usually the one something just wrote to.
	want := strings.TrimSpace(r.URL.Query().Get("path"))
	if want == "" {
		want = root
		incoming := filepath.Join(root, filepath.FromSlash(incomingDir))
		if fi, err := os.Stat(incoming); err == nil && fi.IsDir() {
			want = incoming
		}
	}

	roots := s.openRoots
	if inScratch {
		roots = func() []string { return nil }
	}
	dir, _, err := containedOrOpen(root, want, roots)
	if err != nil {
		// One answer for outside and for missing, so this is no oracle for what is on the machine.
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	fi, err := os.Stat(dir)
	if err != nil {
		// Inside the card, so saying it is missing leaks nothing. The board asks for folders most cards do not have.
		if os.IsNotExist(err) {
			parent := ""
			if !sameDir(dir, root) {
				if up, err := safepath.Contained(root, filepath.Dir(dir)); err == nil {
					parent = filepath.ToSlash(up)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"path":      filepath.ToSlash(dir),
				"root":      filepath.ToSlash(root),
				"parent":    parent,
				"entries":   []fileEntry{},
				"truncated": false,
			})
			return
		}
		writeErr(w, http.StatusNotFound, errors.New("no such directory"))
		return
	}
	if !fi.IsDir() {
		dir = filepath.Dir(dir)
	}

	raw, err := os.ReadDir(dir)
	if err != nil {
		writeErr(w, http.StatusForbidden, errors.New("cannot read that directory"))
		return
	}

	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	type listed struct {
		e    os.DirEntry
		full string
		dir  bool
		info os.FileInfo
	}
	kept := make([]listed, 0, len(raw))
	for _, e := range raw {
		if q != "" && !strings.Contains(strings.ToLower(e.Name()), q) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		row := listed{e: e, full: full, dir: e.IsDir()}
		if e.Type()&os.ModeSymlink != 0 {
			// A link out of the card would list and then refuse every action, so it is not listed.
			if _, _, err := containedOrOpen(root, full, roots); err != nil {
				continue
			}
			if fi, err := os.Stat(full); err == nil {
				row.dir, row.info = fi.IsDir(), fi
			}
		}
		kept = append(kept, row)
	}

	// Directories first, then by name, and only then cut, so a folder is never what the cut drops. The same order
	// browse.go uses.
	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].dir != kept[j].dir {
			return kept[i].dir
		}
		return strings.ToLower(kept[i].e.Name()) < strings.ToLower(kept[j].e.Name())
	})
	total := len(kept)
	truncated := total > maxListEntries
	if truncated {
		kept = kept[:maxListEntries]
	}

	entries := make([]fileEntry, 0, len(kept))
	for _, k := range kept {
		row := fileEntry{
			Name: k.e.Name(),
			Path: filepath.ToSlash(k.full),
			Dir:  k.dir,
		}
		info := k.info
		if info == nil {
			info, _ = k.e.Info()
		}
		if info != nil {
			if !k.dir {
				row.Size = info.Size()
			}
			row.Mtime = info.ModTime().UTC().Format(time.RFC3339)
		}
		entries = append(entries, row)
	}

	// Computed here so the board never does path arithmetic.
	parent := ""
	if !sameDir(dir, root) {
		if up, err := safepath.Contained(root, filepath.Dir(dir)); err == nil {
			parent = filepath.ToSlash(up)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path":      filepath.ToSlash(dir),
		"root":      filepath.ToSlash(root),
		"parent":    parent,
		"entries":   entries,
		"truncated": truncated,
		"total":     total,
	})
}

// sameDir reports whether a listing has reached the card's own directory. Both sides are already contained, so this is
// only a comparison.
func sameDir(dir, root string) bool {
	return safepath.Same(dir, root)
}
