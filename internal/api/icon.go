package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// A picture on a card, for its desktop notification. Stored beside the database, and the card holds only the name. An
// SVG can carry script, so it is served with headers that neutralise it.

// maxIconBytes is what will be stored. Generous for a logo and far under what
// a notification will do anything useful with.
const maxIconBytes = 512 << 10

// IconDir is where card icons live. Set by the daemon. Empty disables upload.
var IconDir string

// iconTypes maps what a file starts with to what it is. The filename and content type from the browser are no evidence.
var iconTypes = []struct {
	magic []byte
	ext   string
	mime  string
}{
	{[]byte("\x89PNG\r\n\x1a\n"), ".png", "image/png"},
	{[]byte("\xff\xd8\xff"), ".jpg", "image/jpeg"},
	{[]byte("GIF87a"), ".gif", "image/gif"},
	{[]byte("GIF89a"), ".gif", "image/gif"},
	{[]byte("RIFF"), ".webp", "image/webp"},
}

func sniffIcon(b []byte) (string, string, bool) {
	for _, t := range iconTypes {
		if len(b) >= len(t.magic) && string(b[:len(t.magic)]) == string(t.magic) {
			return t.ext, t.mime, true
		}
	}
	// SVG has no magic number. A loose match is enough: the serving side treats it as hostile regardless.
	head := strings.ToLower(string(b[:min(len(b), 1024)]))
	if strings.Contains(head, "<svg") {
		return ".svg", "image/svg+xml", true
	}
	return "", "", false
}

func (s *Server) putIcon(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if strings.TrimSpace(IconDir) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("no place to keep icons"))
		return
	}

	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("no file"))
		return
	}
	defer func() { _ = f.Close() }()

	// One byte over the limit is read on purpose, so the difference between
	// "exactly at the cap" and "too large" is knowable.
	raw, err := io.ReadAll(io.LimitReader(f, maxIconBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(raw) > maxIconBytes {
		writeErr(w, http.StatusBadRequest, errors.New(
			"that image is too large. half a megabyte is plenty for an icon"))
		return
	}
	ext, _, ok := sniffIcon(raw)
	if !ok {
		writeErr(w, http.StatusBadRequest, errors.New(
			"that is not an image atrium recognises. png, jpeg, gif, webp or svg"))
		return
	}

	if err := os.MkdirAll(IconDir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// The old extension goes first, or a png and an svg would both be there and the wrong one could win.
	dropIconFiles(task.ID)
	name := task.ID + ext
	if err := os.WriteFile(filepath.Join(IconDir, name), raw, 0o600); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// `img:` marks a filename in the field that otherwise holds a glyph.
	if err := s.st.SetIcon(task.ID, "img:"+name); err != nil {
		s.fail(w, err)
		return
	}
	s.publishCard(task.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "icon": "img:" + name})
}

func (s *Server) getIcon(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	name := strings.TrimPrefix(task.Icon, "img:")
	if name == task.Icon || name == "" || strings.TrimSpace(IconDir) == "" {
		http.NotFound(w, r)
		return
	}
	// Checked, not trusted: the name came back from the database.
	if filepath.Base(name) != name {
		http.NotFound(w, r)
		return
	}
	raw, err := os.ReadFile(filepath.Join(IconDir, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	_, mime, ok := sniffIcon(raw)
	if !ok {
		http.NotFound(w, r)
		return
	}

	// An SVG can carry script and this is the board's origin, so the sandbox and empty policy make it render and run
	// nothing.
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(raw)
}

func (s *Server) deleteIcon(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	dropIconFiles(task.ID)
	if err := s.st.SetIcon(task.ID, ""); err != nil {
		s.fail(w, err)
		return
	}
	s.publishCard(task.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// dropIconFiles removes whatever this card had, whatever it was called.
func dropIconFiles(taskID string) {
	if strings.TrimSpace(IconDir) == "" {
		return
	}
	for _, t := range iconTypes {
		_ = os.Remove(filepath.Join(IconDir, taskID+t.ext))
	}
	_ = os.Remove(filepath.Join(IconDir, taskID+".svg"))
}

// publishCard re-reads a card and pushes it to every board. A failed re-read is dropped: the write it follows
// succeeded.
func (s *Server) publishCard(id string) {
	t, err := s.st.Get(id)
	if err != nil {
		return
	}
	s.PublishTask(t)
}
