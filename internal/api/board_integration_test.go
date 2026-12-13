//go:build integration

package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A comment written inside a template literal is not a comment to the
// JavaScript parser. A backtick in one ends the string.
//
// This has no dependencies and always runs, which is the point: it catches the
// exact mistake that has now been made three times in one file.
func TestNoBacktickInMarkupComments(t *testing.T) {
	t.Parallel()
	for _, f := range scriptFiles(t) {
		for i, line := range strings.Split(f.body, "\n") {
			start := strings.Index(line, "<!--")
			if start < 0 {
				continue
			}
			rest := line[start:]
			if end := strings.Index(rest, "-->"); end >= 0 {
				rest = rest[:end]
			}
			if strings.Contains(rest, "`") {
				t.Errorf("js/%s:%d has a backtick inside a markup comment.\n"+
					"  %s\n"+
					"that comment is inside a template literal, so the backtick ends the string "+
					"and the whole page stops parsing. move the prose to a // comment outside "+
					"the literal, or use quotes.",
					f.name, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// The real check: hand the script to a parser.
//
// Skipped when node is absent rather than failed. This is a lint on a file Go
// does not build, and a machine without node can still work on the daemon. CI
// has node, so nothing reaches a tag unparsed.
func TestBoardScriptParses(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH, so the board's script cannot be parsed here")
	}
	files := scriptFiles(t)
	walk := walkScripts(t)

	// ONE NODE FOR ALL OF IT. Starting node costs more than parsing a file, and on a macOS runner two dozen
	// starts ran the test past its time ceiling. vm.Script parses without running, as --check does.
	//
	// EACH FILE ON ITS OWN FIRST, so the failure names one of two dozen files rather than an offset into
	// their concatenation.
	//
	// AND THE CONCATENATION, which is what the browser ends up with. These are classic scripts sharing one
	// global scope, so a block left open at the end of one file is closed by the next and neither file is
	// wrong on its own.
	const parse = `
const vm = require('vm'), fs = require('fs');
let bad = 0, all = '';
for (const f of process.argv.slice(1)) {
  const src = fs.readFileSync(f, 'utf8');
  all += src;
  try { new vm.Script(src, { filename: f }); }
  catch (e) { bad++; console.log('FILE ' + f + ' does not parse:\n' + e.stack.split('\n    at ')[0]); }
}
try { new vm.Script(all, { filename: 'board.js' }); }
catch (e) { bad++; console.log('JOINED does not parse:\n' + e.stack.split('\n    at ')[0]); }
process.exit(bad ? 1 : 0);`
	args := []string{"-e", parse}
	for _, set := range [][]scriptFile{files, walk} {
		a := append([]string{}, args...)
		for _, f := range set {
			a = append(a, filepath.Join("web", "js", f.name))
		}
		if out, err := exec.Command(node, a...).CombinedOutput(); err != nil {
			t.Fatalf("the page's script does not parse:\n%s\n"+
				"a JOINED line number is relative to the concatenation, in load order", out)
		}
	}
}

// The service worker is a separate file and a separate way to break the board.
func TestServiceWorkerParses(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	out, err := exec.Command(node, "--check", filepath.Join("web", "sw.js")).CombinedOutput()
	if err != nil {
		t.Fatalf("sw.js does not parse:\n%s", out)
	}
}

// scriptFile is one of the board's scripts, with the name the page loads it by.
type scriptFile struct {
	name string
	body string
}

// scriptFiles returns the board's scripts IN THE ORDER THE PAGE LOADS THEM.
//
// Read off `index.html` rather than off the directory, because the order is the
// part that matters. These are classic scripts sharing one global scope, so a
// file loaded before the one declaring what it calls at load time throws and
// takes the rest of itself with it, and an alphabetical listing would be a
// different order that happens to parse.
//
// A file on disk and not in the page is also a failure here. It never runs, and
// nothing else would ever say so.
func scriptFiles(t *testing.T) []scriptFile {
	t.Helper()
	return pageScripts(t, "index.html", "walk.html")
}

// walkScripts is the walk page's own scripts: a second page is its own global scope.
func walkScripts(t *testing.T) []scriptFile {
	t.Helper()
	return pageScripts(t, "walk.html", "index.html")
}

// pageScripts reads page's scripts in load order, and fails on a file loaded by neither it nor other.
func pageScripts(t *testing.T, page, other string) []scriptFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("web", page))
	if err != nil {
		t.Fatal(err)
	}

	var out []scriptFile
	seen := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		const open = `<script src="/js/`
		if !strings.HasPrefix(line, open) {
			continue
		}
		name, _, ok := strings.Cut(strings.TrimPrefix(line, open), `"`)
		if !ok {
			t.Fatalf("could not read a script name out of %q", line)
		}
		if seen[name] {
			t.Fatalf(page+" loads js/%s twice, so every listener in it is "+
				"bound twice and every keystroke is sent twice", name)
		}
		seen[name] = true
		body, err := os.ReadFile(filepath.Join("web", "js", name))
		if err != nil {
			t.Fatalf(page+" loads js/%s and it is not there: %v", name, err)
		}
		out = append(out, scriptFile{name: name, body: string(body)})
	}
	if len(out) == 0 {
		t.Fatal(page + " loads no scripts under /js/, so this test is proving nothing")
	}
	otherLoads, err := os.ReadFile(filepath.Join("web", other))
	if err != nil {
		t.Fatal(err)
	}
	// A preview page's scripts are loaded by readview.js, and the frame's helper is put in by page.go.
	previewLoads, err := os.ReadFile(filepath.Join("web", "readview.js"))
	if err != nil {
		t.Fatal(err)
	}
	frameLoads, err := os.ReadFile("page.go")
	if err != nil {
		t.Fatal(err)
	}

	ondisk, err := os.ReadDir(filepath.Join("web", "js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ondisk {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".js") && !seen[e.Name()] &&
			!strings.Contains(string(otherLoads), `<script src="/js/`+e.Name()+`"`) &&
			!strings.Contains(string(previewLoads), `"js/`+e.Name()+`"`) && !strings.Contains(string(frameLoads), "`js/"+e.Name()+`"`) {
			t.Errorf("web/js/%s is never loaded by "+page+" or "+other+", so it is dead code "+
				"that reads as live", e.Name())
		}
	}
	return out
}

// styleFiles returns the board's stylesheets IN THE ORDER THE PAGE LINKS THEM.
//
// Same reasoning as `scriptFiles` and a sharper version of it. The stylesheet
// used to be one file, and splitting it means the cascade is now spelled by the
// order of the `<link>` tags: two rules of equal specificity are resolved by
// which came last, so a file moved up the list changes what the board looks
// like and nothing fails. Read off the page for that reason. A directory
// listing is alphabetical, which is a different order that happens to parse.
//
// A file on disk and not in the page is also a failure here, for the reason
// that applies to a stylesheet rather than a script: it styles nothing, and the
// selectors in it look live to anybody reading them.
func styleFiles(t *testing.T) []scriptFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatal(err)
	}

	var out []scriptFile
	seen := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		const open = `<link rel="stylesheet" href="/css/`
		if !strings.HasPrefix(line, open) {
			continue
		}
		name, _, ok := strings.Cut(strings.TrimPrefix(line, open), `"`)
		if !ok {
			t.Fatalf("could not read a stylesheet name out of %q", line)
		}
		if seen[name] {
			t.Fatalf("index.html links css/%s twice. a stylesheet loaded twice is "+
				"its own last word, which is not what the order says", name)
		}
		seen[name] = true
		body, err := os.ReadFile(filepath.Join("web", "css", name))
		if err != nil {
			t.Fatalf("index.html links css/%s and it is not there: %v", name, err)
		}
		out = append(out, scriptFile{name: name, body: string(body)})
	}
	if len(out) == 0 {
		t.Fatal("index.html links no stylesheets under /css/, so this test is proving nothing")
	}

	ondisk, err := os.ReadDir(filepath.Join("web", "css"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ondisk {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".css") && !seen[e.Name()] {
			t.Errorf("web/css/%s is never linked by index.html, so it styles nothing "+
				"and reads as live", e.Name())
		}
	}
	return out
}

func TestSharedNamesAreQualifiedWithTheirRoom(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	src, err := os.ReadFile(filepath.Join("web", "js", "alias.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(src) + `
const L = [
  { room: "room-a", alias: "push-to-agent", display_title: "push" },
  { room: "claude-room-e", alias: "push-to-agent", display_title: "push" },
  { room: "room-d", alias: "solo", display_title: "other" },
];
const out = [
  shownName(L[0], "alias", L), shownName(L[1], "alias", L), shownName(L[2], "alias", L),
  shownName(L[0], "display_title", L), shownName(L[2], "display_title", L),
  shownName(L[0], "alias", [L[0]]),
  fullHandle(L[2]), fullHandle({ alias: "x", room: "" }),
];
console.log(out.join("|"));
`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := "push-to-agent@room-a|push-to-agent@claude-room-e|solo|push@room-a|other|push-to-agent|solo@room-d|@x"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
