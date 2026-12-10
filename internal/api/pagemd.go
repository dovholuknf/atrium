package api

import (
	"crypto/sha256"
	"encoding/base64"
	"html"
	"net/http"
	"strconv"
	"strings"
)

// pageMarkdown draws a card's .md file as the board's own markdown view does, from the board's marked and purify. The
// source rides in an inert text block, and raw HTML in it is shown as text, as read.js does.
func pageMarkdown(w http.ResponseWriter, src []byte, prefix, name string, live bool) {
	b := prefix + pageBoardDir
	text := strings.ReplaceAll(string(src), "</", `<\/`)
	out := `<!doctype html><html lang="en"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1"><title>` + html.EscapeString(name) + `</title>` +
		`<link rel="stylesheet" href="` + b + `css/tokens.css"><link rel="stylesheet" href="` + b + `css/themes.css">` +
		`<link rel="stylesheet" href="` + b + `read.css">` +
		pageMarkdownStyle + `</head><body><header><code>` + html.EscapeString(name) +
		`</code>` + pageMarkdownControls + `<a class="raw" href="?raw=1">Raw</a></header><article id="md" class="md"></article>` +
		`<script id="src" type="text/plain">` + text + `</script>` +
		`<script src="` + b + `vendor/marked.js"></script><script src="` + b + `vendor/purify.js"></script>` +
		pageMarkdownScript + `<script src="` + b + `readview.js"></script>`
	if live {
		out += pageWatchTag
	}
	out += `</body></html>`
	w.Header().Set("Content-Security-Policy", pageMarkdownCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.Write([]byte(out))
}

// pageMarkdownCSP takes the page out of the sandbox so readview.js shares the read views' keys in localStorage. It is
// read.html's policy: the document is sanitised, and no script runs but the board's files and the one inline below.
var pageMarkdownCSP = func() string {
	sum := sha256.Sum256([]byte(strings.TrimSuffix(strings.TrimPrefix(pageMarkdownScript, "<script>"), "</script>")))
	return "default-src 'none'; script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; " +
		"style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'"
}()

// pageMarkdownControls are read.html's text size and width buttons, which readview.js drives.
const pageMarkdownControls = `<span class="zoom" title="Text size for every read tab. Ctrl+= bigger, Ctrl+- smaller, Ctrl+0 reset.">` +
	`<button id="zoom-down" type="button" aria-label="smaller text">A&minus;</button><span class="val" id="zoom-val"></span>` +
	`<button id="zoom-up" type="button" aria-label="bigger text">A+</button></span>` +
	`<span class="zoom" id="width" role="group" title="Reading width for every read tab.">` +
	`<button type="button" data-width="narrow" aria-label="narrow column">Narrow</button>` +
	`<button type="button" data-width="wide" aria-label="wide column">Wide</button>` +
	`<button type="button" data-width="full" aria-label="the whole window">Full</button></span>`

const pageMarkdownStyle = `<style>
html, body { height: auto; overflow: visible; }
html { overflow-y: scroll; }
body { display: block; min-height: 100%; margin: 0; background: var(--bg-1); color: var(--body); font: var(--read-fs)/1.5 var(--sans); }
header { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; padding: 12px 18px; border-bottom: 1px solid var(--stroke-dim);
  background: var(--shell-0); position: sticky; top: 0; z-index: 1; }
header code { font: var(--fs-sm)/1.4 var(--mono); color: var(--head); }
header .zoom:first-of-type { margin-left: auto; }
header .raw { color: var(--label); font-size: var(--fs-sm); }
</style>`

const pageMarkdownScript = `<script>
(function () {
  var r = new marked.Renderer();
  r.html = function (h) {
    var s = (typeof h === "string" ? h : (h && (h.text || h.raw)) || "").replace(/<!--(?:-?>|[\s\S]*?(?:-->|$))/g, "");
    return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  };
  var dirty = marked.parse(document.getElementById("src").textContent, { gfm: true, breaks: false, renderer: r, async: false });
  document.getElementById("md").innerHTML = DOMPurify.sanitize(dirty, {
    USE_PROFILES: { html: true },
    FORBID_TAGS: ["style", "form", "input", "button", "textarea", "select", "iframe", "object", "embed", "svg", "math", "link", "meta", "base"],
    FORBID_ATTR: ["style", "srcset", "formaction"], ALLOW_DATA_ATTR: false
  });
})();
</script>`
