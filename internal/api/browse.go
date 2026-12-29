package api

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Picking a directory to launch a runner in. The daemon lists it, because the browser's own picker reads the browser's
// machine.

// browseEntry is one directory.
type browseEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Repo marks a directory holding a .git, so a list of thirty folders shows
	// which few are checkouts.
	Repo bool `json:"repo"`
}

// browse lists the directories inside a path. Directories only: the launch form
// asks where to run, and a file is not an answer to that.
func (s *Server) browse(w http.ResponseWriter, r *http.Request) {
	roots := s.browseRootsFor()
	refuse := func(err error) {
		// Quiet is for typing: a refusal is an empty listing, one answer for outside, missing and unreadable alike.
		if r.URL.Query().Get("quiet") != "" {
			writeJSON(w, http.StatusOK, map[string]any{"path": "", "parent": "", "entries": []browseEntry{}})
			return
		}
		writeErr(w, http.StatusForbidden, err)
	}

	raw := r.URL.Query().Get("path")
	if strings.TrimSpace(raw) == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"path": "", "parent": "", "entries": browseRootEntries(roots), "roots": true,
		})
		return
	}

	// Contained, not only cleaned: `filepath.Clean` knows nothing about symlinks.
	dir, ok := insideARoot(roots, filepath.Clean(raw))
	if !ok {
		// The same answer for outside, missing and unreadable, so this is no oracle for what is on the machine.
		refuse(errOutsideRoots)
		return
	}

	info, err := os.Stat(dir)
	if err != nil {
		refuse(errOutsideRoots)
		return
	}
	if !info.IsDir() {
		// Checked again: stepping up from a root's own child must not step outside it.
		up, ok := insideARoot(roots, filepath.Dir(dir))
		if !ok {
			refuse(errOutsideRoots)
			return
		}
		dir = up
	}

	listing, err := os.ReadDir(dir)
	if err != nil {
		refuse(err)
		return
	}

	entries := make([]browseEntry, 0, len(listing))
	for _, e := range listing {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		// A checkout is found by its .git, not by browsing into it.
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.ToSlash(filepath.Join(dir, name))
		repo := false
		if _, err := os.Stat(filepath.Join(dir, name, ".git")); err == nil {
			repo = true
		}
		entries = append(entries, browseEntry{Name: name, Path: full, Repo: repo})
	}
	// Checkouts first, then alphabetical.
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Repo != entries[j].Repo {
			return entries[i].Repo
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	// At the top of a root, `up` is the root list, not the filesystem's parent.
	parent := ""
	if p := filepath.Dir(dir); !eqPath(p, dir) {
		if real, ok := insideARoot(roots, p); ok {
			parent = filepath.ToSlash(real)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    filepath.ToSlash(dir),
		"parent":  parent,
		"entries": entries,
		"repo":    statOK(filepath.Join(dir, ".git")),
	})
}

func statOK(p string) bool { _, err := os.Stat(p); return err == nil }
