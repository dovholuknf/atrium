//go:build integration

package link

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/seenhost"
)

func TestDoneRefusesALinkOnTheWorkersMachine(t *testing.T) {
	for _, bad := range []string{"mock at http://127.0.0.1:7931/", "see localhost:8080", "FILE:///tmp/x.html"} {
		for name, in := range map[string]doneInput{
			"line": {SHA: "abc1234", Line: bad}, "why": {SHA: "abc1234", Why: bad},
			"unverified": {SHA: "abc1234", Unverified: bad}, "artifact": {Artifact: bad},
		} {
			d, got := fakeEnd()
			_, _, err := d.Done(context.Background(), nil, in)
			if err == nil || !strings.Contains(err.Error(), "atrium_link") || len(*got) != 0 {
				t.Fatalf("%s %q: err = %v, recorded %d, want the rule and nothing recorded", name, bad, err, len(*got))
			}
		}
	}
}

func TestBlockedRefusesALinkOnTheWorkersMachine(t *testing.T) {
	d, got := fakeEnd()
	_, _, err := d.Blocked(context.Background(), nil, blockedInput{Reason: "open http://127.0.0.1:7931/ to see it"})
	if err == nil || !strings.Contains(err.Error(), "atrium_link") || len(*got) != 0 {
		t.Fatalf("err = %v, recorded %d, want the rule and nothing recorded", err, len(*got))
	}
}

func TestSayFromAWorkerRefusesALinkOnTheWorkersMachine(t *testing.T) {
	sent := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
				{"id": "w1", "wire_name": "worker", "status": "running", "tags": []string{SubagentTag}},
				{"id": "d1", "wire_name": "boss", "status": "running"},
			}})
		case strings.HasSuffix(r.URL.Path, "/message"):
			sent = true
			_ = json.NewEncoder(w).Encode(map[string]any{"delivered": "terminal"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	_, _, err := c.sayHandler(context.Background(), ctlReq("worker", "r1"), sayInput{To: "boss", Text: "see http://127.0.0.1:7931/"})
	if err == nil || !strings.Contains(err.Error(), "atrium_link") || sent {
		t.Fatalf("worker say: err = %v, sent = %v, want the rule and nothing sent", err, sent)
	}
	if _, _, err := c.sayHandler(context.Background(), ctlReq("boss", "r1"), sayInput{To: "worker", Text: "try localhost:3000"}); err != nil || !sent {
		t.Fatalf("a director's say was refused: err = %v, sent = %v", err, sent)
	}
}

func TestLinkAnswersTheBoardLinkForAFileInTheCard(t *testing.T) {
	seenhost.Reset()
	t.Cleanup(seenhost.Reset)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
			{"id": "w1", "wire_name": "worker", "status": "running"},
		}})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	_, out, err := c.linkHandler(context.Background(), ctlReq("worker", "room-d"), linkInput{Path: "./.uncommitted/preview/a b.html"})
	if err != nil {
		t.Fatal(err)
	}
	if want := srv.URL + "/room/room-d/w1/files/.uncommitted/preview/a%20b.html"; out.URL != want {
		t.Fatalf("url = %q, want %q", out.URL, want)
	}
	for _, bad := range []string{"", "../x", "/etc/passwd", "a/../../x"} {
		if _, _, err := c.linkHandler(context.Background(), ctlReq("worker", "room-d"), linkInput{Path: bad}); err == nil {
			t.Fatalf("path %q was not refused", bad)
		}
	}
	if _, _, err := c.linkHandler(context.Background(), ctlReq("", ""), linkInput{Path: "x.html"}); err == nil {
		t.Fatal("a call with no card was not refused")
	}
}

func TestLinkAnswersOneLinkPerPathInOneCall(t *testing.T) {
	seenhost.Reset()
	t.Cleanup(seenhost.Reset)
	asks := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tasks" {
			asks++
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
			{"id": "w1", "wire_name": "worker", "status": "running"},
		}})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	var paths []string
	for i := range 16 {
		paths = append(paths, fmt.Sprintf("slides/s%02d.html", i))
	}
	paths = append(paths[:3], append([]string{"../x"}, paths[3:]...)...)
	_, out, err := c.linkHandler(context.Background(), ctlReq("worker", "room-d"), linkInput{Paths: paths})
	if err != nil || len(out.Links) != 17 || out.URL != "" {
		t.Fatalf("links = %+v, err = %v", out, err)
	}
	for i, l := range out.Links {
		if l.Path != paths[i] {
			t.Fatalf("link %d is for %q, want %q", i, l.Path, paths[i])
		}
		if i == 3 {
			if l.URL != "" || l.Error == "" {
				t.Fatalf("a bad path got %+v", l)
			}
			continue
		}
		if want := srv.URL + "/room/room-d/w1/files/" + paths[i]; l.URL != want || l.Error != "" {
			t.Fatalf("link %d = %+v, want %q", i, l, want)
		}
	}
	if asks != 1 {
		t.Fatalf("the card was looked up %d times, want once", asks)
	}
}

func TestLinkNamesTheCardWhenTheRoomHasNameLinksOn(t *testing.T) {
	seenhost.Reset()
	t.Cleanup(seenhost.Reset)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/settings" {
			_ = json.NewEncoder(w).Encode(map[string]any{"name_links": true})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
			{"id": "w1", "wire_name": "sg3/worker", "status": "running"},
		}})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	_, out, err := c.linkHandler(context.Background(), ctlReq("sg3/worker", "room-d"), linkInput{Path: "a.html"})
	if err != nil {
		t.Fatal(err)
	}
	if want := srv.URL + "/room/room-d/worker/files/a.html"; out.URL != want {
		t.Fatalf("url = %q, want %q", out.URL, want)
	}
}

func TestLinkAnswersACardsReadableLinkByIdHandleOrHandleAtRoom(t *testing.T) {
	seenhost.Reset()
	t.Cleanup(seenhost.Reset)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
			{"id": "w1", "wire_name": "sg3/worker", "status": "running"},
		}})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	for _, who := range []string{"w1", "worker", "sg3/worker"} {
		_, out, err := c.linkHandler(context.Background(), ctlReq("boss", "room-d"), linkInput{Card: who})
		if want := srv.URL + "/room-d/terminal/worker"; err != nil || out.URL != want {
			t.Fatalf("%s: url = %q, err = %v, want %q", who, out.URL, err, want)
		}
	}
	if _, _, err := c.linkHandler(context.Background(), ctlReq("boss", "room-d"), linkInput{Card: "nobody"}); err == nil {
		t.Fatal("a card nobody holds got a link")
	}
}
