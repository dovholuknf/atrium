package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// Reading a file as text, and writing it back. A write carries the hash of what was read and is refused if the file has
// moved on, with the current content, so an agent's edit is never lost silently.

// maxTextBytes is how large a file this will read. Download has no such limit.
const maxTextBytes = 2 << 20 // 2 MiB

type textOut struct {
	Path string `json:"path"`
	Text string `json:"text"`
	// Hash is what a later write must quote back, of the bytes on disk, before line endings change.
	Hash string `json:"hash"`
	// Eol is what the file used, so a write can put back what it found rather
	// than imposing the platform's own.
	Eol string `json:"eol"`
}

func (s *Server) readText(w http.ResponseWriter, r *http.Request) {
	full, ok := s.resolveCardFile(w, r)
	if !ok {
		return
	}

	fi, err := os.Stat(full)
	if err != nil || fi.IsDir() {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	if fi.Size() > maxTextBytes {
		writeErr(w, http.StatusBadRequest, errors.New(
			"that file is too large to edit here. download it instead"))
		return
	}

	raw, err := os.ReadFile(full)
	if err != nil {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	// Refused: a binary cannot round trip through a text box, and saving it would destroy the file.
	if !utf8.Valid(raw) {
		writeErr(w, http.StatusBadRequest, errors.New(
			"that file is not text. download it instead"))
		return
	}

	eol := "\n"
	if strings.Contains(string(raw), "\r\n") {
		eol = "\r\n"
	}
	writeJSON(w, http.StatusOK, textOut{
		Path: filepath.ToSlash(full),
		// Normalised here and put back on the way in, because a textarea rewrites line endings.
		Text: strings.ReplaceAll(string(raw), "\r\n", "\n"),
		Hash: hashOf(raw),
		Eol:  eol,
	})
}

type textIn struct {
	Text string `json:"text"`
	// Hash is what the caller last read. Required: a write with no hash is a
	// write that has not looked, and this endpoint exists to stop those.
	Hash string `json:"hash"`
	Eol  string `json:"eol"`
}

func (s *Server) writeText(w http.ResponseWriter, r *http.Request) {
	full, ok := s.resolveCardFile(w, r)
	if !ok {
		return
	}

	var body textIn
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTextBytes+(1<<16))).
		Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("could not read that request"))
		return
	}
	if strings.TrimSpace(body.Hash) == "" {
		writeErr(w, http.StatusBadRequest, errors.New(
			"a write has to say what it was based on"))
		return
	}

	current, err := os.ReadFile(full)
	if err != nil {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	if got := hashOf(current); got != body.Hash {
		// 409, and the current content with it. The useful answer to a
		// conflict is what it says now, not an instruction to try again.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "that file changed while you were editing it. " +
				"nothing was written.",
			"text": strings.ReplaceAll(string(current), "\r\n", "\n"),
			"hash": got,
		})
		return
	}

	out := body.Text
	if body.Eol == "\r\n" {
		out = strings.ReplaceAll(strings.ReplaceAll(out, "\r\n", "\n"), "\n", "\r\n")
	}
	// Written in place: a rename would break a symlink the operator put there.
	if err := os.WriteFile(full, []byte(out), 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"hash": hashOf([]byte(out)),
	})
}

// deleteFiles removes the selected files, each contained on its own. A directory is refused.
func (s *Server) deleteFiles(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if strings.TrimSpace(task.Worktree) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}
	root := filepath.FromSlash(task.Worktree)

	wanted := r.URL.Query()["path"]
	if len(wanted) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("no path"))
		return
	}

	// Resolved and checked in full BEFORE anything is removed, so a selection
	// with one bad entry deletes nothing rather than half of itself.
	full := make([]string, 0, len(wanted))
	for _, want := range wanted {
		p, err := safepath.Contained(root, strings.TrimSpace(want))
		if err != nil {
			writeErr(w, http.StatusForbidden, safepath.ErrOutside)
			return
		}
		fi, err := os.Stat(p)
		if err != nil {
			writeErr(w, http.StatusForbidden, safepath.ErrOutside)
			return
		}
		if fi.IsDir() {
			writeErr(w, http.StatusBadRequest, errors.New(
				"that is a directory. delete a directory from a terminal, "+
					"where you can see what is in it"))
			return
		}
		full = append(full, p)
	}

	gone := 0
	for _, p := range full {
		if err := os.Remove(p); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		gone++
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": gone})
}

// resolveCardFile turns `?path=` into a real path inside this card, or answers and reports that it did not. One answer
// for outside and for missing.
func (s *Server) resolveCardFile(w http.ResponseWriter, r *http.Request) (string, bool) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return "", false
	}
	if strings.TrimSpace(task.Worktree) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return "", false
	}
	want := strings.TrimSpace(r.URL.Query().Get("path"))
	if want == "" {
		writeErr(w, http.StatusBadRequest, errors.New("no path"))
		return "", false
	}
	full, err := safepath.Contained(filepath.FromSlash(task.Worktree), want)
	if err != nil {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return "", false
	}
	return full, true
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
