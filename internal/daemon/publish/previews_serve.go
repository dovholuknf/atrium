package publish

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"html"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
)

// What a reader of the share can reach. Everything not named here is a 404, and the handler is the only thing the share
// answers with: no card, terminal, board or API route is behind it.

const previewHTMLCSP = "sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads"

const previewMDCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"connect-src 'self'; base-uri 'none'; form-action 'none'"

var previewAssets = map[string]string{
	"read.js": "text/javascript; charset=utf-8", "readview.js": "text/javascript; charset=utf-8",
	"vendor/marked.js": "text/javascript; charset=utf-8", "vendor/purify.js": "text/javascript; charset=utf-8",
	"css/tokens.css": "text/css; charset=utf-8", "css/themes.css": "text/css; charset=utf-8",
	"read.css": "text/css; charset=utf-8", "js/util-core.js": "text/javascript; charset=utf-8",
}

func previewNothing(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("<!doctype html><title>404</title><h1>404</h1><p>Nothing here.</p>"))
}

func previewEnded(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	_, _ = w.Write([]byte("<!doctype html><title>This link has ended</title><h1>This link has ended</h1>" +
		"<p>Ask whoever sent it for a new one.</p>"))
}

// Handler answers /p/ and nothing else.
func (p *Previews) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			previewNothing(w)
			return
		}
		if !p.passwordOK(r) {
			hd.Set("WWW-Authenticate", `Basic realm="previews"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, "/p/")
		if !ok {
			previewNothing(w)
			return
		}
		first, tail, slash := strings.Cut(rest, "/")
		if first == "_" {
			p.serveAsset(w, r, tail)
			return
		}
		if !previewIDRe.MatchString(first) {
			previewNothing(w)
			return
		}
		if !slash {
			http.Redirect(w, r, "/p/"+first+"/", http.StatusMovedPermanently)
			return
		}
		p.servePage(w, r, first, tail, "")
	})
}

// passwordOK is true unless the share asks for a password and the request does not carry it. zrok checks it first, and
// this keeps a listener reached some other way from skipping it.
func (p *Previews) passwordOK(r *http.Request) bool {
	p.mu.Lock()
	p.load()
	perm, user, pass := p.cfg.Perm, p.cfg.User, p.cfg.Pass
	p.mu.Unlock()
	if perm != "password" {
		return true
	}
	u, pw, ok := r.BasicAuth()
	sum := func(s string) [32]byte { return sha256.Sum256([]byte(s)) }
	uw, ug, pww, pg := sum(user), sum(u), sum(pass), sum(pw)
	return ok && subtle.ConstantTimeCompare(uw[:], ug[:])&subtle.ConstantTimeCompare(pww[:], pg[:]) == 1
}

func (p *Previews) serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	ct, ok := previewAssets[name]
	if !ok || p.Board == nil {
		previewNothing(w)
		return
	}
	b, err := fs.ReadFile(p.Board, name)
	if err != nil {
		previewNothing(w)
		return
	}
	w.Header().Set("Content-Type", ct)
	if r.Method == http.MethodGet {
		_, _ = w.Write(b)
	}
}

func (p *Previews) pageCopy(id string) (PreviewPage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	pg := p.pages[id]
	if pg == nil {
		return PreviewPage{}, false
	}
	return *pg, true
}

func previewIsEnded(pg PreviewPage, now time.Time) bool {
	t, err := time.Parse(time.RFC3339, pg.ExpiresAt)
	return pg.ExpiresAt != "" && (err != nil || !t.After(now))
}

// ServeHeld answers a hub's request for a page this machine holds for the hub's share, and for no other.
func (p *Previews) ServeHeld(w http.ResponseWriter, r *http.Request, id, rest string) {
	p.servePage(w, r, id, rest, "hub")
}

// servePage answers one request for one page of the given kind of hold: a hub share asks the room that holds it,
// anything else answers itself. A page held for a hub is never answered by this machine's own share, and the other way.
func (p *Previews) servePage(w http.ResponseWriter, r *http.Request, id, rest, via string) {
	if !previewIDRe.MatchString(id) {
		previewNothing(w)
		return
	}
	if strings.ContainsAny(rest, "\\\x00") || strings.HasPrefix(rest, "/") {
		previewNothing(w)
		return
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == ".." || seg == "." {
			previewNothing(w)
			return
		}
	}
	pg, ok := p.pageCopy(id)
	if !ok || pg.Via != via {
		previewNothing(w)
		return
	}
	if previewIsEnded(pg, p.now()) {
		previewEnded(w)
		return
	}
	if pg.Room != "" {
		if p.Fetch == nil {
			previewNothing(w)
			return
		}
		p.Fetch(pg.Room, id, rest, w, r)
		return
	}
	p.serveLocal(w, r, pg, rest)
}

func (p *Previews) serveLocal(w http.ResponseWriter, r *http.Request, pg PreviewPage, rest string) {
	hd := w.Header()
	send := func(ct string, b []byte) {
		hd.Set("Content-Type", ct)
		if r.Method == http.MethodGet {
			_, _ = w.Write(b)
		}
	}
	read := func(n int) ([]byte, string, bool) {
		if n < 0 || n >= len(pg.Types) {
			return nil, "", false
		}
		b, err := os.ReadFile(filepath.Join(p.pageDir(pg.ID), "f", strconv.Itoa(n)))
		return b, pg.Types[n], err == nil
	}
	if pg.Kind == "file" {
		name := path.Base(pg.Path)
		n, ok := pg.Files[name]
		b, ct, got := read(n)
		if rest == "" && ok && got {
			p.serveWrap(w, r, api.PageKind(path.Ext(name)), name, b)
			return
		}
		if rest != name || !ok || !got {
			previewNothing(w)
			return
		}
		if ct != "application/pdf" {
			hd.Set("Content-Security-Policy", previewHTMLCSP)
		}
		hd.Set("Content-Disposition", "inline")
		send(ct, b)
		return
	}
	if pg.Kind == "download" {
		name := path.Base(pg.Path)
		n, ok := pg.Files[name]
		b, ct, got := read(n)
		if rest != "" || !ok || !got {
			previewNothing(w)
			return
		}
		hd.Set("Content-Security-Policy", previewHTMLCSP)
		hd.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		send(ct, b)
		return
	}
	if pg.Kind == "html" {
		key := rest
		if key == "" {
			p.serveWrap(w, r, "html", path.Base(pg.Path), nil)
			return
		}
		n, ok := pg.Files[key]
		if !ok {
			previewNothing(w)
			return
		}
		b, ct, ok := read(n)
		if !ok {
			previewNothing(w)
			return
		}
		hd.Set("Content-Security-Policy", previewHTMLCSP)
		send(ct, b)
		return
	}
	switch {
	case rest == "":
		page, err := fs.ReadFile(p.Board, "share.html")
		if err != nil {
			previewNothing(w)
			return
		}
		cut := sharedDir(pg.Path, pg.Files)
		imgs := map[string]int{}
		for k, n := range pg.Files {
			if k != pg.Path {
				imgs[k[len(cut):]] = n
			}
		}
		meta := jsonString(map[string]any{"path": pg.Path[len(cut):], "images": imgs})
		out := strings.Replace(string(page), "__SHARE_MAP__", html.EscapeString(meta), 1)
		hd.Set("Content-Security-Policy", previewMDCSP)
		send("text/html; charset=utf-8", []byte(out))
	case rest == "doc.md":
		n, ok := pg.Files[pg.Path]
		b, _, got := read(n)
		if !ok || !got {
			previewNothing(w)
			return
		}
		send("text/plain; charset=utf-8", b)
	case strings.HasPrefix(rest, "f/"):
		ns := strings.TrimPrefix(rest, "f/")
		n, err := strconv.Atoi(ns)
		if err != nil || strconv.Itoa(n) != ns || n < 0 {
			previewNothing(w)
			return
		}
		b, ct, ok := read(n)
		if !ok {
			previewNothing(w)
			return
		}
		send(ct, b)
	default:
		previewNothing(w)
	}
}

// serveWrap is the page the board draws around the file, without its share group: the file itself is beside it under its
// own name, which is also what Raw opens.
func (p *Previews) serveWrap(w http.ResponseWriter, r *http.Request, kind, name string, text []byte) {
	if kind != "text" {
		text = nil
	}
	self := url.PathEscape(name)
	out := api.PagePreviewHTML(kind, name, text, "/p/_/", self, self, self, `data-kind="`+html.EscapeString(kind)+`"`, "") + `</body></html>`
	w.Header().Set("Content-Security-Policy", api.PagePreviewCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(out))
	}
}

// sharedDir is the folder every file of a snapshot sits under, with its slash, which a public page leaves out because
// it is where the files are on the machine.
func sharedDir(doc string, files map[string]int) string {
	dir := strings.Split(doc, "/")
	dir = dir[:len(dir)-1]
	for k := range files {
		d := strings.Split(k, "/")
		d = d[:len(d)-1]
		n := 0
		for n < len(dir) && n < len(d) && dir[n] == d[n] {
			n++
		}
		dir = dir[:n]
	}
	if len(dir) == 0 {
		return ""
	}
	return strings.Join(dir, "/") + "/"
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
