//go:build integration

package publish

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/store"
)

type fakePreviewBinder struct {
	bound    PreviewConfig
	token    string
	released []string
	fail     error
}

func (f *fakePreviewBinder) Check(PreviewConfig) []PreviewCheck { return nil }
func (f *fakePreviewBinder) Bind(cfg PreviewConfig, h http.Handler) (net.Listener, string, string, error) {
	if f.fail != nil {
		return nil, "", "", f.fail
	}
	f.bound = cfg
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	tok := f.token
	if tok == "" {
		tok = "tok"
	}
	return ln, tok, "https://previews.example", err
}
func (f *fakePreviewBinder) Release(_ PreviewConfig, token string) {
	f.released = append(f.released, token)
}
func (f *fakePreviewBinder) Unreserve(PreviewConfig) {}

func newPreviews(t *testing.T) *Previews {
	t.Helper()
	p := &Previews{
		Dir: t.TempDir(), B: &fakePreviewBinder{},
		Board: fstest.MapFS{"share.html": {Data: []byte("<body data-share=\"__SHARE_MAP__\">")}, "read.js": {Data: []byte("js")}, "secret.txt": {Data: []byte("no")}},
	}
	if err := p.Save(PreviewConfig{Name: "atrium-previews", Links: "1h", Perm: "anyone", On: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Shutdown)
	return p
}

func get(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestPreviewsOnlyPathsUnderPAnswer(t *testing.T) {
	p := newPreviews(t)
	v, err := p.Publish(PreviewSnapshot{Kind: "md", Path: "a.md", Card: "c", Files: []PreviewFile{{Rel: "a.md", Type: "text/plain", Data: []byte("# hi")}}})
	if err != nil {
		t.Fatal(err)
	}
	h := p.Handler()
	for _, target := range []string{"/", "/v1/tasks", "/v1/previews/share", "/_hub/mcp", "/api/x", "/terminal/1", "/index.html", "/p", "/p/",
		"/room/m1/c/files/", "/read.js", "/p/_/", "/p/_/secret.txt", "/p/_/../share.html", "/p/_/vendor/../../x", "/P/" + v.ID + "/"} {
		if rec := get(h, http.MethodGet, target); rec.Code != http.StatusNotFound && rec.Code != http.StatusMovedPermanently {
			t.Errorf("GET %s answered %d, want 404", target, rec.Code)
		}
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if rec := get(h, m, "/p/"+v.ID+"/"); rec.Code != http.StatusNotFound {
			t.Errorf("%s answered %d, want 404", m, rec.Code)
		}
	}
	if rec := get(h, http.MethodGet, "/p/"+v.ID+"/"); rec.Code != http.StatusOK {
		t.Errorf("the page itself answered %d", rec.Code)
	}
	if rec := get(h, http.MethodGet, "/p/_/read.js"); rec.Code != http.StatusOK {
		t.Errorf("a board asset answered %d", rec.Code)
	}
}

func TestPreviewsPageIDCannotLeaveTheSnapshot(t *testing.T) {
	p := newPreviews(t)
	outside := filepath.Join(filepath.Dir(p.Dir), "outside")
	_ = os.MkdirAll(filepath.Join(outside, "f"), 0o700)
	_ = os.WriteFile(filepath.Join(outside, "f", "0"), []byte("TOP SECRET"), 0o600)
	_ = os.WriteFile(filepath.Join(outside, "meta.json"), []byte(`{"id":"x"}`), 0o600)
	h := p.Handler()
	for _, target := range []string{"/p/../outside/", "/p/..%2foutside/", "/p/%2e%2e/outside/f/0", "/p/....//outside/", "/p/a/../../outside/",
		"/p/abcdefghij/f/0", "/p/..abcdefgh/", "/p/abcdefghij%2f..%2f/"} {
		rec := get(h, http.MethodGet, target)
		if strings.Contains(rec.Body.String(), "TOP SECRET") || (rec.Code == http.StatusOK) {
			t.Errorf("GET %s reached outside the snapshot: %d %q", target, rec.Code, rec.Body.String())
		}
	}
	for _, id := range []string{"../outside", "..", "a/b", "ABCDEFGHIJKL", ""} {
		if _, err := p.Register("room", PreviewPage{ID: id, Kind: "md"}); err == nil {
			t.Errorf("Register accepted the id %q", id)
		}
	}
	if _, err := p.Hold(PreviewSnapshot{Kind: "md", Path: "a.md", Card: "c"}, "../outside", "", ""); err == nil {
		t.Error("Hold accepted a traversal id")
	}
}

func TestPreviewsFileKeyCannotLeaveTheSnapshot(t *testing.T) {
	p := newPreviews(t)
	v, err := p.Publish(PreviewSnapshot{Kind: "html", Path: "m/index.html", Card: "c", Files: []PreviewFile{
		{Rel: "index.html", Type: "text/html; charset=utf-8", Data: []byte("<p>hi")},
		{Rel: "css/a.css", Type: "text/css", Data: []byte("a{}")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := p.Handler()
	base := "/p/" + v.ID + "/"
	if rec := get(h, http.MethodGet, base); rec.Code != 200 || !strings.Contains(rec.Body.String(), `<iframe class="pageframe" src="index.html"`) ||
		!strings.Contains(rec.Body.String(), `<a class="raw" href="index.html">Raw</a>`) || strings.Contains(rec.Body.String(), "share-grp") {
		t.Errorf("the board's page around the html: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(h, http.MethodGet, base+"index.html"); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox allow-scripts") ||
		strings.Contains(rec.Header().Get("Content-Security-Policy"), "allow-same-origin") {
		t.Errorf("the html page: %d, CSP %q", rec.Code, rec.Header().Get("Content-Security-Policy"))
	}
	if rec := get(h, http.MethodGet, base+"css/a.css"); rec.Code != 200 {
		t.Errorf("a file of the snapshot answered %d", rec.Code)
	}
	for _, rest := range []string{"../meta.json", "../../config.json", "..%2fmeta.json", "css/../../meta.json", "meta.json", "f/0", "f/00", "%2e%2e/%2e%2e/config.json", "css\\..\\a.css", "/etc/passwd"} {
		if rec := get(h, http.MethodGet, base+rest); rec.Code == 200 {
			t.Errorf("GET %s%s answered 200: %q", base, rest, rec.Body.String())
		}
	}
}

func TestPreviewsSnapshotStaysInsideTheCard(t *testing.T) {
	root := t.TempDir()
	card := filepath.Join(root, "card")
	_ = os.MkdirAll(filepath.Join(card, "m", "css"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "outside.png"), []byte("OUT"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "outside.js"), []byte("OUTJS"), 0o644)
	_ = os.WriteFile(filepath.Join(card, "m", "css", "a.css"), []byte("a{background:url(../../up.png)}"), 0o644)
	_ = os.WriteFile(filepath.Join(card, "up.png"), []byte("UP"), 0o644)
	_ = os.WriteFile(filepath.Join(card, "m", "pic.png"), []byte("PIC"), 0o644)
	_ = os.WriteFile(filepath.Join(card, "m", "index.html"),
		[]byte(`<link href="css/a.css"><script src="../../outside.js"></script><img src="/etc/passwd"><img src="http://x/y.png"><img src="pic.png"><script src="../up.png"></script>`), 0o644)
	_ = os.Symlink(filepath.Join(root, "outside.png"), filepath.Join(card, "link.png"))
	_ = os.WriteFile(filepath.Join(card, "doc.md"), []byte("# x"), 0o644)

	snap, err := SnapshotHTML(card, "m/index.html", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range snap.Files {
		got[f.Rel] = true
		if strings.Contains(string(f.Data), "OUT") && f.Rel != "index.html" {
			t.Errorf("%s holds something from outside the card", f.Rel)
		}
	}
	for _, want := range []string{"index.html", "css/a.css", "pic.png"} {
		if !got[want] {
			t.Errorf("the snapshot lacks %s: %v", want, got)
		}
	}
	for k := range got {
		if strings.Contains(k, "..") || strings.HasPrefix(k, "/") || k == "outside.js" || k == "up.png" {
			t.Errorf("the snapshot holds %q", k)
		}
	}

	for _, im := range []string{"../outside.png", "../../outside.png", "/etc/passwd", "link.png", "../card/../outside.png"} {
		if _, err := SnapshotMarkdown(card, "doc.md", []string{im}, nil); err == nil {
			t.Errorf("an image at %q was taken into the snapshot", im)
		}
	}
	if _, err := SnapshotMarkdown(card, "../outside.js", nil, nil); err == nil {
		t.Error("a document outside the card was taken")
	}
	if _, err := SnapshotHTML(card, "../outside.js", nil); err == nil {
		t.Error("an html file outside the card was taken")
	}
	_ = os.WriteFile(filepath.Join(card, "key.html"), []byte("-----BEGIN RSA PRIVATE KEY-----\nabc"), 0o644)
	if _, err := SnapshotHTML(card, "key.html", nil); err == nil {
		t.Error("the speed bump let a private key through")
	}
}

func TestPreviewsSnapshotReachesWhatTheViewerReaches(t *testing.T) {
	root := t.TempDir()
	card, open, other := filepath.Join(root, "card"), filepath.Join(root, "open"), filepath.Join(root, "else")
	for _, d := range []string{card, filepath.Join(open, "rep", "css"), other} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(open, "rep", "REPORT.md"), []byte("# r\n![p](pic.png) ![o](../../else/out.png)"), 0o644)
	_ = os.WriteFile(filepath.Join(open, "rep", "pic.png"), []byte("PIC"), 0o644)
	_ = os.WriteFile(filepath.Join(open, "rep", "index.html"), []byte(`<link href="css/a.css"><img src="../../else/out.png">`), 0o644)
	_ = os.WriteFile(filepath.Join(open, "rep", "css", "a.css"), []byte("a{}"), 0o644)
	_ = os.WriteFile(filepath.Join(open, "rep", "k.txt"), []byte("-----BEGIN RSA PRIVATE KEY-----\nabc"), 0o644)
	_ = os.WriteFile(filepath.Join(other, "out.png"), []byte("OUT"), 0o644)
	_ = os.WriteFile(filepath.Join(other, "x.md"), []byte("# x"), 0o644)
	st, err := store.Open(filepath.Join(root, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetSetting(api.SettingOpenPaths, open); err != nil {
		t.Fatal(err)
	}
	in := api.New(st).ContainedOrOpen
	rep := filepath.ToSlash(filepath.Join(open, "rep"))

	snap, err := SnapshotMarkdown(card, rep+"/REPORT.md", nil, in)
	if err != nil {
		t.Fatalf("a markdown file under open_paths: %v", err)
	}
	got := map[string]string{}
	for _, f := range snap.Files {
		got[f.Rel] = string(f.Data)
	}
	if got[rep+"/pic.png"] != "PIC" || len(got) != 2 {
		t.Errorf("the markdown snapshot holds %v", got)
	}
	if snap, err := SnapshotHTML(card, rep+"/index.html", in); err != nil || len(snap.Files) != 2 {
		t.Errorf("an html page under open_paths: %v %v", err, snap.Files)
	}
	if _, err := SnapshotFile(card, rep+"/pic.png", in); err != nil {
		t.Errorf("a picture under open_paths: %v", err)
	}
	if _, err := SnapshotDownload(card, rep+"/css/a.css", in); err != nil {
		t.Errorf("a download under open_paths: %v", err)
	}
	if _, err := SnapshotFile(card, rep+"/k.txt", in); err == nil {
		t.Error("the speed bump let a private key under open_paths through")
	}
	outside := filepath.ToSlash(filepath.Join(other, "x.md"))
	for _, try := range []func() error{
		func() error { _, err := SnapshotMarkdown(card, outside, nil, in); return err },
		func() error {
			_, err := SnapshotMarkdown(card, rep+"/REPORT.md", []string{filepath.ToSlash(filepath.Join(other, "out.png"))}, in)
			return err
		},
		func() error {
			_, err := SnapshotDownload(card, filepath.ToSlash(filepath.Join(other, "none.bin")), in)
			return err
		},
		func() error { _, err := SnapshotMarkdown(card, "../open/rep/REPORT.md", nil, in); return err },
	} {
		var de *api.DocShareError
		if err := try(); !errors.As(err, &de) || de.Code != http.StatusForbidden {
			t.Errorf("a path outside the card and open_paths answered %v, want 403", err)
		}
	}
}

func TestPreviewsLifecycle(t *testing.T) {
	p := newPreviews(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	p.Now = func() time.Time { return now }
	snap := PreviewSnapshot{Kind: "md", Path: "a.md", Card: "c", Title: "a.md", Files: []PreviewFile{{Rel: "a.md", Type: "text/plain", Data: []byte("one")}}}
	v, err := p.Publish(snap)
	if err != nil {
		t.Fatal(err)
	}
	if v.Address != "https://previews.example/p/"+v.ID+"/" || v.ExpiresAt != now.Add(time.Hour).Format(time.RFC3339) {
		t.Errorf("view %+v", v)
	}
	now = now.Add(30 * time.Minute)
	snap.Files[0].Data = []byte("two")
	u, _ := p.Publish(snap)
	if u.ID != v.ID || u.ExpiresAt != v.ExpiresAt {
		t.Errorf("an update changed the link or the expiry: %+v then %+v", v, u)
	}
	if rec := get(p.Handler(), http.MethodGet, "/p/"+v.ID+"/doc.md"); rec.Body.String() != "two" {
		t.Errorf("the update was not served: %q", rec.Body.String())
	}
	now = now.Add(time.Hour)
	if rec := get(p.Handler(), http.MethodGet, "/p/"+v.ID+"/"); rec.Code != http.StatusGone {
		t.Errorf("an ended link answered %d", rec.Code)
	}
	if p.Find("c", "a.md") != nil {
		t.Error("an ended page is still found as shared")
	}
	if _, ok := p.Stop(v.ID); !ok {
		t.Fatal("stop found nothing")
	}
	if _, err := os.Stat(p.pageDir(v.ID)); err == nil {
		t.Error("the snapshot folder survived a stop")
	}
	if rec := get(p.Handler(), http.MethodGet, "/p/"+v.ID+"/"); rec.Code != http.StatusNotFound {
		t.Errorf("a stopped page answered %d", rec.Code)
	}
}

func TestPreviewsHeldPagesAreNotOnTheRoomsOwnShare(t *testing.T) {
	p := newPreviews(t)
	snap := PreviewSnapshot{Kind: "md", Path: "a.md", Card: "c", Files: []PreviewFile{{Rel: "a.md", Type: "text/plain", Data: []byte("x")}}}
	v, err := p.Hold(snap, "abcdefghij12", "", "https://hub.example/p/abcdefghij12/")
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(p.Handler(), http.MethodGet, "/p/"+v.ID+"/"); rec.Code != http.StatusNotFound {
		t.Errorf("the room's own share served a page held for the hub: %d", rec.Code)
	}
	rec := httptest.NewRecorder()
	p.ServeHeld(rec, httptest.NewRequest(http.MethodGet, "/", nil), v.ID, "doc.md")
	if rec.Code != 200 {
		t.Errorf("the hub could not read its page: %d", rec.Code)
	}
	own, _ := p.Publish(PreviewSnapshot{Kind: "md", Path: "b.md", Card: "c", Files: []PreviewFile{{Rel: "b.md", Type: "text/plain", Data: []byte("y")}}})
	rec = httptest.NewRecorder()
	p.ServeHeld(rec, httptest.NewRequest(http.MethodGet, "/", nil), own.ID, "doc.md")
	if rec.Code != http.StatusNotFound {
		t.Errorf("the hub could read a page of the room's own share: %d", rec.Code)
	}
	if n := len(p.Own()); n != 1 {
		t.Errorf("the room's own list holds %d pages, want 1", n)
	}
}

func TestPreviewsConfigIsChecked(t *testing.T) {
	bad := []PreviewConfig{
		{Name: "ab"}, {Name: "UPPER_case!"}, {Name: "ok-name", Links: "forever"}, {Name: "ok-name", Perm: "password"},
		{Name: "ok-name", Perm: "password", User: "a:b", Pass: "x"}, {Name: "ok-name", Perm: "signin", Provider: "okta", Allow: []string{"*@x.io"}},
		{Name: "ok-name", Perm: "signin", Provider: "google"}, {Name: "ok-name", Perm: "everyone"},
	}
	for _, c := range bad {
		if err := c.Validate(); err == nil {
			t.Errorf("%+v was accepted", c)
		}
	}
	ok := PreviewConfig{Name: "ok-name", Perm: "signin", Provider: "github", Allow: []string{" *@x.io ", ""}}
	if err := ok.Validate(); err != nil || len(ok.Allow) != 1 || ok.Allow[0] != "*@x.io" {
		t.Errorf("%v %+v", err, ok)
	}
	p := newPreviews(t)
	v := p.Config()
	if v.Pass != "" {
		t.Error("the config view carries a password")
	}
}

func TestPreviewsHubNeverPassesATraversalToTheRoom(t *testing.T) {
	p := newPreviews(t)
	var asked []string
	p.Fetch = func(room, id, rest string, w http.ResponseWriter, r *http.Request) { asked = append(asked, rest) }
	v, err := p.Register("r1", PreviewPage{ID: "abcdefghij12", Kind: "md", Path: "a.md", Card: "c"})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/p/" + v.ID + "/../../v1/tasks", "/p/" + v.ID + "/a/./b", "/p/" + v.ID + "//etc", "/p/" + v.ID + "/a%5cb",
		"/p/" + v.ID + "/a%00b", "/p/" + v.ID + "/%2e%2e/x"} {
		if rec := get(p.Handler(), http.MethodGet, target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s answered %d, want 404", target, rec.Code)
		}
	}
	if len(asked) != 0 {
		t.Errorf("the room was asked for %q", asked)
	}
	get(p.Handler(), http.MethodGet, "/p/"+v.ID+"/doc.md")
	if len(asked) != 1 || asked[0] != "doc.md" {
		t.Errorf("a good path was not passed on: %q", asked)
	}
}

func TestPreviewsPasswordIsCheckedByTheHandlerToo(t *testing.T) {
	p := newPreviews(t)
	if err := p.Save(PreviewConfig{Name: "atrium-previews", Links: "1h", Perm: "password", User: "u", Pass: "pw", On: true}); err != nil {
		t.Fatal(err)
	}
	v, err := p.Publish(PreviewSnapshot{Kind: "md", Path: "a.md", Card: "c", Files: []PreviewFile{{Rel: "a.md", Type: "text/plain", Data: []byte("x")}}})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(user, pass string, set bool) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/p/"+v.ID+"/", nil)
		if set {
			req.SetBasicAuth(user, pass)
		}
		p.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if c := ask("", "", false); c != http.StatusUnauthorized {
		t.Errorf("no credentials answered %d", c)
	}
	if c := ask("u", "wrong", true); c != http.StatusUnauthorized {
		t.Errorf("a wrong password answered %d", c)
	}
	if c := ask("u", "pw", true); c != http.StatusOK {
		t.Errorf("the right password answered %d", c)
	}
}

func TestPreviewsSavingNewPermissionsOrLinksReachesExistingPages(t *testing.T) {
	p := newPreviews(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	p.Now = func() time.Time { return now }
	snap := PreviewSnapshot{Kind: "md", Path: "a.md", Card: "c", Files: []PreviewFile{{Rel: "a.md", Type: "text/plain", Data: []byte("x")}}}
	v, _ := p.Publish(snap)
	held, err := p.Hold(PreviewSnapshot{Kind: "md", Path: "h.md", Card: "c", Files: snap.Files}, "abcdefghij12", "", "")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute)
	if err := p.Save(PreviewConfig{Name: "atrium-previews", Links: "1d", Perm: "anyone", On: true}); err != nil {
		t.Fatal(err)
	}
	if u := p.Find("c", "a.md"); u == nil || u.ExpiresAt != now.Add(24*time.Hour).Format(time.RFC3339) {
		t.Errorf("a new link length was not applied: %+v", u)
	}
	if err := p.Save(PreviewConfig{Name: "atrium-previews", Links: "1d", Perm: "password", User: "u", Pass: "pw", On: true}); err != nil {
		t.Fatal(err)
	}
	if p.Find("c", "a.md") != nil || p.FindByID(v.ID) != nil {
		t.Error("a page shared under other permissions survived a change of permissions")
	}
	if p.FindByID(held.ID) == nil {
		t.Error("a page held for the hub was ended by this share's permissions")
	}
}

func TestPreviewsRegisterRenewsAnEndedPage(t *testing.T) {
	p := newPreviews(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	p.Now = func() time.Time { return now }
	in := PreviewPage{ID: "abcdefghij12", Kind: "md", Path: "a.md", Card: "c"}
	if _, err := p.Register("r1", in); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	v, err := p.Register("r1", in)
	if err != nil {
		t.Fatal(err)
	}
	if v.Ended || v.ExpiresAt != now.Add(time.Hour).Format(time.RFC3339) {
		t.Errorf("a re-shared page stayed ended: %+v", v)
	}
}

func TestPreviewsShareServerHasLimits(t *testing.T) {
	p := newPreviews(t)
	p.mu.Lock()
	s := p.live.srv
	p.mu.Unlock()
	if s.MaxHeaderBytes == 0 || s.ReadTimeout == 0 || s.WriteTimeout == 0 || s.IdleTimeout == 0 {
		t.Errorf("limits: %d %v %v %v", s.MaxHeaderBytes, s.ReadTimeout, s.WriteTimeout, s.IdleTimeout)
	}
}

func TestPreviewsImagesOfAnEndedPageSurviveForSharingAgain(t *testing.T) {
	p := newPreviews(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	p.Now = func() time.Time { return now }
	_, err := p.Publish(PreviewSnapshot{Kind: "md", Path: "d/a.md", Card: "c", Files: []PreviewFile{
		{Rel: "d/a.md", Type: "text/plain", Data: []byte("x")}, {Rel: "d/img/a.png", Type: "image/png", Data: []byte("p")}}})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if got := p.ImagesOf("c", "d/a.md"); len(got) != 1 || got[0] != "d/img/a.png" {
		t.Errorf("images of the ended page: %q", got)
	}
}

func TestAPDFAPictureAndATextFileAreSharedAsThemselves(t *testing.T) {
	card := t.TempDir()
	_ = os.WriteFile(filepath.Join(card, "r.pdf"), []byte("%PDF-1.4"), 0o644)
	_ = os.WriteFile(filepath.Join(card, "c.png"), []byte("PNG"), 0o644)
	_ = os.WriteFile(filepath.Join(card, "b.log"), []byte("<b>build ok</b>"), 0o644)
	_ = os.WriteFile(filepath.Join(card, "x.bin"), []byte("bin"), 0o644)
	p := newPreviews(t)
	h := p.Handler()
	for _, c := range []struct{ rel, ct, body string }{
		{"r.pdf", "application/pdf", "%PDF-1.4"}, {"c.png", "image/png", "PNG"}, {"b.log", "text/plain; charset=utf-8", "<b>build ok</b>"},
	} {
		if k, ok := previewKindOf(c.rel); !ok || k != "file" {
			t.Fatalf("%s is kind %q", c.rel, k)
		}
		snap, err := SnapshotFile(card, c.rel, nil)
		if err != nil {
			t.Fatal(err)
		}
		snap.Card = "c"
		v, err := p.Publish(snap)
		if err != nil {
			t.Fatal(err)
		}
		page := get(h, http.MethodGet, "/p/"+v.ID+"/")
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `<a class="raw" href="`+c.rel+`">Raw</a>`) ||
			page.Header().Get("Content-Security-Policy") != api.PagePreviewCSP {
			t.Errorf("%s: the board's page answered %d %q", c.rel, page.Code, page.Body.String())
		}
		if c.rel == "b.log" && !strings.Contains(page.Body.String(), `<pre class="text">&lt;b&gt;build ok&lt;/b&gt;</pre>`) {
			t.Errorf("the text page does not draw the text: %q", page.Body.String())
		}
		rec := get(h, http.MethodGet, "/p/"+v.ID+"/"+c.rel)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != c.ct || rec.Body.String() != c.body {
			t.Errorf("%s answered %d %q %q", c.rel, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
		if sandboxed := strings.HasPrefix(rec.Header().Get("Content-Security-Policy"), "sandbox"); sandboxed == (c.ct == "application/pdf") {
			t.Errorf("%s sandboxed = %v", c.rel, sandboxed)
		}
		if rec := get(h, http.MethodGet, "/p/"+v.ID+"/other"); rec.Code != http.StatusNotFound {
			t.Errorf("%s answered another path with %d", c.rel, rec.Code)
		}
	}
	_ = os.WriteFile(filepath.Join(card, "k.txt"), []byte("AKIAIOSFODNN7EXAMPLE aws_secret_access_key=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"), 0o644)
	if _, err := SnapshotFile(card, "k.txt", nil); err == nil {
		t.Error("a text file that holds a secret was shared")
	}
}

func TestPreviewsRestartReleasesItsOwnShareBeforeBinding(t *testing.T) {
	dir := t.TempDir()
	first := &fakePreviewBinder{token: "wfeum8az8geq"}
	killed := &Previews{Dir: dir, B: first, Board: fstest.MapFS{}}
	if err := killed.Save(PreviewConfig{Name: "cd-atrium-previews", Env: "e", On: true}); err != nil {
		t.Fatal(err)
	}
	second := &fakePreviewBinder{token: "next"}
	p := &Previews{Dir: dir, B: second, Board: fstest.MapFS{}}
	p.Start()
	t.Cleanup(p.Shutdown)
	t.Cleanup(killed.Shutdown)
	if len(second.released) != 1 || second.released[0] != "wfeum8az8geq" {
		t.Fatalf("the restart released %v, want the share the killed process made", second.released)
	}
	if st, why := p.Status(); st != "on" {
		t.Fatalf("status %s %q", st, why)
	}
	p.Shutdown()
	third := &fakePreviewBinder{}
	again := &Previews{Dir: dir, B: third, Board: fstest.MapFS{}}
	again.Start()
	t.Cleanup(again.Shutdown)
	if len(third.released) != 0 {
		t.Fatalf("a clean shutdown left a record: the next start released %v", third.released)
	}
}

func TestPreviewsNameHeldByAStrangerFailsPlainly(t *testing.T) {
	zrokSaid := errors.New(`[POST /share][409] shareConflict "name 'cd-atrium-previews' in namespace 'public' is in use by share 'abcd1234'; run 'zrok2 delete share abcd1234' to release it"`)
	b := &fakePreviewBinder{fail: previewShareErr("cd-atrium-previews", zrokSaid)}
	p := &Previews{Dir: t.TempDir(), B: b, Board: fstest.MapFS{}}
	if err := p.Save(PreviewConfig{Name: "cd-atrium-previews", On: true}); err == nil {
		t.Fatal("a name held by another share was taken")
	}
	if len(b.released) != 0 {
		t.Fatalf("atrium released %v, a share it did not make", b.released)
	}
	st, why := p.Status()
	if st != "failing" || !strings.Contains(why, "held by the zrok share abcd1234, which atrium has no record of making") {
		t.Fatalf("status %s %q", st, why)
	}
}

func TestAnyOtherFileIsSharedAsADownloadUnderItsNameAndACap(t *testing.T) {
	card := t.TempDir()
	_ = os.WriteFile(filepath.Join(card, "out.zip"), []byte("PK\x03\x04\x00zip"), 0o644)
	_ = os.WriteFile(filepath.Join(card, "notes.cfg"), []byte("AKIAIOSFODNN7EXAMPLE aws_secret_access_key=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"), 0o644)
	if f, err := os.Create(filepath.Join(card, "big.bin")); err == nil {
		_ = f.Truncate(PreviewMaxDownload + 1)
		_ = f.Close()
	}
	if k, ok := previewKindOf("out.zip"); !ok || k != "download" {
		t.Fatalf("out.zip is kind %q", k)
	}
	p := newPreviews(t)
	snap, err := SnapshotDownload(card, "out.zip", nil)
	if err != nil {
		t.Fatal(err)
	}
	snap.Card = "c"
	v, err := p.Publish(snap)
	if err != nil {
		t.Fatal(err)
	}
	rec := get(p.Handler(), http.MethodGet, "/p/"+v.ID+"/")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/octet-stream" || rec.Body.String() != "PK\x03\x04\x00zip" {
		t.Errorf("answered %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename=out.zip` {
		t.Errorf("Content-Disposition %q", cd)
	}
	if v.Kind != "download" {
		t.Errorf("listed as %q", v.Kind)
	}
	if _, err := SnapshotDownload(card, "big.bin", nil); err == nil || !strings.Contains(err.Error(), "over 25 MiB") {
		t.Errorf("a file over the cap: %v", err)
	}
	if _, err := SnapshotDownload(card, "notes.cfg", nil); err == nil {
		t.Error("a text file that holds a secret was shared as a download")
	}
}

func TestAMarkdownCarriesThePicturesItNamesAndNothingElseOfTheFolder(t *testing.T) {
	card := t.TempDir()
	_ = os.MkdirAll(filepath.Join(card, "d", "img"), 0o755)
	_ = os.WriteFile(filepath.Join(card, "d", "a.md"), []byte("# a\n\n![chart](img/chart%20one.png \"t\")\n<img src=\"./img/b.png\">\n"+
		"![gone](img/missing.png) ![out](../../etc/x.png) ![far](https://e.com/z.png)\n\n[ref]: img/c.png\n"), 0o644)
	for _, n := range []string{"chart one.png", "b.png", "c.png", "unused.png"} {
		_ = os.WriteFile(filepath.Join(card, "d", "img", n), []byte("PNG "+n), 0o644)
	}
	_ = os.WriteFile(filepath.Join(card, "d", "other.txt"), []byte("not named"), 0o644)
	snap, err := SnapshotMarkdown(card, "d/a.md", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range snap.Files {
		got = append(got, f.Rel)
	}
	if strings.Join(got, ",") != "d/a.md,d/img/chart one.png,d/img/b.png,d/img/c.png" {
		t.Fatalf("snapshot holds %q", got)
	}
	snap.Card = "c"
	p := newPreviews(t)
	v, err := p.Publish(snap)
	if err != nil {
		t.Fatal(err)
	}
	h := p.Handler()
	page := get(h, http.MethodGet, "/p/"+v.ID+"/").Body.String()
	if !strings.Contains(page, "img/chart one.png") {
		t.Errorf("the page's map does not name the picture: %s", page)
	}
	pg := p.FindByID(v.ID)
	rec := get(h, http.MethodGet, "/p/"+v.ID+"/f/"+strconv.Itoa(pg.Files["d/img/chart one.png"]))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Body.String() != "PNG chart one.png" {
		t.Errorf("the picture answered %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if rec := get(h, http.MethodGet, "/p/"+v.ID+"/f/9"); rec.Code != http.StatusNotFound {
		t.Errorf("a file the page did not name answered %d", rec.Code)
	}
}

func TestAPublicMarkdownPageHasTheBoardsRawButton(t *testing.T) {
	p := newPreviews(t)
	p.Board = api.EmbeddedBoard()
	v, err := p.Publish(PreviewSnapshot{Kind: "md", Path: "a.md", Card: "c", Files: []PreviewFile{{Rel: "a.md", Type: "text/plain", Data: []byte("# a")}}})
	if err != nil {
		t.Fatal(err)
	}
	h := p.Handler()
	if body := get(h, http.MethodGet, "/p/"+v.ID+"/").Body.String(); !strings.Contains(body, `<a class="raw" href="doc.md">Raw</a>`) {
		t.Errorf("the public markdown page has no Raw: %s", body)
	}
	if rec := get(h, http.MethodGet, "/p/"+v.ID+"/doc.md"); rec.Body.String() != "# a" {
		t.Errorf("Raw answered %q", rec.Body.String())
	}
}

func TestAPublicMarkdownPageNamesNoFolderOfTheMachine(t *testing.T) {
	p := newPreviews(t)
	v, err := p.Publish(PreviewSnapshot{Kind: "md", Path: "D:/worktrees/github/x/README.md", Card: "c", Files: []PreviewFile{
		{Rel: "D:/worktrees/github/x/README.md", Type: "text/plain", Data: []byte("# a")},
		{Rel: "D:/worktrees/github/x/img/a.png", Type: "image/png", Data: []byte("PNG")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	page := get(p.Handler(), http.MethodGet, "/p/"+v.ID+"/").Body.String()
	if strings.Contains(page, "worktrees") || !strings.Contains(page, "&#34;path&#34;:&#34;README.md&#34;") ||
		!strings.Contains(page, "&#34;img/a.png&#34;") {
		t.Errorf("the public page names where the files are: %s", page)
	}
}
