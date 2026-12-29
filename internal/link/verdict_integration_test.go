//go:build integration

package link

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/store"
)

func passVerdict(t *testing.T, x *backlogRig, method, body string) map[string]any {
	t.Helper()
	res := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)),
		Request: &http.Request{Method: method, URL: &url.URL{Path: "/v1/tasks/01a/verdict"}}}
	if err := x.p.rewrite(res); err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	if res.ContentLength != int64(len(raw)) {
		t.Fatalf("content length %d for %d bytes", res.ContentLength, len(raw))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}

func TestAVerdictIsRecordedOnTheItemAndApprovesOnlyAReviewedMock(t *testing.T) {
	x := newBacklogRig(t)
	st := x.p.backlogStore()
	answer := func(item, page, verdict string) string {
		return js(map[string]any{"card": "maker", "path": page, "item": item, "verdict": map[string]any{"path": page, "verdict": verdict, "note": "smaller"}})
	}
	stage := func(id string) string {
		f, err := st.FlowGet(id)
		if err != nil {
			t.Fatal(err)
		}
		return f.Stage
	}
	if err := st.SetMockStages(true); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"f-ui", "f-plain"} {
		if _, err := st.ItemFile(hubstore.ItemNew{ID: id, Dept: "fabric", Title: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.FlowSetStage(hubstore.FlowSet{ItemID: "f-ui", Stage: "mocked", UI: true, By: "author"}); err != nil {
		t.Fatal(err)
	}

	out := passVerdict(t, x, "POST", answer("f-ui", "mock/a.html", "approve"))
	if out["recorded"] != true || out["held"] != true || stage("f-ui") != "mocked" {
		t.Fatalf("at mocked: %v, stage %s", out, stage("f-ui"))
	}
	if _, err := st.MockReviewAdd(hubstore.FlowMockReview{ItemID: "f-ui", Verdict: "ready", By: "rev", MockRef: "/room/r/c/files/mock/a.html"}); err != nil {
		t.Fatal(err)
	}
	if out = passVerdict(t, x, "GET", answer("f-ui", "mock/a.html", "approve")); out["recorded"] != true || out["held"] != nil || stage("f-ui") != "mock-reviewed" {
		t.Fatalf("a read moved or misread the item: %v, stage %s", out, stage("f-ui"))
	}
	passVerdict(t, x, "POST", answer("f-ui", "mock/a.html", "changes"))
	passVerdict(t, x, "POST", answer("f-ui", "docs/other.html", "approve"))
	if stage("f-ui") != "mock-reviewed" {
		t.Fatalf("changes, or another page, moved the item to %s", stage("f-ui"))
	}
	passVerdict(t, x, "POST", answer("f-ui", "mock/a.html", "approve"))
	if f, _ := st.FlowGet("f-ui"); f.Stage != "approved" || f.ChangedBy != "board" {
		t.Fatalf("the reviewed mock was not approved: %+v", f)
	}
	b, _ := st.ItemGet("f-ui")
	if !strings.Contains(b.Body, "Changes requested on mock/a.html of maker: smaller") || !strings.Contains(b.Body, "Approved docs/other.html of maker.") {
		t.Fatalf("the item says %q", b.Body)
	}

	if out = passVerdict(t, x, "POST", answer("f-plain", "a.html", "approve")); out["recorded"] != true {
		t.Fatalf("an item outside the flow: %v", out)
	}
	if out = passVerdict(t, x, "POST", answer("f-gone", "a.html", "approve")); out["recorded"] != false || out["card"] != "maker" {
		t.Fatalf("an item that is not there: %v", out)
	}
	if out = passVerdict(t, x, "POST", answer("", "a.html", "approve")); out["recorded"] != nil {
		t.Fatalf("a card with no item: %v", out)
	}
}

func TestOnlyACardsVerdictPathIsRecorded(t *testing.T) {
	for p, want := range map[string]bool{"/v1/tasks/a/verdict": true, "/v1/tasks/verdict": false, "/v1/tasks/a/b/verdict": false,
		"/v1/tasks/a/message": false, "/room/r/a/files/verdict": false} {
		if verdictPath(httptest.NewRequest("GET", p, nil).URL.Path) != want {
			t.Errorf("%s: not %v", p, want)
		}
	}
}

// THE CLICK THROUGH THE HUB: a room's real answer passes back with the record on it, asked for by the card's bare id.
func TestAVerdictThroughTheHubReachesTheRoomAndTheItem(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "atrium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	work := t.TempDir()
	_ = os.WriteFile(filepath.Join(work, "a.html"), []byte("<p>hello</p>"), 0o644)
	task, _, err := st.Register(store.Observed{WireName: "vd", Worktree: filepath.ToSlash(work), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetTags(task.ID, []string{WorkTagPrefix + "f-x"}); err != nil {
		t.Fatal(err)
	}
	srv := api.New(st)
	srv.Message = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"delivered":"terminal"}`)) }
	rg := newRig(t)
	rk, err := rg.enrol("r1", rg.secretFor("r1"))
	if err != nil {
		t.Fatal(err)
	}
	room := &Room{
		Name: "r1", Dial: Proven{Dialer: plain{addr: rg.addr}, Keys: rk},
		Handler: srv.Handler(),
		T:       Timings{Beat: 200 * time.Millisecond, Warm: 1, Backoff: 50 * time.Millisecond},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = room.Run(ctx) }()
	waitFor(t, 10*time.Second, func() bool { _, ok := rg.attachedAs("r1"); return ok && room.State().Up })
	px := NewProxy(rg.hub, nil, "", nil)
	hs, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hs.Close() })
	px.SetBacklog(hs)
	if _, err := hs.ItemFile(hubstore.ItemNew{ID: "f-x", Dept: "fabric", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(px)
	t.Cleanup(front.Close)

	for _, id := range []string{task.ID, "r1~" + task.ID} {
		req, _ := http.NewRequest("POST", front.URL+"/v1/tasks/"+id+"/verdict", strings.NewReader(`{"path":"a.html","verdict":"approve"}`))
		req.Header.Set("Origin", front.URL)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || !strings.Contains(string(b), `"recorded":true`) || !strings.Contains(string(b), `"delivered":"terminal"`) {
			t.Fatalf("%s: %d %s", id, res.StatusCode, b)
		}
	}
	if it, _ := hs.ItemGet("f-x"); strings.Count(it.Body, "Approved a.html of ") != 2 {
		t.Fatalf("the item says %q", it.Body)
	}
}
