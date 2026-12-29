//go:build integration

package link

import (
	"bufio"
	"context"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"github.com/dovholuknf/atrium/internal/store"
)

// A CARD'S PAGE ARRIVES WHOLE THROUGH THE HUB, its root-relative links rewritten, and the length it declares is the
// length of the body it sends.
func TestAPageThroughTheHubArrivesWholeWithItsLinksRewritten(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "atrium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "mock"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(work, "mock", "mock.html"),
		[]byte(`<link rel="stylesheet" href="/css/tokens.css"><link rel="stylesheet" href="/mock.css"><p>hello</p>`), 0o644)
	task, _, err := st.Register(store.Observed{WireName: "pg", Worktree: filepath.ToSlash(work), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}

	rg := newRig(t)
	rk, err := rg.enrol("r1", rg.secretFor("r1"))
	if err != nil {
		t.Fatal(err)
	}
	room := &Room{
		Name: "r1", Dial: Proven{Dialer: plain{addr: rg.addr}, Keys: rk},
		Handler: api.New(st).Handler(),
		T:       Timings{Beat: 200 * time.Millisecond, Warm: 1, Backoff: 50 * time.Millisecond},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = room.Run(ctx) }()
	waitFor(t, 10*time.Second, func() bool { _, ok := rg.attachedAs("r1"); return ok && room.State().Up })
	front := httptest.NewServer(NewProxy(rg.hub, nil, "", nil))
	t.Cleanup(front.Close)

	pre := "/room/r1/" + task.ID + "/files/"
	for _, p := range []string{"mock/", "mock/mock.html"} {
		res, err := http.Get(front.URL + pre + p + "?v=1")
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d, read %v", p, res.StatusCode, err)
		}
		got := string(b)
		if !strings.Contains(got, `href="`+pre+`_board/css/tokens.css"`) || !strings.Contains(got, `href="`+pre+`mock/mock.css"`) ||
			!strings.Contains(got, "<p>hello</p>") {
			t.Fatalf("%s arrived as %q", p, got)
		}
		if !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "sandbox ") {
			t.Fatalf("%s is not sandboxed", p)
		}
	}
}

// A ROOM LEARNS THE HOST FROM THE HUB on any request it forwards, and a browser cannot name it.
func TestTheHubForwardsItsSeenHostToTheRoomAndStripsABrowsersOwn(t *testing.T) {
	seenhost.Reset()
	t.Cleanup(seenhost.Reset)
	got := make(chan string, 4)
	rg := newRig(t)
	rk, err := rg.enrol("r1", rg.secretFor("r1"))
	if err != nil {
		t.Fatal(err)
	}
	room := &Room{
		Name: "r1", Dial: Proven{Dialer: plain{addr: rg.addr}, Keys: rk},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r.Header.Get(seenhost.HeaderName) }),
		T:       Timings{Beat: 200 * time.Millisecond, Warm: 1, Backoff: 50 * time.Millisecond},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = room.Run(ctx) }()
	waitFor(t, 10*time.Second, func() bool { _, ok := rg.attachedAs("r1"); return ok && room.State().Up })
	front := httptest.NewServer(NewProxy(rg.hub, nil, "", nil))
	t.Cleanup(front.Close)

	do := func() string {
		req, _ := http.NewRequest("GET", front.URL+"/room/r1/x", nil)
		req.Header.Set(seenhost.HeaderName, "http://evil")
		req.Header.Set("X-Atrium-Room", "r1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return <-got
	}
	if h := do(); h != "" {
		t.Fatalf("a browser's own header reached the room: %q", h)
	}
	seenhost.NoteBase("http://atrium.ziti")
	if h := do(); h != "http://atrium.ziti" {
		t.Fatalf("the room was told %q", h)
	}
}

// THE EVENT STREAM A BROWSER OPENS ON THE HUB is enough for the hub to know the host a launch's watch link uses. The paths
// are /v1/events/hub and /v1/events/room/<room>, which an exact match on /v1/events missed.
func TestABrowsersEventStreamOnTheHubRecordsItsHost(t *testing.T) {
	seenhost.Reset()
	t.Cleanup(seenhost.Reset)
	rg := newRig(t)
	front := httptest.NewServer(NewProxy(rg.hub, nil, "", nil))
	t.Cleanup(front.Close)
	for _, p := range []string{"/v1/events/hub", "/v1/events/room/room-g"} {
		seenhost.Reset()
		req, _ := http.NewRequest("GET", front.URL+p, nil)
		req.Host = "atrium.ziti"
		req.Header.Set("Sec-Fetch-Mode", "cors")
		req.Header.Set("Accept", "text/event-stream")
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		res, err := http.DefaultClient.Do(req.WithContext(ctx))
		if err == nil {
			res.Body.Close()
		}
		cancel()
		if got := seenhost.Base("none"); got != "http://atrium.ziti" {
			t.Fatalf("%s left the host as %q", p, got)
		}
	}
	seenhost.Reset()
	req, _ := http.NewRequest("GET", front.URL+"/v1/events/hub", nil)
	req.Host = "other"
	res, err := http.DefaultClient.Do(req)
	if err == nil {
		res.Body.Close()
	}
	if got := seenhost.Base("none"); got != "none" {
		t.Fatalf("a request with no Sec-Fetch-Mode was recorded as %q", got)
	}
}

// A BOARD OVER PLAIN HTTP ON A NAME, atrium.ziti, gets no Sec-Fetch headers from the browser, which sends them only to https
// and loopback. Its User-Agent is what tells it from the CLI.
func TestABrowserOnPlainHTTPWithNoFetchHeadersRecordsItsHost(t *testing.T) {
	seenhost.Reset()
	t.Cleanup(seenhost.Reset)
	rg := newRig(t)
	front := httptest.NewServer(NewProxy(rg.hub, nil, "", nil))
	t.Cleanup(front.Close)
	hit := func(ua string) {
		req, _ := http.NewRequest("GET", front.URL+"/v1/events/hub", nil)
		req.Host = "atrium.ziti"
		req.Header.Set("User-Agent", ua)
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		if res, err := http.DefaultClient.Do(req.WithContext(ctx)); err == nil {
			res.Body.Close()
		}
	}
	hit("Go-http-client/1.1")
	hit("curl/8.1")
	if got := seenhost.Base("none"); got != "none" {
		t.Fatalf("the CLI's request was recorded as %q", got)
	}
	hit("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148")
	if got := seenhost.Base("none"); got != "http://atrium.ziti" {
		t.Fatalf("the phone's request was recorded as %q", got)
	}
}

// A CARD'S FILES ARE REACHED BY ITS NAME THROUGH A HUB WITH TWO ROOMS, a done card too, and a name that is on the other
// room or on neither answers clearly and never serves a file.
func TestAPageByNameThroughAHubWithTwoRoomsReachesTheRightCardOrRefuses(t *testing.T) {
	rg := newRig(t)
	for i, name := range []string{"r1", "r2"} {
		st, err := store.Open(filepath.Join(t.TempDir(), "atrium.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		work := t.TempDir()
		_ = os.WriteFile(filepath.Join(work, "a.html"), []byte("<p>from "+name+"</p>"), 0o644)
		task, _, err := st.Register(store.Observed{WireName: "card" + name, Worktree: filepath.ToSlash(work), Runner: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if err := st.SetStatus(task.ID, "done"); err != nil {
				t.Fatal(err)
			}
		}
		rk, err := rg.enrol(name, rg.secretFor(name))
		if err != nil {
			t.Fatal(err)
		}
		room := &Room{
			Name: name, Dial: Proven{Dialer: plain{addr: rg.addr}, Keys: rk},
			Handler: api.New(st).Handler(),
			T:       Timings{Beat: 200 * time.Millisecond, Warm: 1, Backoff: 50 * time.Millisecond},
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go func() { _ = room.Run(ctx) }()
		waitFor(t, 10*time.Second, func() bool { _, ok := rg.attachedAs(name); return ok && room.State().Up })
	}
	front := httptest.NewServer(NewProxy(rg.hub, nil, "", nil))
	t.Cleanup(front.Close)
	get := func(room, card string) (int, string) {
		res, err := http.Get(front.URL + "/room/" + room + "/" + card + "/files/a.html")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	for _, c := range []struct{ room, card string }{{"r1", "cardr1"}, {"r2", "cardr2"}} {
		if code, body := get(c.room, c.card); code != http.StatusOK || !strings.Contains(body, "<p>from "+c.room+"</p>") {
			t.Fatalf("%s/%s answered %d %q", c.room, c.card, code, body)
		}
	}
	for _, c := range []struct{ room, card string }{{"r1", "cardr2"}, {"r2", "cardr1"}, {"r1", "nobody"}} {
		if code, body := get(c.room, c.card); code == http.StatusOK || strings.Contains(body, "<p>from") {
			t.Fatalf("%s/%s answered %d %q", c.room, c.card, code, body)
		}
	}
}

// A LIVE PREVIEW ACROSS THE HUB: with the hub's live previews flag on, a card's html page carries the watcher, the watch stream
// pushes a new signature when the file is rewritten and says gone when it is deleted, on the page route and the view route. With it off, the page is untouched.
func TestALivePreviewWorksThroughTheHub(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "atrium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	work := t.TempDir()
	file := filepath.Join(work, "report.html")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		later := time.Now().Add(time.Duration(len(s)+int(time.Now().UnixNano()%1000)) * time.Millisecond)
		_ = os.Chtimes(file, later, later)
	}
	write("<html><body><p>one</p></body></html>")
	task, _, err := st.Register(store.Observed{WireName: "lv", Worktree: filepath.ToSlash(work), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	rg := newRig(t)
	rk, err := rg.enrol("r1", rg.secretFor("r1"))
	if err != nil {
		t.Fatal(err)
	}
	room := &Room{
		Name: "r1", Dial: Proven{Dialer: plain{addr: rg.addr}, Keys: rk},
		Handler: api.New(st).Handler(),
		T:       Timings{Beat: 200 * time.Millisecond, Warm: 1, Backoff: 50 * time.Millisecond},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = room.Run(ctx) }()
	waitFor(t, 10*time.Second, func() bool { _, ok := rg.attachedAs("r1"); return ok && room.State().Up })
	px := NewProxy(rg.hub, nil, "", nil)
	hub := &memSettings{m: map[string]string{boardflags.Setting: `{"previewlive":false}`}}
	px.SetInventory(flagStock{&remembering{}, hub})
	front := httptest.NewServer(px)
	t.Cleanup(front.Close)

	pre := front.URL + "/room/r1/" + task.ID + "/files/"
	get := func(method, u string) (int, http.Header, string) {
		req, _ := http.NewRequest(method, u, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header, string(b)
	}
	if _, _, body := get("GET", pre+"report.html"); strings.Contains(body, "__watch") {
		t.Fatalf("the switch is off and the page carries the watcher: %q", body)
	}
	_ = hub.SetHubSetting(boardflags.Setting, `{"previewlive":true}`)
	_, _, body := get("GET", pre+"report.html")
	if !strings.Contains(body, `<script src="?__watch=js"></script></body>`) {
		t.Fatalf("the page did not get the watcher: %q", body)
	}
	if _, h, js := get("GET", pre+"report.html?__watch=js"); !strings.Contains(h.Get("Content-Type"), "javascript") || !strings.Contains(js, "location.reload") {
		t.Fatalf("the watcher script arrived as %q: %q", h.Get("Content-Type"), js)
	}
	sctx, scancel := context.WithCancel(ctx)
	t.Cleanup(scancel)
	stream := func(u string) <-chan string {
		req, _ := http.NewRequestWithContext(sctx, "GET", u, nil)
		req.Header.Set("X-Atrium-Room", "r1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
			t.Fatalf("the watch answered %q", ct)
		}
		out := make(chan string, 16)
		go func() {
			defer res.Body.Close()
			sc := bufio.NewScanner(res.Body)
			for sc.Scan() {
				if v, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
					out <- v
				}
			}
		}()
		return out
	}
	next := func(ch <-chan string) string {
		t.Helper()
		select {
		case v := <-ch:
			return v
		case <-time.After(10 * time.Second):
			t.Fatal("the stream said nothing")
			return ""
		}
	}
	page := stream(pre + "report.html?__watch=sse")
	view := stream(front.URL + "/v1/tasks/" + task.ID + "/files/view?path=report.html&watch=1")
	first := next(page)
	next(view)
	write("<html><body><p>two</p></body></html>")
	if second := next(page); second == first || second == "gone" {
		t.Fatalf("the stream did not move when the file was rewritten: %q then %q", first, second)
	}
	if v := next(view); v == "gone" {
		t.Fatalf("the view stream said gone for a rewrite")
	}
	_ = os.Remove(file)
	if v := next(page); v != "gone" {
		t.Fatalf("a deleted file pushed %q", v)
	}
}

// THE SHARE BAR THROUGH THE HUB: a flag the board sets on the hub from one origin is the room's answer for a page
// opened on another, and a browser's own header or cookie is not.
func TestTheHubCarriesThePreviewsFlagToTheRoomForTheShareBar(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "atrium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	work := t.TempDir()
	_ = os.WriteFile(filepath.Join(work, "a.html"), []byte("<p>hello</p>"), 0o644)
	_ = os.WriteFile(filepath.Join(work, "r.pdf"), []byte("%PDF-1.4"), 0o644)
	task, _, err := st.Register(store.Observed{WireName: "sb", Worktree: filepath.ToSlash(work), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	rg := newRig(t)
	rk, err := rg.enrol("r1", rg.secretFor("r1"))
	if err != nil {
		t.Fatal(err)
	}
	room := &Room{
		Name: "r1", Dial: Proven{Dialer: plain{addr: rg.addr}, Keys: rk},
		Handler: api.New(st).Handler(),
		T:       Timings{Beat: 200 * time.Millisecond, Warm: 1, Backoff: 50 * time.Millisecond},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = room.Run(ctx) }()
	waitFor(t, 10*time.Second, func() bool { _, ok := rg.attachedAs("r1"); return ok && room.State().Up })
	px := NewProxy(rg.hub, nil, "", nil)
	px.SetInventory(flagStock{&remembering{}, &memSettings{m: map[string]string{}}})
	front := httptest.NewServer(px)
	t.Cleanup(front.Close)

	setFlags := func(host, flags string) {
		req, _ := http.NewRequest("PUT", front.URL+"/v1/flags", strings.NewReader(`{"flags":`+flags+`}`))
		req.Host = host
		req.Header.Set("Origin", "http://"+host)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("setting the flags on %s answered %d %q", host, res.StatusCode, b)
		}
	}
	open := func(dest string, spoof bool) string {
		req, _ := http.NewRequest("GET", front.URL+"/room/r1/"+task.ID+"/files/a.html", nil)
		req.Host = "atrium.ziti"
		req.Header.Set("Sec-Fetch-Dest", dest)
		if spoof {
			req.AddCookie(&http.Cookie{Name: "atrium_previews", Value: "1"})
			req.AddCookie(&http.Cookie{Name: "atrium_markup", Value: "1"})
			req.Header.Set(api.PreviewsHeader, "1")
			req.Header.Set(api.MarkupHeader, "1")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	if body := open("document", true); strings.Contains(body, "share-grp") || !strings.Contains(body, "js/verdict.js") {
		t.Fatalf("a browser's own header or cookie drew the bar: %q", body)
	}
	if body := open("iframe", true); strings.Contains(body, "pagemarkframe") {
		t.Fatalf("a browser's own markup header put the helper in: %q", body)
	}
	setFlags("127.0.0.1", `{"previews":true,"markup":true}`)
	if body := open("document", false); !strings.Contains(body, `id="share-grp"`) || !strings.Contains(body, `src="./a.html?__frame=1"`) ||
		!strings.Contains(body, `data-markup="1"`) {
		t.Fatalf("the flags set on another origin did not draw the bar and mark-up: %q", body)
	}
	if body := open("iframe", false); !strings.Contains(body, "js/pagemarkframe.js") {
		t.Fatalf("the hub's markup flag did not reach the room: %q", body)
	}
	pdf := ""
	{
		req, _ := http.NewRequest("GET", front.URL+"/room/r1/"+task.ID+"/files/r.pdf", nil)
		req.Header.Set("Sec-Fetch-Dest", "document")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		_, after, _ := strings.Cut(string(b), `<iframe class="pdf" src="`)
		pdf, _, _ = strings.Cut(after, `"`)
	}
	req, _ := http.NewRequest("GET", front.URL+html.UnescapeString(pdf), nil)
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/pdf" || string(b) != "%PDF-1.4" {
		t.Fatalf("the PDF frame %q through the hub: %d %q %q", pdf, res.StatusCode, res.Header.Get("Content-Type"), b)
	}
	setFlags("atrium.ziti", `{"previews":false}`)
	if body := open("document", false); strings.Contains(body, "share-grp") {
		t.Fatalf("turning previews off on the hub left the bar: %q", body)
	}
	req, _ = http.NewRequest("GET", front.URL+"/v1/flags", nil)
	req.Host = "localhost"
	req.Header.Set("X-Atrium-Room", "r1")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(b), `"previews":false`) || !strings.Contains(string(b), `"set":true`) {
		t.Fatalf("a room-scoped board read the flags as %q", b)
	}
}

// flagStock is an Inventory with a setting table, as the hub's store is.
type flagStock struct {
	*remembering
	*memSettings
}
