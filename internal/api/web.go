package api

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"github.com/dovholuknf/atrium/internal/base/cardurl"
	"github.com/dovholuknf/atrium/internal/base/webasset"
	"io/fs"
	"net/http"
	"os"
	pathpkg "path"
	"strings"
)

// web holds the built client. The agreed client is a React SPA, but this is a
// plain page for now: it exercises the same JSON plus SSE contract, so it
// proves the API without a node toolchain standing between us and a running
// prototype. Replacing it changes nothing on the server.
//
//go:embed web
var web embed.FS

// BuildID identifies the board this binary carries, so an open page can tell that a newer one is served and reload. It
// hashes the whole tree.
var BuildID = buildID(embeddedBoard())

// CodeID fingerprints the Go this binary was built from, without the board, so a hub can tell a room runs identical
// code. Stamped by the linker (see internal/codeid), empty on a plain build.
var CodeID string

// RunningCommit says which commit this binary was built from, set by the cli package. Reported as `commit` on health.
var RunningCommit = func() string { return "" }

// EmbeddedBoard is the board compiled into this binary, for a hub to serve. See `internal/link`.
func EmbeddedBoard() fs.FS { return embeddedBoard() }

// BoardID hashes any board tree the way `BuildID` does, for a hub serving files from disk.
func BoardID(fsys fs.FS) string { return buildID(fsys) }

// embeddedBoard is the board compiled into this binary.
func embeddedBoard() fs.FS {
	sub, err := fs.Sub(web, "web")
	if err != nil {
		panic(err)
	}
	return sub
}

// board returns the disk or embedded filesystem rooted at the board itself,
// so identical files produce the same build id.
func board(dir string) fs.FS {
	if strings.TrimSpace(dir) == "" {
		return embeddedBoard()
	}
	return os.DirFS(dir)
}

func buildID(fsys fs.FS) string { return hashTree(fsys, nil) }

// BoardParts splits the board's version in two: the stylesheets alone, and everything else. A change to the first can
// be swapped into an open page, a change to the second needs the page reloaded.
func BoardParts(fsys fs.FS) (css, rest string) {
	isCSS := func(p string) bool { return strings.HasSuffix(p, ".css") }
	return hashTree(fsys, isCSS), hashTree(fsys, func(p string) bool { return !isCSS(p) })
}

func hashTree(fsys fs.FS, keep func(string) bool) string {
	sum := sha256.New()
	// WalkDir visits in lexical order, so a tree always hashes the same. The path goes in too, so a rename counts.
	err := fs.WalkDir(fsys, ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			// go:embed leaves out a dot or underscore directory whole, so a local .claude/ must not count.
			if base := pathpkg.Base(path); path != "." && (strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_")) {
				return fs.SkipDir
			}
			return nil
		}
		// Match go:embed exclusions so disk and embedded copies have the same hash.
		// Skip symlinks, including web/CLAUDE.md, plus dotfiles and underscore files.
		if !e.Type().IsRegular() {
			return nil
		}
		if base := pathpkg.Base(path); strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_") {
			return nil
		}
		if keep != nil && !keep(path) {
			return nil
		}
		raw, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		sum.Write([]byte(path))
		sum.Write(raw)
		return nil
	})
	if err != nil {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil)[:8])
}

// boardID hashes the files actually being served. Recompute for disk mode
// so the reload check notices edits without a daemon restart.
func (s *Server) boardID() string {
	if strings.TrimSpace(s.BoardDir) == "" {
		return BuildID
	}
	return buildID(board(s.BoardDir))
}

// stampBuild names the build on a page load, so the page knows the board it loaded. Pages only, since a disk board
// rehashes per call. By Accept, because a navigation passed on by sw.js has no Sec-Fetch-Dest.
func stampBuild(build func() string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			w.Header().Set("Server-Timing", `build;desc="`+build()+`"`)
			// A 304 would hand the page the cached response's header, the previous build's.
			r.Header.Del("If-None-Match")
		}
		next.ServeHTTP(w, r)
	})
}

func webHandler(dir string) http.Handler {
	fsys := board(dir)
	files := http.FileServer(http.FS(fsys))
	// Gzip and ETags for every file. See internal/webasset.
	assets := webasset.New(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			// A card's readable address is the board page. See internal/cardurl.
			if page, isCard := cardurl.Page(r.URL.Path); isCard {
				if page == "" {
					cardurl.NotFound(w, r.URL.Path)
					return
				}
				if servedSafe(w, r, fsys, strings.TrimPrefix(page, "/")) || assets.Serve(w, r, strings.TrimPrefix(page, "/")) {
					return
				}
			}
			if name, ok := fileName(r.URL.Path); ok && (servedSafe(w, r, fsys, name) || assets.Serve(w, r, name)) {
				return
			}
		}
		// Redirects, directory listings and everything that is not a file stay
		// the file server's. Nothing it answers is cached.
		w.Header().Set("Cache-Control", "no-store, must-revalidate")
		files.ServeHTTP(w, r)
	})
}

// fileName is the file a request path names. `/x/index.html` is left to the file server, which redirects it to `/x/`.
func fileName(p string) (string, bool) {
	if !strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/index.html") {
		return "", false
	}
	name := strings.TrimPrefix(pathpkg.Clean(p), "/")
	if strings.HasSuffix(p, "/") {
		name = pathpkg.Join(name, "index.html")
	}
	if name == "" || name == "." {
		return "", false
	}
	return name, true
}
