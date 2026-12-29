//go:build integration

package api

import (
	"encoding/json"
	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func pageGet(s *Server, id, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/v1/tasks/"+id+"/page/"+path, nil)
	r.SetPathValue("id", id)
	r.SetPathValue("path", path)
	w := httptest.NewRecorder()
	s.servePage(w, r)
	return w
}

func TestAPageIsServedInlineInASandboxWithItsRelativeAssets(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.MkdirAll(filepath.Join(work, "mock"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "mock", "a.html"), []byte("<script src=b.js></script>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "mock", "b.js"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}

	w := pageGet(s, task.ID, "mock/a.html")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") ||
		strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("page = %d %v", w.Code, w.Header())
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox ") || strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("csp = %q", csp)
	}
	if w := pageGet(s, task.ID, "mock/b.js"); w.Code != http.StatusOK {
		t.Fatalf("asset = %d", w.Code)
	}
}

func TestAPageCannotLeaveTheCard(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.html"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(work, "link")); err != nil {
		t.Skip("no symlinks")
	}
	for _, p := range []string{"../" + filepath.Base(outside) + "/secret.html", "link/secret.html", "/etc/hosts", outside + "/secret.html"} {
		if w := pageGet(s, task.ID, p); w.Code != http.StatusForbidden {
			t.Fatalf("%q answered %d", p, w.Code)
		}
	}
	if w := pageGet(s, task.ID, "nope.html"); w.Code != http.StatusNotFound {
		t.Fatalf("missing answered %d", w.Code)
	}
}

func TestAFolderOpensItsLoneHTMLWithRootLinksPutBackUnderThePrefixAndTheBoardCSS(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	dir := filepath.Join(work, "mock")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mock.html"),
		[]byte(`<link rel="stylesheet" href="/css/tokens.css"><link rel="stylesheet" href="/mock.css"><script src="mock.js"></script>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mock.css"), []byte("a{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	get := func(p, prefix string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/page/"+p+"?v=1", nil)
		r.SetPathValue("id", task.ID)
		r.SetPathValue("path", p)
		r.Header.Set(PagePrefixHeader, prefix)
		w := httptest.NewRecorder()
		s.servePage(w, r)
		return w
	}
	pre := "/room/r/" + task.ID + "/files/"
	if w := get("mock", pre); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != pre+"mock/?v=1" {
		t.Fatalf("folder without slash = %d %q", w.Code, w.Header().Get("Location"))
	}
	w := get("mock/", pre)
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("folder = %d %q", w.Code, body)
	}
	if !strings.Contains(body, `href="`+pre+`_board/css/tokens.css"`) || !strings.Contains(body, `href="`+pre+`mock/mock.css"`) {
		t.Fatalf("links not put under the prefix: %q", body)
	}
	if w := get("_board/css/tokens.css", pre); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "sandbox ") {
		t.Fatalf("board css = %d", w.Code)
	}
	if w := get("_board/../../etc/hosts", pre); w.Code != http.StatusNotFound {
		t.Fatalf("board escape = %d", w.Code)
	}
}

func TestAMarkdownFileIsDrawnAsAPageAndRawIsKept(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "n.md"), []byte("# Hi</script>"), 0o644); err != nil {
		t.Fatal(err)
	}
	get := func(q string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/page/n.md"+q, nil)
		r.SetPathValue("id", task.ID)
		r.SetPathValue("path", "n.md")
		r.Header.Set(PagePrefixHeader, "/room/r/"+task.ID+"/files/")
		w := httptest.NewRecorder()
		s.servePage(w, r)
		return w
	}
	w := get("")
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "vendor/marked.js") ||
		strings.Contains(w.Body.String(), "# Hi</script>") {
		t.Fatalf("not drawn: %q", w.Body.String())
	}
	for _, want := range []string{`id="width"`, `data-width="narrow"`, `data-width="wide"`, `data-width="full"`, `id="zoom-up"`,
		"_board/readview.js", "_board/read.css"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("the page has no %s", want)
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") ||
		!strings.Contains(csp, "script-src 'self' 'sha256-") {
		t.Errorf("csp = %q", csp)
	}
	for _, f := range []string{"_board/readview.js", "_board/read.css"} {
		if w := pageVia(s, task.ID, f); w.Code != http.StatusOK {
			t.Errorf("%s = %d", f, w.Code)
		}
	}
	if w := get("?raw=1"); w.Body.String() != "# Hi</script>" {
		t.Fatalf("raw = %q", w.Body.String())
	}
}

// With default-src 'none' an EventSource to its own file is blocked.
func TestAMarkdownPagesPolicyAllowsItsWatchStream(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "n.md"), []byte("# Hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/page/n.md", nil)
	r.SetPathValue("id", task.ID)
	r.SetPathValue("path", "n.md")
	r.Header.Set(PagePrefixHeader, "/room/r/"+task.ID+"/files/")
	r.Header.Set(PreviewLiveHeader, "1")
	w := httptest.NewRecorder()
	s.servePage(w, r)
	if !strings.Contains(w.Body.String(), pageWatchTag) {
		t.Fatalf("the live page has no watcher: %q", w.Body.String())
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self'") {
		t.Errorf("csp = %q", csp)
	}
}

func pageVia(s *Server, id, p string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/v1/tasks/"+id+"/page/"+p, nil)
	r.SetPathValue("id", id)
	r.SetPathValue("path", p)
	r.Header.Set(PagePrefixHeader, "/room/r/"+id+"/files/")
	w := httptest.NewRecorder()
	s.servePage(w, r)
	return w
}

// The .md page in a browser: each width keeps a wide table inside the text column, and the width is the reader's key.
func TestTheMarkdownPageKeepsAWideTableInTheTextColumnAtEveryWidth(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "node_modules", "playwright")); err != nil {
		t.Skip("playwright is not installed: npm install")
	}
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	cell := strings.Repeat("the quick brown fox jumps over the lazy dog ", 2)
	doc := "# Wide table\n\nA paragraph of prose that stays a readable column.\n\n| a | b | c | d |\n| - | - | - | - |\n"
	for i := 0; i < 4; i++ {
		doc += "| item | " + cell + " | " + cell + " | " + strings.Repeat("k", 120) + " |\n"
	}
	doc += "\n```\n" + strings.Repeat("x", 400) + "\n```\n\nAfter.\n"
	if err := os.WriteFile(filepath.Join(work, "doc.md"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	script := `
const { chromium } = require("playwright");
(async () => {
  const b = await chromium.launch();
  const out = [];
  try {
    const p = await b.newPage({ viewport: { width: 2400, height: 900 } });
    const errs = [];
    p.on("pageerror", e => errs.push(String(e)));
    await p.goto(process.env.URL);
    await p.evaluate(() => localStorage.setItem("atrium.readwidth", "wide"));
    await p.reload();
    await p.waitForSelector("#md table");
    out.push("stored=" + (await p.evaluate(() => document.documentElement.dataset.width)));
    for (const w of ["narrow", "wide", "full"]) {
      await p.click('#width button[data-width="' + w + '"]');
      const r = await p.evaluate(() => {
        const W = s => Math.round(document.querySelector("#md " + s).getBoundingClientRect().width);
        const L = s => Math.round(document.querySelector("#md " + s).getBoundingClientRect().left);
        return { w: document.documentElement.dataset.width, key: localStorage.getItem("atrium.readwidth"),
          para: W("p"), table: W("table"), pre: W("pre"), lefts: [L("p"), L("table"), L("pre")].join(),
          scrolls: document.querySelector("#md table").scrollWidth > document.querySelector("#md table").clientWidth };
      });
      out.push(JSON.stringify(r));
      if (process.env.SHOTS) await p.screenshot({ path: process.env.SHOTS + "/mdpage-" + w + ".png" });
    }
    out.push("errors=" + errs.length + " " + errs.join(" | "));
  } finally { await b.close(); }
  console.log(out.join("\n"));
})().catch(e => { console.error(e); process.exit(1); });
`
	cmd := exec.Command(node, "-e", script)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "URL="+srv.URL+"/room/r1/"+task.ID+"/files/doc.md", "SHOTS="+os.Getenv("MD_SHOTS"))
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, got)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 5 || lines[0] != "stored=wide" || !strings.HasPrefix(lines[4], "errors=0") {
		t.Fatalf("the page did not take the reader's stored width, or threw:\n%s", got)
	}
	paras := map[string]int{}
	for i, w := range []string{"narrow", "wide", "full"} {
		var r struct {
			W, Key, Lefts    string
			Para, Table, Pre int
			Scrolls          bool
		}
		if err := json.Unmarshal([]byte(lines[i+1]), &r); err != nil {
			t.Fatal(err)
		}
		if r.W != w || r.Key != w {
			t.Errorf("%s: width %q, stored %q", w, r.W, r.Key)
		}
		if r.Table > r.Para || r.Pre > r.Para || w == "narrow" && !r.Scrolls {
			t.Errorf("%s: the table or code is wider than the text, or does not scroll: %s", w, lines[i+1])
		}
		if l := strings.Split(r.Lefts, ","); l[0] != l[1] || l[0] != l[2] {
			t.Errorf("%s: the text, table and code are not one column: %s", w, r.Lefts)
		}
		paras[w] = r.Para
	}
	if paras["narrow"] > 52*16+2 || paras["wide"] > 84*16+2 || paras["wide"] <= paras["narrow"] || paras["full"] <= paras["wide"] {
		t.Errorf("the measures are not the reader's: %v", paras)
	}
}

const mdCommentsDoc = "<!-- REVIEW NOTES\nsecret\n-->\n\ntext <!-- inline hid --> after <b>x</b>\n\n<!-- unclosed tail"

func mdCommentsCheck(t *testing.T, script string) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	marked, err := filepath.Abs(filepath.Join("web", "vendor", "marked.js"))
	if err != nil {
		t.Fatal(err)
	}
	pre := "globalThis.window = globalThis;\nglobalThis.marked = require(" + strconv.Quote(filepath.ToSlash(marked)) + ");\n" +
		"globalThis.DOMPurify = { sanitize: (s) => s };\nconst DOC = " + strconv.Quote(mdCommentsDoc) + ";\n"
	out, err := exec.Command(node, "-e", pre+script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got := string(out)
	for _, bad := range []string{"REVIEW", "secret", "hid", "unclosed", "&lt;!--", "<!--"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q is shown: %s", bad, got)
		}
	}
	if !strings.Contains(got, "&lt;b&gt;x&lt;/b&gt;") || !strings.Contains(got, "after") {
		t.Errorf("other raw HTML is not escaped text: %s", got)
	}
}

func TestThePageMarkdownHidesCommentsAndEscapesOtherHTML(t *testing.T) {
	t.Parallel()
	body := strings.TrimSuffix(strings.TrimPrefix(pageMarkdownScript, "<script>"), "</script>")
	mdCommentsCheck(t, `const md = {};
globalThis.document = { getElementById: (id) => id === "src" ? { textContent: DOC } : md };
`+body+`
console.log(md.innerHTML);
`)
}

func TestTheReadViewHidesCommentsAndEscapesOtherHTML(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile(filepath.Join("web", "read.js"))
	if err != nil {
		t.Fatal(err)
	}
	mdCommentsCheck(t, `globalThis.document = { body: null, getElementById: () => null };
globalThis.DOMParser = class { parseFromString(s) { return { body: { innerHTML: s.replace("<!doctype html><body>", ""), querySelectorAll: () => [] } }; } };
`+string(src)+`
console.log(renderMarkdown(DOC, "id", "a.md"));
`)
}

func TestHumanBaseAnswersTheSeenHostAndNothingBeforeOne(t *testing.T) {
	s, _, _ := fileServer(t)
	seenhost.Reset()
	t.Cleanup(seenhost.Reset)
	ask := func() string {
		w := httptest.NewRecorder()
		s.humanBase(w, httptest.NewRequest("GET", "/v1/human-base", nil))
		return strings.TrimSpace(w.Body.String())
	}
	if got := ask(); got != `{"base":""}` {
		t.Fatalf("before a host was seen: %s", got)
	}
	r := httptest.NewRequest("POST", "http://atrium.ziti/v1/x", nil)
	r.Header.Set("Sec-Fetch-Mode", "cors")
	seenhost.Note(r)
	if got := ask(); got != `{"base":"http://atrium.ziti"}` {
		t.Fatalf("after a host was seen: %s", got)
	}
}

func TestTheRoomServesACardLinkOnItsOwnPortAndAcceptsAWorkPrefix(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.MkdirAll(filepath.Join(work, "mock"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "mock", "a.html"), []byte("<p>hi</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"mock/a.html", filepath.Base(work) + "/mock/a.html"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/room/r1/"+task.ID+"/files/"+p, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<p>hi</p>") {
			t.Errorf("%s answered %d %q", p, w.Code, w.Body.String())
		}
	}
}

func TestAPageIsReachedByTheCardsHandleOrAliasAndANameNoCardHasIsRefused(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := st.SetAlias(task.ID, "mocks"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "a.html"), []byte("<p>hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	get := func(seg string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/room/r/"+seg+"/files/a.html", nil)
		r.SetPathValue("room", "r")
		r.SetPathValue("id", seg)
		r.SetPathValue("path", "a.html")
		w := httptest.NewRecorder()
		s.serveRoomPage(w, r)
		return w
	}
	for _, seg := range []string{task.ID, "files", "mocks", "@mocks"} {
		if w := get(seg); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<p>hi") {
			t.Fatalf("%q answered %d %s", seg, w.Code, w.Body.String())
		}
	}
	if w := get("nobody"); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "<p>hi") {
		t.Fatalf("an unknown name answered %d %s", w.Code, w.Body.String())
	}
}

func TestTheRoomLinkNamesTheCardOnlyWhenNameLinksIsOn(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	s.Room = "r1"
	task := cardIn(t, st, work)
	link := func() string {
		r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/link?path=a.html", nil)
		r.SetPathValue("id", task.ID)
		w := httptest.NewRecorder()
		s.getLink(w, r)
		return w.Body.String()
	}
	if got := link(); !strings.Contains(got, "/room/r1/"+task.ID+"/files/a.html") {
		t.Fatalf("off: %s", got)
	}
	if err := st.SetSetting(SettingNameLinks, "on"); err != nil {
		t.Fatal(err)
	}
	if got := link(); !strings.Contains(got, "/room/r1/files/files/a.html") {
		t.Fatalf("on: %s", got)
	}
}

func TestTheRoomLinkAnswersTheCardsTerminalLinkForCard(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	s.Room = "r1"
	task := cardIn(t, st, work)
	r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/link?card=1", nil)
	r.SetPathValue("id", task.ID)
	w := httptest.NewRecorder()
	s.getLink(w, r)
	if got := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(got, "/r1/terminal/"+task.WireName+`"`) {
		t.Fatalf("%d %s", w.Code, got)
	}
}

func TestTheMarkdownPageHasSharePubliclyAndTheSnapshotPageDoesNot(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "n.md"), []byte("# Hi\n\n![p](img/a.png)"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := pageVia(s, task.ID, "n.md")
	for _, want := range []string{`id="share-grp"`, `data-source="page"`, `data-card="` + task.ID + `"`, `data-path="n.md"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("the page has no %s", want)
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self'") {
		t.Errorf("csp = %q", csp)
	}
	snap, err := web.ReadFile("web/share.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(snap), "share-grp") {
		t.Error("the snapshot page has the share button")
	}
	rv := pageVia(s, task.ID, "_board/readview.js").Body.String()
	if !strings.Contains(rv, `"/v1/tasks/" + encodeURIComponent(id) + "/docshare"`) {
		t.Error("the share is not asked of the origin's root by the card id")
	}
}

func pageBar(s *Server, id, p, dest string, flag bool) *httptest.ResponseRecorder {
	p, q, _ := strings.Cut(p, "?")
	r := httptest.NewRequest("GET", "/v1/tasks/"+id+"/page/"+p+"?"+q, nil)
	r.SetPathValue("id", id)
	r.SetPathValue("path", p)
	r.Header.Set(PagePrefixHeader, "/room/r/"+id+"/files/")
	if dest != "" {
		r.Header.Set("Sec-Fetch-Dest", dest)
	}
	if flag {
		r.Header.Set(PreviewsHeader, "1")
	}
	w := httptest.NewRecorder()
	s.servePage(w, r)
	return w
}

func TestEveryPreviewKindOpensUnderTheShareBarOnlyWithTheFlagAndOnlyAsTheTopDocument(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.MkdirAll(filepath.Join(work, "m"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "m", "index.html"), []byte("<p>page</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "r.pdf"), []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "c.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "b.log"), []byte("<b>a & b</b>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "x.bin"), []byte("bin"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ path, want string }{
		{"m/index.html", `<iframe class="pageframe" src="./index.html?__frame=1"`},
		{"m/", `<iframe class="pageframe" src="./?__frame=1"`},
		{"r.pdf", `src="/v1/tasks/` + task.ID + `/files/view?path=r.pdf"`},
		{"c.png", `<img class="pic" src="./c.png?__frame=1"`},
		{"b.log", `<pre class="text">&lt;b&gt;a &amp; b&lt;/b&gt;</pre>`},
	} {
		w := pageBar(s, task.ID, c.path, "document", true)
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, c.want) || !strings.Contains(body, `id="share-grp"`) ||
			!strings.Contains(body, `_board/readview.js`) {
			t.Errorf("%s: %d %q", c.path, w.Code, body)
		}
		if csp := w.Header().Get("Content-Security-Policy"); csp != pagePreviewCSP {
			t.Errorf("%s: csp = %q", c.path, csp)
		}
		off := pageBar(s, task.ID, c.path, "document", false)
		if strings.HasPrefix(c.path, "m/") {
			// An html page keeps its wrapper for the verdict bar, with no share group.
			if b := off.Body.String(); strings.Contains(b, "share-grp") || strings.Contains(b, "data-previews") ||
				!strings.Contains(b, c.want) || !strings.Contains(b, "_board/js/verdict.js") {
				t.Errorf("%s with the flag off: %q", c.path, b)
			}
			off = pageBar(s, task.ID, c.path, "iframe", false)
		} else if strings.Contains(body, "js/verdict.js") {
			t.Errorf("%s has the verdict bar", c.path)
		}
		for _, raw := range []*httptest.ResponseRecorder{off,
			pageBar(s, task.ID, c.path, "iframe", true), pageBar(s, task.ID, c.path, "image", true), pageBar(s, task.ID, c.path, "", true)} {
			if strings.Contains(raw.Body.String(), "share-grp") || !strings.HasPrefix(raw.Header().Get("Content-Security-Policy"), "sandbox") {
				t.Errorf("%s: a raw open drew the bar: %q", c.path, raw.Body.String())
			}
		}
	}
	if w := pageBar(s, task.ID, "m/index.html?raw=1", "document", true); strings.Contains(w.Body.String(), "share-grp") {
		t.Error("?raw=1 drew the bar")
	}
	if w := pageBar(s, task.ID, "x.bin", "document", true); strings.Contains(w.Body.String(), "share-grp") {
		t.Error("a file with no preview drew the bar")
	}
	if w := pageBar(s, task.ID, "m/", "document", true); !strings.Contains(w.Body.String(), `data-path="m/index.html"`) {
		t.Errorf("a folder shares the wrong file: %q", w.Body.String())
	}
}

func TestAPlainHttpBrowserWithNoSecFetchHeadersStillGetsTheBarAndTheFrameHelper(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "p.html"), []byte("<html><body><p>page</p></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "p.css"), []byte("p{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "c.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	open := func(p, accept string) string {
		p, q, _ := strings.Cut(p, "?")
		r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/page/"+p+"?"+q, nil)
		r.SetPathValue("id", task.ID)
		r.SetPathValue("path", p)
		r.Header.Set(PagePrefixHeader, "/room/r/"+task.ID+"/files/")
		r.Header.Set(PreviewsHeader, "1")
		r.Header.Set(MarkupHeader, "1")
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		w := httptest.NewRecorder()
		s.servePage(w, r)
		return w.Body.String()
	}
	nav := "text/html,application/xhtml+xml,*/*;q=0.8"
	if body := open("p.html", nav); !strings.Contains(body, "share-grp") || !strings.Contains(body, `src="./p.html?__frame=1"`) {
		t.Errorf("a navigation got no bar: %q", body)
	}
	if body := open("c.png", nav); !strings.Contains(body, "share-grp") {
		t.Errorf("an image navigation got no bar: %q", body)
	}
	frame := open("p.html?__frame=1", nav)
	if strings.Contains(frame, "share-grp") || !strings.Contains(frame, "pagemarkframe.js") {
		t.Errorf("the marked frame is not the page with the helper: %q", frame)
	}
	rv := pageVia(s, task.ID, "_board/readview.js").Body.String()
	if !strings.Contains(rv, "window.self !== window.top") || !strings.Contains(rv, `"__frame"`) || !strings.Contains(rv, "h.hidden = true") {
		t.Error("a wrapper that finds itself in a frame does not ask again with the marker")
	}
	for _, c := range []struct{ p, accept string }{{"p.html", "*/*"}, {"p.html", ""}, {"p.css", "text/css,*/*;q=0.1"}, {"c.png", "image/avif,image/*,*/*;q=0.8"}, {"p.html?raw=1", nav}} {
		if body := open(c.p, c.accept); strings.Contains(body, "share-grp") || strings.Contains(body, "pagemarkframe.js") {
			t.Errorf("%v was wrapped or marked: %q", c, body)
		}
	}
}

func TestAPreviewFrameCarriesTheMarkUpHelperOnlyWithBothFlagsAndOnlyInTheFrame(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "p.html"), []byte("<html><body><p>page</p></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "p.css"), []byte("p{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	open := func(p, dest string, previews, markup bool) string {
		r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/page/"+p, nil)
		r.SetPathValue("id", task.ID)
		r.SetPathValue("path", p)
		r.Header.Set(PagePrefixHeader, "/room/r/"+task.ID+"/files/")
		if dest != "" {
			r.Header.Set("Sec-Fetch-Dest", dest)
		}
		if previews {
			r.Header.Set(PreviewsHeader, "1")
		}
		if err := st.SetSetting(boardflags.Setting, map[bool]string{true: `{"markup":true}`, false: `{}`}[markup]); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.servePage(w, r)
		return w.Body.String()
	}
	tag := `<script src="/room/r/` + task.ID + `/files/_board/js/pagemarkframe.js"></script></body>`
	if body := open("p.html", "iframe", true, true); !strings.Contains(body, tag) {
		t.Errorf("the frame has no helper before </body>: %q", body)
	}
	for _, c := range []struct {
		path, dest       string
		previews, markup bool
	}{{"p.html", "iframe", true, false}, {"p.html", "iframe", false, true}, {"p.html", "", true, true},
		{"p.html", "document", true, true}, {"p.css", "iframe", true, true}} {
		if body := open(c.path, c.dest, c.previews, c.markup); strings.Contains(body, "pagemarkframe") {
			t.Errorf("%s as %q, previews %v, markup %v: the helper is in %q", c.path, c.dest, c.previews, c.markup, body)
		}
	}
}

// A board on the room with no hub sets the room's own flags, and its pages read them with no header from anybody.
func TestARoomWithNoHubDrawsTheShareBarFromItsOwnFlags(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "a.html"), []byte("<p>x</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	open := func() string {
		r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/page/a.html", nil)
		r.SetPathValue("id", task.ID)
		r.SetPathValue("path", "a.html")
		r.Header.Set(PagePrefixHeader, "/room/r/"+task.ID+"/files/")
		r.Header.Set("Sec-Fetch-Dest", "document")
		w := httptest.NewRecorder()
		s.servePage(w, r)
		return w.Body.String()
	}
	if strings.Contains(open(), "share-grp") {
		t.Fatal("the bar is drawn with no flag set")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/v1/flags", strings.NewReader(`{"flags":{"previews":true,"markup":true}}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("the PUT answered %d %q", w.Code, w.Body)
	}
	if body := open(); !strings.Contains(body, `id="share-grp"`) || !strings.Contains(body, `data-markup="1"`) {
		t.Fatalf("the room's own flags did not draw the bar: %q", body)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/flags", nil))
	if !strings.Contains(w.Body.String(), `"previews":true`) || !strings.Contains(w.Body.String(), `"set":true`) {
		t.Fatalf("the room read its flags back as %q", w.Body)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/v1/flags", strings.NewReader(`{"flags":{"no good":true}}`)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("a bad flag name answered %d", w.Code)
	}
}

func TestAPageAssetIsCacheableAndAnswers304WhileThePageStaysNoStore(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "a.html"), []byte("<p>x</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "b.js"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}

	if cc := pageGet(s, task.ID, "a.html").Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("page cache = %q", cc)
	}
	w := pageGet(s, task.ID, "b.js")
	etag := w.Header().Get("ETag")
	if cc := w.Header().Get("Cache-Control"); etag == "" || !strings.Contains(cc, "max-age") {
		t.Fatalf("asset = %q %q", cc, etag)
	}
	r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/page/b.js", nil)
	r.SetPathValue("id", task.ID)
	r.SetPathValue("path", "b.js")
	r.Header.Set("If-None-Match", etag)
	w2 := httptest.NewRecorder()
	s.servePage(w2, r)
	if w2.Code != http.StatusNotModified {
		t.Fatalf("revalidate = %d", w2.Code)
	}
}

func TestACachedPageCSSVariesOnHowItIsOpened(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "a.css"), []byte("p{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := pageGet(s, task.ID, "a.css")
	if !strings.Contains(w.Header().Get("Cache-Control"), "max-age") || !strings.Contains(w.Header().Get("Vary"), "Sec-Fetch-Dest") {
		t.Fatalf("css = %v", w.Header())
	}
}

func TestAFilePageCarriesTheServersPreviewsAnswerForTheOriginsOwnStorage(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "n.md"), []byte("# Hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "b.log"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pageVia(s, task.ID, "n.md").Body.String(), "data-previews") {
		t.Error("a page drawn with previews off says they are on")
	}
	r := httptest.NewRequest("GET", "/v1/tasks/"+task.ID+"/page/n.md", nil)
	r.SetPathValue("id", task.ID)
	r.SetPathValue("path", "n.md")
	r.Header.Set(PagePrefixHeader, "/room/r/"+task.ID+"/files/")
	r.Header.Set(PreviewsHeader, "1")
	w := httptest.NewRecorder()
	s.servePage(w, r)
	if !strings.Contains(w.Body.String(), `data-previews="1"`) {
		t.Errorf("the .md page does not carry the flag: %q", w.Body.String())
	}
	if !strings.Contains(pageBar(s, task.ID, "b.log", "document", true).Body.String(), `data-previews="1"`) {
		t.Error("a preview page does not carry the flag")
	}
	rv := pageVia(s, task.ID, "_board/readview.js").Body.String()
	if !strings.Contains(rv, `previews: d.previews === "1"`) || strings.Contains(rv, "localStorage.getItem(\"atrium.flags\")") {
		t.Error("readview.js ignores the server's answer")
	}
}
