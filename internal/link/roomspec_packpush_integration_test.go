//go:build integration

package link

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

func packBench(t *testing.T) (*bench, *hubstore.Store) {
	t.Helper()
	b := newBench(t)
	st, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	b.proxy.SetRoomSpecs(st)
	return b, st
}

func packRoom(n *atomic.Int32) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/pack-sync", func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusAccepted)
	})
	return mux
}

func postStatus(t *testing.T, url, body string) (int, string) {
	t.Helper()
	res, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// APPLY TO ALL ROOMS NOW tells every attached room, and names one that does not take the notice.
func TestApplyToAllRoomsTellsEveryAttachedRoom(t *testing.T) {
	b, _ := packBench(t)
	var a, c atomic.Int32
	b.attach("room-a", packRoom(&a))
	b.attach("room-c", packRoom(&c))
	b.attach("old", http.NewServeMux())
	code, body := postStatus(t, b.front.URL+"/_hub/agent-pack/apply", "")
	var got PackPush
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != 200 {
		t.Fatalf("%d %s %v", code, body, err)
	}
	if strings.Join(got.Told, ",") != "room-a,room-c" || strings.Join(got.Unreached, ",") != "old" || a.Load() != 1 || c.Load() != 1 {
		t.Errorf("told %v unreached %v, rooms took %d and %d", got.Told, got.Unreached, a.Load(), c.Load())
	}
	if res, err := http.Get(b.front.URL + "/_hub/agent-pack/apply"); err != nil || res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("a GET of apply: %v %v", res, err)
	}
}

// CHANGING THE PACK IS TOLD TO THE ROOMS AT ONCE, and a bad repo is refused before anything is stored or told.
func TestSettingTheAgentPackTellsTheRooms(t *testing.T) {
	b, st := packBench(t)
	var n atomic.Int32
	b.attach("room-a", packRoom(&n))
	if code, _ := postStatus(t, b.front.URL+"/_hub/agent-pack", `{"repo":"--bad","by":"t"}`); code != http.StatusBadRequest {
		t.Fatalf("a bad repo = %d", code)
	}
	if repo, _, _ := st.AgentPack(); repo != "" || n.Load() != 0 {
		t.Fatalf("a refused pack was stored (%q) or told (%d)", repo, n.Load())
	}
	if code, body := postStatus(t, b.front.URL+"/_hub/agent-pack", `{"repo":"o/packs","by":"t"}`); code != 200 || !strings.Contains(body, `"main"`) {
		t.Fatalf("%d %s", code, body)
	}
	waitFor(t, 5*time.Second, func() bool { return n.Load() == 1 })
}

// A MOVED MIRROR TIP IS TOLD TO THE ROOMS, and the first look and an unchanged tip tell nobody.
func TestAMovedMirrorTipIsTold(t *testing.T) {
	b, st := packBench(t)
	var n atomic.Int32
	b.attach("room-a", packRoom(&n))
	if err := st.SetAgentPack("o/packs", "main"); err != nil {
		t.Fatal(err)
	}
	tip := "aaa"
	look := func() {
		b.proxy.packWatch(context.Background(), func(context.Context, string, string) string { return tip })
	}
	look()
	look()
	if n.Load() != 0 {
		t.Fatalf("told on the first look or an unchanged tip: %d", n.Load())
	}
	tip = "bbb"
	look()
	if n.Load() != 1 {
		t.Fatalf("a moved tip told %d rooms", n.Load())
	}
}
