//go:build integration

package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/cardroot"
	"github.com/dovholuknf/atrium/internal/store"
)

const confineSecret = "NOT-FOR-THIS-CARD"

type confineWorld struct {
	s                                       *Server
	st                                      *store.Store
	mine, other, main, cards, wt, outsideOf string
	task, otherTask                         *store.Task
}

// confineSetup is card A in `mine`, card B in `main/wt`, B's main checkout `main`, the card root `cards`, and a folder
// that no card holds. Each holds one file with the secret in it.
func confineSetup(t *testing.T) *confineWorld {
	t.Helper()
	s, st, work := fileServer(t)
	w := &confineWorld{s: s, st: st}
	w.mine = filepath.Join(work, "mine")
	w.main = filepath.Join(work, "main")
	w.wt = filepath.Join(w.main, "wt")
	w.cards = filepath.Join(work, "cards")
	w.outsideOf = filepath.Join(work, "nowhere")
	w.other = w.wt
	writeIn(t, w.mine, "ok.md")
	for _, d := range []string{w.main, w.wt, filepath.Join(w.cards, "x"), w.outsideOf} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "secret.md"), []byte(confineSecret), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w.task = cardIn(t, st, w.mine)
	var err error
	if w.otherTask, _, err = st.Register(store.Observed{WireName: "b", Worktree: filepath.ToSlash(w.wt), Runner: "claude"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(cardroot.Setting, w.cards); err != nil {
		t.Fatal(err)
	}
	return w
}

// mustNotReach asks the view, download and list endpoints of the card for raw, a query value spelled exactly as given, and the
// probe for the decoded form. It fails on any answer that is not a refusal or a miss, or that carries the secret.
func (w *confineWorld) mustNotReach(t *testing.T, label, raw string) { w.confined(t, label, raw, true) }

// confined is mustNotReach, where a literal name that does not exist in the card may answer 200 when miss is false.
func (w *confineWorld) confined(t *testing.T, label, raw string, strict bool) {
	t.Helper()
	for name, h := range map[string]http.HandlerFunc{"view": w.s.viewFile, "download": w.s.downloadFile, "list": w.s.listFiles} {
		suffix := map[string]string{"view": "/files/view", "download": "/files", "list": "/files/list"}[name]
		r := httptest.NewRequest("GET", "/v1/tasks/"+w.task.ID+suffix+"?path="+raw, nil)
		r.SetPathValue("id", w.task.ID)
		rec := httptest.NewRecorder()
		h(rec, r)
		if (strict && rec.Code == http.StatusOK) || strings.Contains(rec.Body.String(), confineSecret) {
			t.Errorf("%s: %s of %q answered %d %q", label, name, raw, rec.Code, rec.Body.String())
		}
	}
	if dec, err := url.QueryUnescape(raw); err == nil {
		if got := probed(t, w.s, w.task.ID, []string{dec}); len(got) != 0 {
			t.Errorf("%s: probe of %q found %v", label, dec, got)
		}
	}
	// the walk's ?dir= takes a folder, so the folder holding the file is what it is asked for
	r := httptest.NewRequest("GET", "/v1/tasks/"+w.task.ID+"/diff?dir="+raw, nil)
	r.SetPathValue("id", w.task.ID)
	rec := httptest.NewRecorder()
	w.s.walkDiff(rec, r)
	if strict && rec.Code == http.StatusOK {
		t.Errorf("%s: diff dir=%q answered 200 %q", label, raw, rec.Body.String())
	}
}

func esc(p string) string { return url.QueryEscape(p) }

// A REQUEST ON CARD A REACHES NOTHING OF CARD B, B's CHECKOUT, THE CARD ROOT OR A FOLDER NO CARD HOLDS, spelled any way.
func TestACardReachesNothingOfAnotherCardsByAnySpelling(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with a database")
	}
	t.Parallel()
	w := confineSetup(t)
	other := filepath.Join(w.wt, "secret.md")
	main := filepath.Join(w.main, "secret.md")
	root := filepath.Join(w.cards, "x", "secret.md")
	nowhere := filepath.Join(w.outsideOf, "secret.md")
	for label, p := range map[string]string{"other card": other, "main checkout": main, "card root": root, "nowhere": nowhere} {
		w.mustNotReach(t, label+" absolute", esc(p))
		w.mustNotReach(t, label+" absolute, slashes", esc(filepath.ToSlash(p)))
		w.mustNotReach(t, label+" absolute, folder", esc(filepath.Dir(p)))
		w.mustNotReach(t, label+" absolute, encoded separators", strings.ReplaceAll(esc(filepath.ToSlash(p)), "%2F", "%2f"))
		rel, err := filepath.Rel(w.mine, p)
		if err != nil {
			continue
		}
		w.mustNotReach(t, label+" dot dot", esc(filepath.ToSlash(rel)))
		// where a backslash is a literal name, a listing of a name that is not in the card is a fair answer
		w.confined(t, label+" dot dot, backslashes", esc(strings.ReplaceAll(filepath.ToSlash(rel), "/", `\`)), filepath.Separator == '\\')
		w.mustNotReach(t, label+" dot dot, encoded dots and separators",
			strings.NewReplacer(".", "%2e", "/", "%2f").Replace(filepath.ToSlash(rel)))
		w.confined(t, label+" dot dot, encoded backslash", strings.ReplaceAll(strings.ReplaceAll(filepath.ToSlash(rel), "/", "%5c"), ".", "%2e"), filepath.Separator == '\\')
		// decoded once it is a literal name that is not in the card, so a listing of nothing is a fair answer
		w.confined(t, label+" dot dot, doubly encoded", esc(esc(filepath.ToSlash(rel))), false)
		w.mustNotReach(t, label+" dot dot, inside a name", esc("ok.md/../"+filepath.ToSlash(rel)))
		w.mustNotReach(t, label+" dot dot, trailing separators", esc(filepath.ToSlash(rel)+"/"))
	}
	for _, form := range platformForms(t, w.wt, other) {
		w.mustNotReach(t, "other card, platform spelling", esc(form))
	}
	for _, form := range platformForms(t, w.main, main) {
		w.mustNotReach(t, "main checkout, platform spelling", esc(form))
	}
	for _, form := range platformForms(t, w.cards, root) {
		w.mustNotReach(t, "card root, platform spelling", esc(form))
	}
}

// A SYMLINK OR A JUNCTION IN THE CARD THAT POINTS AT ANOTHER CARD READS NOTHING THROUGH IT.
func TestALinkOutOfTheCardReadsNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with a database")
	}
	t.Parallel()
	w := confineSetup(t)
	cases := map[string]string{"other card": w.wt, "main checkout": w.main, "nowhere": w.outsideOf}
	n := 0
	for label, target := range cases {
		n++
		link := filepath.Join(w.mine, "sym"+string(rune('a'+n)))
		if err := os.Symlink(target, link); err != nil {
			t.Log("no symlinks here:", err)
		} else {
			w.mustNotReach(t, label+" symlink", esc(filepath.ToSlash(filepath.Join(link, "secret.md"))))
			w.mustNotReach(t, label+" symlink, relative", esc("sym"+string(rune('a'+n))+"/secret.md"))
			w.mustNotReach(t, label+" symlink, folder", esc("sym"+string(rune('a'+n))))
		}
		j := filepath.Join(w.mine, "junc"+string(rune('a'+n)))
		if !junctionTo(t, j, target) {
			continue
		}
		w.mustNotReach(t, label+" junction", esc(filepath.ToSlash(filepath.Join(j, "secret.md"))))
		w.mustNotReach(t, label+" junction, relative", esc("junc"+string(rune('a'+n))+"/secret.md"))
		w.mustNotReach(t, label+" junction, folder", esc("junc"+string(rune('a'+n))))
	}
}

// THE CARD'S OWN FILES STILL OPEN, in every spelling that names them.
func TestACardStillReachesItsOwnFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with a database")
	}
	t.Parallel()
	w := confineSetup(t)
	own := filepath.Join(w.mine, "ok.md")
	forms := []string{esc("ok.md"), esc("./ok.md"), esc(own), esc(filepath.ToSlash(own)), esc("sub/../ok.md")}
	if err := os.Mkdir(filepath.Join(w.mine, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	forms = append(forms, platformCaseForms(own)...)
	for _, raw := range forms {
		for name, h := range map[string]http.HandlerFunc{"view": w.s.viewFile, "download": w.s.downloadFile} {
			suffix := map[string]string{"view": "/files/view", "download": "/files"}[name]
			r := httptest.NewRequest("GET", "/v1/tasks/"+w.task.ID+suffix+"?path="+raw, nil)
			r.SetPathValue("id", w.task.ID)
			rec := httptest.NewRecorder()
			h(rec, r)
			if rec.Code != http.StatusOK {
				t.Errorf("%s of own file %q answered %d", name, raw, rec.Code)
			}
		}
	}
}

// AN open_paths FOLDER IS OPEN TO EVERY CARD, and only that folder: its sibling and its parent are not.
func TestOnlyTheOpenPathsFolderOpensBesideTheCard(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with a database")
	}
	t.Parallel()
	w := confineSetup(t)
	if err := w.st.SetSetting(SettingOpenPaths, filepath.ToSlash(w.outsideOf)); err != nil {
		t.Fatal(err)
	}
	if c := viewCode(w.s, w.task.ID, filepath.Join(w.outsideOf, "secret.md")); c != http.StatusOK {
		t.Errorf("the open_paths folder answered %d", c)
	}
	for _, p := range []string{filepath.Join(w.wt, "secret.md"), filepath.Join(w.main, "secret.md"),
		filepath.Join(w.cards, "x", "secret.md"), filepath.Join(w.outsideOf, "..", "main", "secret.md")} {
		if c := viewCode(w.s, w.task.ID, p); c != http.StatusForbidden {
			t.Errorf("%s answered %d beside an open_paths folder, want 403", p, c)
		}
	}
}

// B's OWN CARD STILL READS B's FILES, which is how a link into another card is made.
func TestAnotherCardsFilesOpenThroughThatCardsOwnId(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with a database")
	}
	t.Parallel()
	w := confineSetup(t)
	if c := viewCode(w.s, w.otherTask.ID, "secret.md"); c != http.StatusOK {
		t.Errorf("the card's own file answered %d", c)
	}
	if c := viewCode(w.s, w.otherTask.ID, filepath.Join(w.mine, "ok.md")); c != http.StatusForbidden {
		t.Errorf("the first card's file through the second answered %d, want 403", c)
	}
}

// An open_paths entry that is not absolute would resolve against the room's working directory, so it opens nothing.
func TestARelativeOpenPathOpensNothing(t *testing.T) {
	if got := resolveRoots([]string{".", "rel/dir", ".."}); len(got) != 0 {
		t.Fatalf("relative open_paths entries resolved to %v", got)
	}
}

// The same folder spelled any way an operator or a link might, against the card and an open_paths root.
func TestPathSpellingsAgainstTheCardAndAnOpenRoot(t *testing.T) {
	base := t.TempDir()
	card := filepath.Join(base, "cards", "fix-login")
	open := filepath.Join(base, "work", "shared-docs")
	sibling := filepath.Join(base, "work", "reference")
	other := filepath.Join(base, "cards", "other-card")
	for _, d := range []string{filepath.Join(card, "src"), filepath.Join(open, "deep"), sibling, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(card, "notes.md"), filepath.Join(card, "src", "app.go"),
		filepath.Join(open, "spec.md"), filepath.Join(open, "deep", "x.md"), filepath.Join(sibling, "x.md"),
		filepath.Join(other, "secret.md")} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	slash := filepath.ToSlash
	back := func(p string) string { return strings.ReplaceAll(p, "/", `\`) }
	spell := map[string]string{"native": open, "slashes": slash(open), "doubled separator": strings.Replace(open, string(filepath.Separator), string(filepath.Separator)+string(filepath.Separator), -1)}
	if filepath.Separator == '\\' {
		spell["backslashes"] = back(slash(open))
		spell["lower case"] = strings.ToLower(open)
		spell["upper case"] = strings.ToUpper(open)
		spell["trailing separator"] = open + `\`
	} else {
		spell["trailing separator"] = open + "/"
	}
	for label, root := range spell {
		roots := resolveRoots([]string{root})
		if len(roots) != 1 {
			t.Errorf("%s: root %q resolved to %v", label, root, roots)
			continue
		}
		get := func() []string { return roots }
		allow := []string{
			filepath.Join(card, "notes.md"), slash(filepath.Join(card, "src", "app.go")),
			"notes.md", "src/app.go", "src/../notes.md",
			filepath.Join(open, "spec.md"), slash(filepath.Join(open, "deep", "x.md")),
			filepath.Join(open, "deep", "..", "spec.md"),
		}
		deny := []string{
			filepath.Join(sibling, "x.md"), slash(filepath.Join(other, "secret.md")),
			filepath.Join(open, "..", "reference", "x.md"), filepath.Join(open, "deep", "..", "..", "reference", "x.md"),
			"../other-card/secret.md", "../../work/reference/x.md", "src/../../other-card/secret.md",
			filepath.Join(base, "cards"), filepath.Join(base, "work"), base,
			filepath.Join(filepath.Dir(open), "shared-docs-evil", "x.md"),
			filepath.Join(open+"-evil", "x.md"),
		}
		if filepath.Separator == '\\' {
			deny = append(deny, back(filepath.Join(sibling, "x.md")), strings.ToLower(filepath.Join(other, "secret.md")),
				`..\other-card\secret.md`, `src\..\..\other-card\secret.md`)
			allow = append(allow, back(slash(filepath.Join(open, "spec.md"))), strings.ToUpper(filepath.Join(open, "spec.md")),
				`src\app.go`)
		}
		for _, p := range allow {
			if _, _, err := containedOrOpen(card, p, get); err != nil {
				t.Errorf("%s: %q was refused: %v", label, p, err)
			}
		}
		for _, p := range deny {
			if r, _, err := containedOrOpen(card, p, get); err == nil {
				t.Errorf("%s: %q opened %s", label, p, r)
			}
		}
	}
}

// Entries that are not absolute open nothing, however they are spelled.
func TestOpenPathEntriesThatAreNotAbsoluteOpenNothing(t *testing.T) {
	for label, e := range map[string]string{"dot": ".", "dot dot": "..", "relative": "work/docs", "dot slash": "./docs",
		"empty": "", "blank": "   "} {
		if got := resolveRoots([]string{e}); len(got) != 0 {
			t.Errorf("%s: %q resolved to %v", label, e, got)
		}
	}
}
