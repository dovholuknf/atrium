package api

import (
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// PreviewsHeader is how the hub tells a room the browser has the `previews` experimental flag on.
const PreviewsHeader = "X-Atrium-Previews"

// previewsCookie is set by the board while its `previews` flag is on, so the room knows to draw the share bar.
const previewsCookie = "atrium_previews"

// MarkupHeader is how the hub tells a room the browser has the `markup` experimental flag on.
const MarkupHeader = "X-Atrium-Markup"

// markupCookie is set by the board while its `markup` flag is on, so the room puts the mark-up helper in a preview's frame.
const markupCookie = "atrium_markup"

func (s *Server) markupOn(r *http.Request) bool {
	if r.Header.Get(MarkupHeader) == "1" {
		return true
	}
	c, err := r.Cookie(markupCookie)
	return err == nil && c.Value == "1"
}

// pagePreviewsAttr puts the server's answer on the page, because the board's localStorage flag is per origin.
func pagePreviewsAttr(on bool) string {
	if on {
		return ` data-previews="1"`
	}
	return ""
}

func (s *Server) previewsOn(r *http.Request) bool {
	if r.Header.Get(PreviewsHeader) == "1" {
		return true
	}
	c, err := r.Cookie(previewsCookie)
	return err == nil && c.Value == "1"
}

var pageTextExts = map[string]bool{
	".txt": true, ".log": true, ".csv": true, ".tsv": true, ".json": true, ".jsonl": true, ".yaml": true, ".yml": true,
	".toml": true, ".ini": true, ".conf": true, ".xml": true, ".diff": true, ".patch": true, ".sql": true, ".sh": true,
	".ps1": true, ".py": true, ".go": true, ".js": true, ".ts": true, ".css": true,
}

// PageKind is what a card's file opens as at its /files/ link and on a public share: md, html, pdf, image, text, or ""
// for a file with no preview of its own.
func PageKind(ext string) string {
	ext = strings.ToLower(ext)
	switch {
	case ext == ".md" || ext == ".markdown":
		return "md"
	case ext == ".html" || ext == ".htm":
		return "html"
	case ext == ".pdf":
		return "pdf"
	case ext == ".svg":
		return "image"
	case pageTextExts[ext]:
		return "text"
	}
	if _, ok := viewImageTypes[ext]; ok {
		return "image"
	}
	return ""
}

// pageWantsBar is a top-level open of the file, the only one the bar is drawn for: a frame, an <img> or a fetch of the
// same address gets the file as it is, and so does a browser that does not say.
func pageWantsBar(r *http.Request) bool {
	q := r.URL.Query()
	if q.Get("raw") == "1" || q.Get(pageFrameParam) == "1" {
		return false
	}
	if d := r.Header.Get("Sec-Fetch-Dest"); d != "" {
		return d == "document"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// pageFrameParam marks the wrapper's own frame or <img> request, because a browser sends no Sec-Fetch-Dest to a plain
// http origin such as http://atrium.ziti.
const pageFrameParam = "__frame"

// pageFramed is whether the request is the wrapper's frame, by its marker or by the browser saying so.
func pageFramed(r *http.Request) bool {
	return r.URL.Query().Get(pageFrameParam) == "1" || r.Header.Get("Sec-Fetch-Dest") == "iframe"
}

// pageTextCap is as much of a text file as the bar's page draws. The rest is Raw.
const pageTextCap = 1 << 20

const pagePreviewCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"frame-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'"

// PagePreviewCSP is the policy PagePreviewHTML's page is served under.
const PagePreviewCSP = pagePreviewCSP

// pagePreview is a card's html, pdf, image or text file under read.html's header and its share group. The file itself is
// drawn below it as the browser would: an html page in a frame of its own, so nothing of its layout changes.
func pagePreview(w http.ResponseWriter, r *http.Request, kind string, text []byte, prefix, name, id, rel string, folder, live bool) {
	b := prefix + pageBoardDir
	self := "./"
	if !folder {
		self += url.PathEscape(name)
	}
	if r.URL.RawQuery != "" {
		self += "?" + r.URL.RawQuery
	}
	raw := self + "?raw=1"
	frame := self + "?" + pageFrameParam + "=1"
	if r.URL.RawQuery != "" {
		raw = self + "&raw=1"
		frame = self + "&" + pageFrameParam + "=1"
	}
	pdf := `/v1/tasks/` + url.PathEscape(id) + `/files/view?path=` + url.QueryEscape(rel)
	attrs := `data-source="page"` + pagePreviewsAttr(true) + ` data-kind="` + html.EscapeString(kind) + `" data-card="` + html.EscapeString(id) + `" data-path="` +
		html.EscapeString(rel) + `"`
	out := PagePreviewHTML(kind, name, text, b, raw, frame, pdf, attrs, pageMarkdownShare)
	if live && kind != "html" {
		out += pageWatchTag
	}
	out += `</body></html>`
	w.Header().Set("Content-Security-Policy", pagePreviewCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.Write([]byte(out))
}

// PagePreviewHTML is the page a card's html, pdf, image or text file opens as, up to its closing tags, so a public copy
// draws the same page from the same parts. board is where the board's css and readview.js are, share the share group.
func PagePreviewHTML(kind, name string, text []byte, board, raw, frame, pdf, attrs, share string) string {
	controls := ""
	var body string
	switch kind {
	case "html":
		body = `<iframe class="pageframe" src="` + html.EscapeString(frame) + `" title="` + html.EscapeString(name) + `"></iframe>`
	case "pdf":
		body = `<iframe class="pdf" src="` + html.EscapeString(pdf) + `" title="the PDF"></iframe>`
	case "image":
		body = `<img class="pic" src="` + html.EscapeString(frame) + `" alt="` + html.EscapeString(name) + `">`
	default:
		controls = pageMarkdownControls[:strings.Index(pageMarkdownControls, `<span class="zoom" id="width"`)]
		cut := ""
		if len(text) > pageTextCap {
			text = text[:pageTextCap]
			cut = `<div class="cut">Only the first megabyte is shown. <a href="` + html.EscapeString(raw) + `">Raw</a> has all of it.</div>`
		}
		body = cut + `<pre class="text">` + html.EscapeString(string(text)) + `</pre>`
	}
	return `<!doctype html><html lang="en" class="kind-` + html.EscapeString(kind) + `"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1"><title>` + html.EscapeString(name) + `</title>` +
		`<link rel="stylesheet" href="` + html.EscapeString(board) + `css/tokens.css"><link rel="stylesheet" href="` + html.EscapeString(board) + `css/themes.css">` +
		`<link rel="stylesheet" href="` + html.EscapeString(board) + `read.css">` + pageMarkdownStyle + pagePreviewStyle +
		`</head><body ` + attrs + `><header><code>` + html.EscapeString(name) + `</code>` + share + controls +
		`<a class="raw" href="` + html.EscapeString(raw) + `">Raw</a></header>` + body +
		`<script src="` + html.EscapeString(board) + `readview.js"></script>`
}

// pagePreviewFolder is whether the file was reached as its folder, so the frame asks for the folder again.
func pagePreviewFolder(want string) bool {
	return want == "." || strings.HasSuffix(want, "/")
}

const pagePreviewStyle = `<style>
header .raw { margin-left: auto; }
header .zoom ~ .raw { margin-left: 0; }
:root.kind-html, :root.kind-html body, :root.kind-pdf, :root.kind-pdf body { height: 100%; overflow: hidden; }
:root.kind-html body, :root.kind-pdf body { display: flex; flex-direction: column; }
header { flex: none; }
.pageframe, .pdf { position: relative; z-index: 1; flex: 1 1 auto; width: 100%; border: 0; display: block; }
.pageframe { background: #fff; }
.pic { position: relative; z-index: 1; display: block; max-width: calc(100% - 36px); margin: 18px auto; background: var(--shell-0); }
pre.text { position: relative; z-index: 1; margin: 0; padding: 18px; white-space: pre-wrap; word-break: break-word;
  font: calc(var(--read-fs) - 1px)/1.55 var(--mono); color: var(--head); tab-size: 4; }
.cut { padding: 6px 18px; border-bottom: 1px solid var(--stroke-dim); background: var(--warn-bg-soft); color: var(--warn); font-size: var(--fs-sm); }
.cut a { color: var(--head); }
</style>`
