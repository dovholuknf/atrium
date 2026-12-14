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
func pageMarkdown(w http.ResponseWriter, src []byte, prefix, name, id, rel string, live, previews, markup bool) {
	b := prefix + pageBoardDir
	text := strings.ReplaceAll(string(src), "</", `<\/`)
	out := `<!doctype html><html lang="en"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1"><title>` + html.EscapeString(name) + `</title>` +
		`<link rel="stylesheet" href="` + b + `css/tokens.css"><link rel="stylesheet" href="` + b + `css/themes.css">` +
		`<link rel="stylesheet" href="` + b + `read.css">` +
		pageMarkdownStyle + `</head><body data-source="page"` + pagePreviewsAttr(previews, markup) + ` data-card="` + html.EscapeString(id) + `" data-path="` +
		html.EscapeString(rel) + `"><header><code>` + html.EscapeString(name) +
		`</code>` + pageMarkdownShare + pageMarkdownControls + `<a class="raw" href="?raw=1">Raw</a>` +
		`</header><article id="md" class="md"></article>` +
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

// pageMarkdownShare is read.html's share group, which readview.js fills against /v1/tasks/<card>/docshare on the page's
// own origin, which the hub routes to the room holding the card.
const pageMarkdownShare = `<span class="sharegrp" id="share-grp"></span>`

const pageMarkdownStyle = `<style>
html, body { height: auto; overflow: visible; }
html { overflow-y: scroll; }
body { display: block; min-height: 100%; margin: 0; background: var(--bg-1); color: var(--body); font: var(--read-fs)/1.5 var(--sans); }
header { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; padding: 12px 18px; border-bottom: 1px solid var(--stroke-dim);
  background: var(--shell-0); position: sticky; top: 0; z-index: 1; }
header code { font: var(--fs-sm)/1.4 var(--mono); color: var(--head); }
header .zoom:first-of-type { margin-left: auto; }
header .raw { color: var(--label); font-size: var(--fs-sm); }
.sharebtn {
  height: 24px; padding: 0 10px; border: 1px solid var(--stroke-dim); background: var(--chip);
  color: var(--label); border-radius: var(--r-sm); font: var(--fs-base) var(--sans); cursor: pointer;
}
.sharebtn:hover { background: var(--lift); color: var(--head); }
.sharebtn:disabled { opacity: .6; cursor: default; }
.sharegrp { display: inline-flex; align-items: center; gap: 8px; white-space: nowrap; flex: none; }
.sharegrp:empty { display: none; }
.sharegrp .go { background: var(--chip-accent); border-color: var(--chip-accent-stroke); color: var(--chip-accent-text); }
.sharenote { color: var(--dim); font-size: var(--fs-sm); }
.sharenote.bad { color: var(--warn); }
.sharegrp .help { display: inline-flex; align-items: center; justify-content: center; width: 16px; height: 16px; flex: none;
  box-sizing: border-box; border: 1px solid var(--stroke); border-radius: 50%; color: var(--label); cursor: help;
  font: 600 var(--fs-xxs)/1 var(--sans); }
.sharegrp .help:hover, .sharegrp .help:focus { border-color: var(--teal); color: var(--chip-accent-text); outline: none; }
.nowrap { display: inline-flex; align-items: center; gap: 8px; white-space: nowrap; }
.sharegrp.stack { flex: 1 0 100%; order: 10; flex-wrap: wrap; white-space: normal; }
.sharegrp.stack .nowrap { white-space: normal; min-width: 0; }
@media (max-width: 700px) { .sharegrp.stack { flex: 1 1 calc(100% - 130px); order: 0; min-width: 0; } }
.sharetip { position: fixed; z-index: 5; padding: 10px 12px; border: 1px solid var(--stroke); border-radius: var(--r-md);
  background: var(--shell-0); color: var(--body); font: var(--fs-sm)/1.5 var(--sans); box-shadow: var(--shadow-pop); }
.sharetip[hidden] { display: none; }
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
