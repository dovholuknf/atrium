package api

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// A whole directory as one download, streamed as the tree is walked. A failure after the first byte cannot be an HTTP
// error, so it is written into the archive as a note.

// What one archive carries before it stops, so a `node_modules` still produces something.
const (
	maxZipFiles = 20000
	maxZipBytes = int64(2) << 30
)

// zipNote records a truncation or a skipped file. Named to sort first and collide with nothing.
const zipNote = "_atrium-note.txt"

func (s *Server) zipFiles(w http.ResponseWriter, r *http.Request) {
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

	// `path` repeats. One means everything under it, several mean exactly those.
	wanted := r.URL.Query()["path"]
	if len(wanted) == 0 {
		wanted = []string{root}
	}

	roots := make([]string, 0, len(wanted))
	for _, want := range wanted {
		want = strings.TrimSpace(want)
		if want == "" {
			want = root
		}
		p, err := safepath.Contained(root, want)
		if err != nil {
			// One answer for outside and for missing, so this is no oracle for what is on the machine.
			writeErr(w, http.StatusForbidden, safepath.ErrOutside)
			return
		}
		if _, err := os.Stat(p); err != nil {
			writeErr(w, http.StatusForbidden, safepath.ErrOutside)
			return
		}
		roots = append(roots, p)
	}

	// Entries are relative to the directory the selection shares, so `src/a.go` and `src/b.go` unpack into `src/`.
	base := commonDir(roots)
	if base == "" {
		base = root
	}
	name := filepath.Base(base)
	if name == "" || name == string(filepath.Separator) {
		name = "files"
	}
	if len(wanted) > 1 {
		name = name + "-selection"
	}
	w.Header().Set("Content-Type", "application/zip")
	// Quoted, and the name sanitised, because a directory name is not under
	// atrium's control and a header takes anything.
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=%q", safepath.SafeName(name)+".zip"))

	zw := zip.NewWriter(w)
	defer func() {
		if err := zw.Close(); err != nil {
			log.Printf("[api] zip %s ended early: %v", name, err)
		}
	}()

	var (
		files   int
		written int64
		notes   []string
	)
	stopped := ""

	// `seen` drops the second of two overlapping selections, since most unzip tools handle duplicates badly.
	seen := map[string]bool{}
	walk := func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			// A directory that cannot be read is noted and stepped over. One
			// unreadable subtree must not lose the rest of the archive.
			notes = append(notes, relOf(base, p)+": "+err.Error())
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if files >= maxZipFiles {
			stopped = fmt.Sprintf("stopped after %d files", maxZipFiles)
			return fs.SkipAll
		}
		if written >= maxZipBytes {
			stopped = fmt.Sprintf("stopped after %d bytes", maxZipBytes)
			return fs.SkipAll
		}
		// Every entry is re-checked: a symlink in the tree could point out of the card.
		if _, err := safepath.Contained(root, p); err != nil {
			notes = append(notes, relOf(base, p)+": outside this card, not included")
			return nil
		}
		info, err := d.Info()
		if err != nil {
			notes = append(notes, relOf(base, p)+": "+err.Error())
			return nil
		}
		// Regular files only. A device, a socket or a named pipe has no
		// contents to copy and reading one can block forever.
		if !info.Mode().IsRegular() {
			return nil
		}

		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			notes = append(notes, relOf(base, p)+": "+err.Error())
			return nil
		}
		hdr.Name = filepath.ToSlash(relOf(base, p))
		if seen[hdr.Name] {
			return nil
		}
		seen[hdr.Name] = true
		hdr.Method = zip.Deflate
		out, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			notes = append(notes, relOf(base, p)+": "+err.Error())
			return nil
		}
		n, copyErr := io.Copy(out, f)
		_ = f.Close()
		if copyErr != nil {
			notes = append(notes, relOf(base, p)+": "+copyErr.Error())
		}
		files++
		written += n
		return nil
	}

	for _, p := range roots {
		if stopped != "" {
			break
		}
		if err := filepath.WalkDir(p, walk); err != nil && !errors.Is(err, fs.SkipAll) {
			notes = append(notes, "walk: "+err.Error())
		}
	}

	if stopped != "" || len(notes) > 0 {
		writeZipNote(zw, base, files, written, stopped, notes)
	}
	log.Printf("[atrium api] zipped %d file(s), %d byte(s) from %s", files, written, logLine(base))
}

// commonDir is the deepest directory every path is inside.
func commonDir(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	dirOf := func(p string) string {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return p
		}
		return filepath.Dir(p)
	}
	common := dirOf(paths[0])
	for _, p := range paths[1:] {
		common = sharedPrefix(common, dirOf(p))
	}
	return common
}

// sharedPrefix walks two paths back until they agree, by segment: `C:\work\atrium` and `C:\work\atrium-afk` share no
// directory of that name.
func sharedPrefix(a, b string) string {
	as := strings.Split(filepath.Clean(a), string(filepath.Separator))
	bs := strings.Split(filepath.Clean(b), string(filepath.Separator))
	n := 0
	for n < len(as) && n < len(bs) && strings.EqualFold(as[n], bs[n]) {
		n++
	}
	if n == 0 {
		return ""
	}
	return strings.Join(as[:n], string(filepath.Separator))
}

// relOf is a path as it should appear inside the archive.
func relOf(dir, p string) string {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return filepath.Base(p)
	}
	return rel
}

// writeZipNote puts anything worth saying inside the archive, the only channel left once streaming has begun.
func writeZipNote(zw *zip.Writer, dir string, files int, written int64, stopped string, notes []string) {
	out, err := zw.Create(zipNote)
	if err != nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "atrium archive of %s\n", filepath.ToSlash(dir))
	fmt.Fprintf(&b, "made %s\n\n", time.Now().UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "%d file(s), %d byte(s) before compression\n", files, written)
	if stopped != "" {
		fmt.Fprintf(&b, "\nINCOMPLETE: %s.\nNarrow the directory and try again.\n", stopped)
	}
	if len(notes) > 0 {
		b.WriteString("\nnot included:\n")
		for i, n := range notes {
			// Bounded, because one unreadable tree can produce thousands of
			// these and the note is meant to be read.
			if i >= 200 {
				fmt.Fprintf(&b, "  and %d more\n", len(notes)-i)
				break
			}
			fmt.Fprintf(&b, "  %s\n", n)
		}
	}
	_, _ = io.WriteString(out, b.String())
}
