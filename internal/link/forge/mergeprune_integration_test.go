//go:build integration

package forge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

type roomTrip struct{ h http.Handler }

func (r roomTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w.Result(), nil
}

func TestARoomThatAttachesIsAskedEachLandingOnceInOneRequest(t *testing.T) {
	st, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	land := func(branch, c string) {
		t.Helper()
		m, _, err := st.MergeAsked(hubstore.MergeAsk{Repo: "github.com/o/r", Branch: branch, SHA: strings.Repeat(c, 40)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.MergeMove(hubstore.MergeStep{N: m.N, To: hubstore.MergeMerging}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.MergeMove(hubstore.MergeStep{N: m.N, To: hubstore.MergeLanded,
			Candidate: strings.Repeat("f", 40)}); err != nil {
			t.Fatal(err)
		}
	}
	land("claude/a", "a")
	land("claude/b", "b")
	land("claude/a", "c")
	land("claude/a", "c")

	var mu sync.Mutex
	var calls [][]string
	out := map[string]bool{"claude/b": true}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/git/merge/prunes", func(w http.ResponseWriter, r *http.Request) {
		var in gitsync.MergePrunes
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		defer mu.Unlock()
		var got []string
		var ans []gitsync.MergePruneAnswer
		for _, p := range in.Prunes {
			got = append(got, p.Branch+"@"+p.SHA[:1])
			if out[p.Branch] {
				ans = append(ans, gitsync.MergePruneAnswer{Kept: "checked out at w"})
			} else {
				ans = append(ans, gitsync.MergePruneAnswer{Kept: "no such branch here", Final: true})
			}
		}
		calls = append(calls, got)
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": ans})
	})
	p := New(Calls{BacklogStore: func() *hubstore.Store { return st }, HubUp: func() bool { return true },
		Rooms: func() []wire.Attached { return []wire.Attached{{Name: "Room-E", Git: true}} },
		Has:   func(string) bool { return true }, Transport: func(string) http.RoundTripper { return roomTrip{mux} }})
	attach := func(want string) {
		t.Helper()
		mu.Lock()
		calls = nil
		mu.Unlock()
		p.MergePruneRoom("Room-E")
		mu.Lock()
		defer mu.Unlock()
		got := ""
		for _, c := range calls {
			got += "[" + strings.Join(c, " ") + "]"
		}
		if got != want {
			t.Fatalf("asked %s, want %s", got, want)
		}
	}
	attach("[claude/a@c claude/b@b claude/a@a]")
	attach("[claude/b@b]")
	out["claude/b"] = false
	attach("[claude/b@b]")
	attach("")
	land("claude/d", "d")
	attach("[claude/d@d]")
	attach("")
}
