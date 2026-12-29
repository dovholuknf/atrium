package api

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/base/text"
	"github.com/dovholuknf/atrium/internal/store"
)

// Moving files to and from a card's working directory. Upload takes no destination: atrium computes it. Download takes
// a path, so it needs safepath.Contained. See docs/runtime/file-transfer-design.md.

const (
	// maxUploadFile is one file. A screenshot is under a megabyte and a heap
	// dump is not a thing to paste into a chat.
	maxUploadFile = 32 << 20
	// maxUploadRequest is the whole request. Enforced by MaxBytesReader, so
	// the limit is hit while reading rather than after.
	maxUploadRequest = 64 << 20
	// incomingDir is where uploads land, relative to the card's directory. Not its root, so they stay out of `git
	// status` with one ignore line.
	incomingDir = ".atrium/incoming"
)

// SettingPasteKeep decides whether a pasted file is kept: `keep` puts it in the card's `.atrium/incoming`, `scrap` in a
// directory emptied on every daemon start.
const SettingPasteKeep = "paste_keep"

// SettingPastePreamble is typed in front of the path. Nothing is submitted.
const SettingPastePreamble = "paste_preamble"

// DefaultPastePreamble reads as an instruction rather than as a fragment.
const DefaultPastePreamble = "check out the image here: "

// PastePreambleNone is how "no preamble" is stored, since an empty string reads as never set.
const PastePreambleNone = "none"

// ScrapDir is where uploads go when they are not being kept. Set by the daemon
// beside the rest of its state, and emptied at every start.
var ScrapDir string

// uploadTarget returns the directory a card's uploads belong in, made if missing, and the root every written path must
// stay inside. The root is not the card in scrap mode.
func (s *Server) uploadTarget(t *store.Task) (string, string, error) {
	// Not kept, so not in the repository.
	if scrap := s.scrapRoot(); s.pasteIsScrap() && strings.TrimSpace(scrap) != "" {
		if err := os.MkdirAll(scrap, 0o700); err != nil {
			return "", "", err
		}
		return scrap, scrap, nil
	}
	dir, err := uploadTargetIn(t)
	if err != nil {
		return "", "", err
	}
	return dir, filepath.FromSlash(t.Worktree), nil
}

// pasteIsScrap reports whether uploads are being thrown away on the next start.
func (s *Server) pasteIsScrap() bool {
	v, err := s.st.Setting(SettingPasteKeep)
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(v), "scrap")
}

func uploadTargetIn(t *store.Task) (string, error) {
	if t.Worktree == "" {
		return "", errors.New("this card has no directory, so there is nowhere to put a file")
	}
	if t.ArchivedAt != nil {
		// Uploading into the working directory of a session that ended is
		// almost always a mistake about which card is which.
		return "", errors.New("this card is archived. its session is over and " +
			"putting files in its directory is probably not what you meant")
	}
	root := filepath.FromSlash(t.Worktree)
	fi, err := os.Stat(root)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory on this machine", t.Worktree)
	}
	dir := filepath.Join(root, filepath.FromSlash(incomingDir))

	// Checked before it is created: if `.atrium` is a symlink, making `incoming` under it would make a directory
	// outside the card.
	if _, err := safepath.Contained(root, dir); err != nil {
		return "", fmt.Errorf("%s does not resolve inside this card's directory, "+
			"so nothing will be written there: %w", incomingDir, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// And again once it exists, because MkdirAll resolves symlinks it did not
	// create and the answer before and after are not guaranteed to agree.
	real, err := safepath.Contained(root, dir)
	if err != nil {
		return "", err
	}
	return real, nil
}

// uploadFiles takes bytes and puts them where the card can reach them.
func (s *Server) uploadFiles(w http.ResponseWriter, r *http.Request) {
	t0 := time.Now()
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if paths, ok := sameUpload(task.ID, r.Header.Get("X-Atrium-Upload")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
		return
	}
	dir, root, err := s.uploadTarget(task)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	tLookup := time.Since(t0)
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadRequest)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf(
			"could not read the upload: %w. the limit is %d MB per request",
			err, maxUploadRequest>>20))
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	headers := r.MultipartForm.File["file"]
	if len(headers) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("no files were sent"))
		return
	}

	// Refused before anything is written, so a bad part never leaves a 0-byte
	// file whose path gets pasted to an agent.
	for _, h := range headers {
		if h.Size == 0 {
			writeErr(w, http.StatusBadRequest, errors.New("an empty file was sent, nothing was saved"))
			return
		}
	}

	tRead := time.Since(t0)
	stamp := time.Now().Format("20060102-150405")
	written := make([]string, 0, len(headers))
	for i, h := range headers {
		if h.Size > maxUploadFile {
			writeErr(w, http.StatusRequestEntityTooLarge, fmt.Errorf(
				"%s is %d MB, over the %d MB limit for one file",
				h.Filename, h.Size>>20, maxUploadFile>>20))
			return
		}
		name := safepath.SafeName(h.Filename)
		// The stamp goes first so the directory sorts by when things arrived,
		// and the index disambiguates a paste of two files in one second.
		leaf := stamp + "-" + name
		if i > 0 {
			leaf = fmt.Sprintf("%s-%d-%s", stamp, i+1, name)
		}
		dest := filepath.Join(dir, leaf)

		// One status inside a column that holds several. Collapsible. `data-status` is only the reconciler's key.
		if _, err := safepath.Contained(root, dest); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}

		err := saveUpload(h, dest)
		// Every pasted image is pasted.png, so two in one second collide: the next free number takes it.
		for k := len(headers) + 1; errors.Is(err, fs.ErrExist) && k < 1000; k++ {
			dest = filepath.Join(dir, fmt.Sprintf("%s-%d-%s", stamp, k, name))
			err = saveUpload(h, dest)
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		written = append(written, filepath.ToSlash(dest))
	}

	tWrite := time.Since(t0)
	if err := s.st.AppendEvent(task.ID, store.EventNotified, map[string]any{
		"by": "upload", "files": written,
	}); err != nil {
		s.fail(w, err)
		return
	}
	rememberUpload(task.ID, r.Header.Get("X-Atrium-Upload"), written)
	logUpload(w, r, headers, t0, tLookup, tRead, tWrite)
	// Forward slashes, as every path in atrium. pwsh and claude both take them on Windows.
	writeJSON(w, http.StatusOK, map[string]any{"paths": written})
}

// recentUploads is what an upload id already saved, so a request the browser or a link sends again answers with the
// same paths instead of saving the image a second time.
var recentUploads sync.Map

type savedUpload struct {
	paths []string
	at    time.Time
}

func sameUpload(card, id string) ([]string, bool) {
	if id == "" {
		return nil, false
	}
	v, ok := recentUploads.Load(card + "/" + id)
	if !ok || time.Since(v.(savedUpload).at) > 2*time.Minute {
		return nil, false
	}
	return v.(savedUpload).paths, true
}

func rememberUpload(card, id string, paths []string) {
	if id == "" {
		return
	}
	recentUploads.Range(func(k, v any) bool {
		if time.Since(v.(savedUpload).at) > 2*time.Minute {
			recentUploads.Delete(k)
		}
		return true
	})
	recentUploads.Store(card+"/"+id, savedUpload{paths: paths, at: time.Now()})
}

// logUpload is the one line per upload, and the same steps as Server-Timing for the board. The id is the browser's,
// so the hub's line and this one line up. Each step is measured from the start, so read is the body arriving.
func logUpload(w http.ResponseWriter, r *http.Request, headers []*multipart.FileHeader, t0 time.Time, lookup, read, write time.Duration) {
	var n int64
	for _, h := range headers {
		n += h.Size
	}
	event := time.Since(t0) - write
	id := strings.Map(func(c rune) rune {
		if c >= '0' && c <= 'z' && c != '`' {
			return c
		}
		return -1
	}, r.Header.Get("X-Atrium-Upload"))
	id = text.Shorten(id, 24)
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	log.Printf("[atrium upload] id=%s bytes=%d lookup=%.0fms read=%.0fms write=%.0fms event=%.0fms total=%.0fms",
		id, n, ms(lookup), ms(read-lookup), ms(write-read), ms(event), ms(time.Since(t0)))
	w.Header().Add("Server-Timing", fmt.Sprintf("room-read;dur=%.1f, room-write;dur=%.1f, room-event;dur=%.1f",
		ms(read-lookup), ms(write-read), ms(event)))
}

// saveUpload writes one part to disk.
func saveUpload(h *multipart.FileHeader, dest string) error {
	src, err := h.Open()
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	// Exclusive create, so an upload never silently overwrites something.
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(src, maxUploadFile)); err != nil {
		_ = out.Close()
		_ = os.Remove(dest)
		return err
	}
	return out.Close()
}

// downloadFile serves one file out of a card's directory.
//
// This is the first caller-supplied path in atrium that is bounded, and the
// reason safepath exists.
func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request) {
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
	if root == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}
	want := strings.TrimSpace(r.URL.Query().Get("path"))
	if want == "" {
		writeErr(w, http.StatusBadRequest, errors.New("say which file, with ?path="))
		return
	}

	roots := s.openRoots
	if inScratch {
		roots = func() []string { return nil }
	}
	real, _, err := containedOrOpen(root, want, roots)
	if err != nil {
		// Everything OUTSIDE the card answers the same, whether or not it is
		// there, so this cannot be used to find out what is on the machine.
		// The error is the constant rather than the one that came back, since
		// a resolution failure and a refusal must not read differently.
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	fi, err := os.Stat(real)
	if err != nil {
		// Inside the card and not there. A different answer on purpose, and it
		// leaks nothing: anyone who can ask this can already see that
		// directory.
		writeErr(w, http.StatusNotFound, errors.New("no such file"))
		return
	}
	if fi.IsDir() {
		// A zip stream is a second mechanism with its own bounds, its own
		// traversal problems and its own partial-failure story. The case that
		// comes up is one file.
		writeErr(w, http.StatusBadRequest, errors.New(
			"that is a directory. ask for one file"))
		return
	}

	f, err := os.Open(real)
	if err != nil {
		writeErr(w, http.StatusForbidden, errors.New("cannot read that"))
		return
	}
	defer func() { _ = f.Close() }()

	// ALWAYS an attachment, and always octet-stream. Serving an HTML file from
	// a working directory inline would be serving attacker-authored script on
	// the board's own origin, and the board holds the grouping expression, the
	// settings and every card.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition",
		`attachment; filename="`+safepath.SafeName(filepath.Base(real))+`"`)
	// WHAT THE PATH RESOLVED TO, relative to the card, so the hub can run a secret name check
	// on the file that is really being read and not on the name it was asked for. A link
	// `notes.md -> .env` passes containment and the filename above has lost its leading dot.
	// See docshare.SecretFileName and atrium_publish.
	rel, ok := realRelative(filepath.ToSlash(root), real)
	if !ok {
		rel = filepath.ToSlash(real)
	}
	w.Header().Set(RealPathHeader, url.PathEscape(rel))
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// RealPathHeader carries a download's resolved path, path-escaped: relative to the card, or absolute outside it.
const RealPathHeader = "X-Atrium-Real-Path"

// realRelative is real, which safepath already resolved, as a slash path under the card's
// resolved directory. False when it cannot be worked out, and the header is left off.
func realRelative(worktree, real string) (string, bool) {
	root, err := filepath.Abs(filepath.FromSlash(worktree))
	if err != nil {
		return "", false
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
