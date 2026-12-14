package api

import (
	"bytes"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// pageSandbox makes a card's page run in an opaque origin, so its script cannot read or drive the board.
const pageSandbox = "sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals " +
	"allow-downloads"

// PagePrefixHeader is the path the hub served the page under, `/room/<room>/<card>/files/`, so a root-relative link in
// the page can be put back under it.
const PagePrefixHeader = "X-Atrium-Page-Prefix"

// pageBoardDir is where under the prefix a page finds the board's own css, js and vendor files.
const pageBoardDir = "_board/"

var (
	pageAttr = regexp.MustCompile(`(?i)(\s(?:href|src|action|poster)\s*=\s*["']?)/([^/"'][^"'\s>]*)`)
	pageURL  = regexp.MustCompile(`(?i)(url\(\s*["']?)/([^/"')][^"')\s]*)`)
	pageRoot = regexp.MustCompile(`^(?:(css|js|vendor|m)/|readview\.js$|read\.css$)`)
)

// pageRewrite puts a page's root-relative links under the prefix: the board's own css, js and vendor under _board/,
// anything else beside the page, as a folder served at a site root would find it. Script is not rewritten.
func pageRewrite(body []byte, prefix, dir string) []byte {
	fix := func(re *regexp.Regexp) {
		body = re.ReplaceAllFunc(body, func(m []byte) []byte {
			g := re.FindSubmatch(m)
			rest := string(g[2])
			if pageRoot.MatchString(rest) {
				return []byte(string(g[1]) + prefix + pageBoardDir + rest)
			}
			return []byte(string(g[1]) + prefix + dir + rest)
		})
	}
	fix(pageAttr)
	fix(pageURL)
	return body
}

// pageDirOf is the folder of the file being served, relative to the card, as a prefix: "" or "mock/".
func pageDirOf(worktree, real string) string {
	rel, ok := realRelative(filepath.ToSlash(filepath.FromSlash(worktree)), filepath.Dir(real))
	if !ok || rel == "." {
		return ""
	}
	return rel + "/"
}

// pageDefault is the file a folder opens as: index.html, else its one .html file.
func pageDefault(dir string) (string, bool) {
	if fi, err := os.Stat(filepath.Join(dir, "index.html")); err == nil && !fi.IsDir() {
		return filepath.Join(dir, "index.html"), true
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	var only string
	for _, e := range ents {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".html") {
			if only != "" {
				return "", false
			}
			only = e.Name()
		}
	}
	return filepath.Join(dir, only), only != ""
}

// serveRoomPage is servePage for the address atrium_link gives, reached on the room's own port rather than the hub's.
func (s *Server) serveRoomPage(w http.ResponseWriter, r *http.Request) {
	r.Header.Set(PagePrefixHeader, "/room/"+r.PathValue("room")+"/"+url.PathEscape(r.PathValue("id"))+"/files/")
	if seg := r.PathValue("id"); !looksLikeID(seg) {
		if _, err := s.st.Get(seg); errors.Is(err, sql.ErrNoRows) {
			name := strings.TrimPrefix(seg, "@")
			t, err := s.st.GetByWireName(s.st.Qualify(name))
			if errors.Is(err, sql.ErrNoRows) {
				t, err = s.st.GetByAlias(name)
			}
			if errors.Is(err, sql.ErrNoRows) {
				s.noCardCalled(w, seg)
				return
			}
			if err != nil {
				s.fail(w, err)
				return
			}
			r.SetPathValue("id", t.ID)
		}
	}
	s.servePage(w, r)
}

// withoutCheckoutDir drops a leading folder name equal to the checkout's own ("work/"), which a link written from the
// card's directory carries, when the file is not there as written.
func withoutCheckoutDir(worktree, want string) string {
	first, rest, ok := strings.Cut(want, "/")
	if !ok || first != filepath.Base(filepath.FromSlash(worktree)) {
		return want
	}
	if _, err := os.Stat(filepath.Join(filepath.FromSlash(worktree), filepath.FromSlash(want))); err == nil {
		return want
	}
	return rest
}

// servePage opens a file of a card inline as a sandboxed page. Relative assets resolve under the same prefix. The path
// is held to the card's own directory: no open_paths, and a link out of it answers like a missing file.
func (s *Server) servePage(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if task.Worktree == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", pageSandbox)
	w.Header().Set("Cache-Control", "no-store")
	want := r.PathValue("path")
	asset := pageAsset(want)
	prefix := r.Header.Get(PagePrefixHeader)
	if rel, ok := strings.CutPrefix(want, pageBoardDir); ok {
		s.pageBoardFile(w, r, rel)
		return
	}
	if filepath.IsAbs(want) || strings.HasPrefix(want, "/") {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	want = withoutCheckoutDir(task.Worktree, want)
	if want == "" {
		want = "."
	}
	real, err := safepath.Contained(filepath.FromSlash(task.Worktree), want)
	if err != nil {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	fi, err := os.Stat(real)
	if err == nil && fi.IsDir() {
		if prefix != "" && want != "." && !strings.HasSuffix(want, "/") {
			q := ""
			if r.URL.RawQuery != "" {
				q = "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, prefix+url.PathEscape(strings.TrimSuffix(want, "/"))+"/"+q, http.StatusMovedPermanently)
			return
		}
		def, ok := pageDefault(real)
		if !ok {
			writeErr(w, http.StatusNotFound, errors.New("no index.html, or more than one .html file, in that folder"))
			return
		}
		if real, err = safepath.Contained(filepath.FromSlash(task.Worktree), def); err != nil {
			writeErr(w, http.StatusForbidden, safepath.ErrOutside)
			return
		}
		fi, err = os.Stat(real)
	}
	switch r.URL.Query().Get(pageWatchParam) {
	case "js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		io.WriteString(w, pageWatchScript)
		return
	case "sse":
		s.serveFileWatch(w, r, filepath.Clean(real))
		return
	}
	if err != nil || fi.IsDir() {
		writeErr(w, http.StatusNotFound, errors.New("no such file"))
		return
	}
	f, err := os.Open(real)
	if err != nil {
		writeErr(w, http.StatusForbidden, errors.New("cannot read that"))
		return
	}
	defer f.Close()
	ext := strings.ToLower(filepath.Ext(real))
	if ct := mime.TypeByExtension(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if prefix != "" && ext == ".md" && r.URL.Query().Get("raw") != "1" && fi.Size() <= 16<<20 {
		b, err := io.ReadAll(f)
		if err != nil {
			writeErr(w, http.StatusForbidden, errors.New("cannot read that"))
			return
		}
		pageMarkdown(w, b, prefix, filepath.Base(real), task.ID, filepath.ToSlash(want), s.previewLive(r), s.previewsOn(r))
		return
	}
	if kind := PageKind(ext); prefix != "" && kind != "" && kind != "md" && s.previewsOn(r) && pageWantsBar(r) {
		var text []byte
		if kind == "text" {
			if text, err = io.ReadAll(io.LimitReader(f, pageTextCap+1)); err != nil {
				writeErr(w, http.StatusForbidden, errors.New("cannot read that"))
				return
			}
		}
		rel, folder := filepath.ToSlash(want), pagePreviewFolder(want)
		if folder {
			rel = path.Join(strings.TrimSuffix(rel, "/"), filepath.Base(real))
		}
		pagePreview(w, r, kind, text, prefix, filepath.Base(real), task.ID, rel, folder, s.previewLive(r))
		return
	}
	if prefix != "" && (ext == ".html" || ext == ".htm" || ext == ".css") && fi.Size() <= 16<<20 {
		b, err := io.ReadAll(f)
		if err != nil {
			writeErr(w, http.StatusForbidden, errors.New("cannot read that"))
			return
		}
		b = pageRewrite(b, prefix, pageDirOf(task.Worktree, real))
		if ext != ".css" && s.previewLive(r) {
			b = pageWatchInject(b)
		}
		if ext != ".css" && s.previewsOn(r) && s.markupOn(r) && pageFramed(r) {
			b = pageInject(b, `<script src="`+prefix+pageBoardDir+`js/pagemarkframe.js"></script>`)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Write(b)
		return
	}
	if asset {
		pageCacheable(w, s.previewLive(r))
		w.Header().Set("ETag", pageETag(fi.ModTime().UnixNano(), fi.Size()))
	}
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// pageAsset is a static file a page links: script, style, font or image. Never the page itself.
func pageAsset(want string) bool {
	switch strings.ToLower(path.Ext(want)) {
	case ".js", ".mjs", ".css", ".woff", ".woff2", ".ttf", ".otf", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico":
		return true
	}
	return false
}

// pageCacheable lets the browser keep an asset for five minutes, or make it ask every time when live previews are on so an
// edit shows at once.
func pageCacheable(w http.ResponseWriter, live bool) {
	w.Header().Add("Vary", "Sec-Fetch-Dest, Accept")
	if live {
		w.Header().Set("Cache-Control", "no-cache")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
}

func pageETag(mod, size int64) string {
	return `"` + strconv.FormatInt(mod, 36) + "-" + strconv.FormatInt(size, 36) + `"`
}

// PreviewLiveHeader is how the hub tells a room the browser has live previews switched on: the browser's own cookie never
// reaches the room.
const PreviewLiveHeader = "X-Atrium-Preview-Live"

// previewLiveCookie is set by the board while its live previews switch is on, so one switch covers every room.
const previewLiveCookie = "atrium_previewlive"

func (s *Server) previewLive(r *http.Request) bool {
	if r.Header.Get(PreviewLiveHeader) == "1" {
		return true
	}
	c, err := r.Cookie(previewLiveCookie)
	return err == nil && c.Value == "1"
}

// pageWatchParam asks the page route for the live-preview watcher: "js" is the script itself, "sse" is the stream of the
// file's signature that the script listens to.
const pageWatchParam = "__watch"

const pageWatchTag = `<script src="?` + pageWatchParam + `=js"></script>`

// pageWatchScript listens to the page's own file over a server-sent stream and reloads the page when it changed, or says
// it is gone.
const pageWatchScript = `(function () {
  var last = null, gone = false;
  function onsig(sig) {
    if (sig === "gone") {
      if (!gone) {
        gone = true;
        var d = document.createElement("div");
        d.textContent = "This file was deleted.";
        d.setAttribute("style", "position:fixed;top:0;left:0;right:0;z-index:2147483647;padding:8px 16px;background:#7a1f1f;color:#fff;font:14px sans-serif");
        document.body.appendChild(d);
      }
      return;
    }
    if (last === null) { last = sig; return; }
    if (sig !== last || gone) location.reload();
  }
  new EventSource(location.pathname + "?` + pageWatchParam + `=sse").onmessage = function (e) { onsig(e.data); };
})();`

var pageBodyEnd = regexp.MustCompile(`(?i)</body\s*>`)

// pageWatchInject puts the watcher at the end of the page, before the last </body> when there is one.
func pageWatchInject(b []byte) []byte {
	return pageInject(b, pageWatchTag)
}

// pageInject puts a tag at the end of the page, before the last </body> when there is one.
func pageInject(b []byte, tag string) []byte {
	all := pageBodyEnd.FindAllIndex(b, -1)
	if len(all) == 0 {
		return append(b, tag...)
	}
	at := all[len(all)-1][0]
	return append(append(append([]byte{}, b[:at]...), tag...), b[at:]...)
}

// pageBoardFile serves one of the board's own files, so a mock can link the real css.
func (s *Server) pageBoardFile(w http.ResponseWriter, r *http.Request, rel string) {
	rel = path.Clean("/" + rel)[1:]
	if !pageRoot.MatchString(rel) {
		writeErr(w, http.StatusNotFound, errors.New("no such file"))
		return
	}
	b, err := fs.ReadFile(board(s.BoardDir), rel)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("no such file"))
		return
	}
	if ct := mime.TypeByExtension(strings.ToLower(path.Ext(rel))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if path.Ext(rel) != ".html" {
		sum := sha1.Sum(b)
		pageCacheable(w, s.previewLive(r))
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:8])+`"`)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
		return
	}
	w.Write(b)
}
