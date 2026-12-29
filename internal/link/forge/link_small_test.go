package forge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link/notify"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// roundFn is an http.RoundTripper that is one function.
type roundFn func(*http.Request) (*http.Response, error)

func (f roundFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(code int, body string, hdr ...string) *http.Response {
	h := http.Header{}
	for i := 0; i+1 < len(hdr); i += 2 {
		h.Set(hdr[i], hdr[i+1])
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

// claimService is a hub with two attached rooms and a claim store, whose rooms answer through rt.
func claimService(t *testing.T, rt roundFn) (*Service, *hubstore.Store) {
	t.Helper()
	st, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rooms := []wire.Attached{{Name: "alpha"}, {Name: "zed"}}
	p := New(Calls{
		RecordAudit: func(string, string, string) {},
		Rooms:       func() []wire.Attached { return rooms },
		Has:         func(string) bool { return true },
		RoomClient:  func(string) *http.Client { return &http.Client{Transport: rt} },
		RoomGet:     func(context.Context, string, string, any) bool { return false },
		MarkedRooms: func() map[string]bool { return nil },
		Deliverer:   func() Deliverer { return nil },
	})
	p.prc = st
	return p, st
}

// a review the new room refused does not move the claim.
func TestReproRefusedImportLeavesTheClaimWhereItWas(t *testing.T) {
	p, st := claimService(t, func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/v1/prs/export"):
			return reply(200, "gz", "X-Atrium-PR-ID", "old1"), nil
		case strings.HasSuffix(r.URL.Path, "/v1/prs/import"):
			return reply(500, `{"error":"the import is refused"}`), nil
		}
		return reply(404, ""), nil
	})
	if _, _, err := st.ClaimPR("k", "alpha", ""); err != nil {
		t.Fatal(err)
	}
	_, err := p.claimPR(context.Background(), st, "zed", prClaimAsk{Key: "k", Take: true})
	c, _ := st.PRClaimOf("k")
	if c.Room != "alpha" {
		t.Fatalf("the claim is on %q after zed's import was refused (error returned: %v)", c.Room, err)
	}
}

// a merge reason cut at the cap is still valid UTF-8.
func TestReproCutReasonKeepsValidUTF8(t *testing.T) {
	for _, pad := range []string{"", "a"} {
		if got := cutReason(pad + strings.Repeat("é", hubstore.MergeReasonMax)); !utf8.ValidString(got) {
			t.Fatalf("cutReason with pad %q ends in broken UTF-8: %q", pad, got[len(got)-8:])
		}
	}
}

// raiseStore is a growl store that can only raise, and fails the first time.
type raiseStore struct {
	notify.GrowlStore
	mu     sync.Mutex
	failed bool
	raised int
}

func (r *raiseStore) Raise(string, notify.GrowlRow) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.failed {
		r.failed = true
		return false, errors.New("the store is busy")
	}
	r.raised++
	return true, nil
}

func (r *raiseStore) End(string) (bool, error) { return false, nil }

// an offline warning that failed to raise is raised on the next pass.
func TestReproOfflineWarningIsRetriedAfterARaiseFailure(t *testing.T) {
	p, st := claimService(t, func(*http.Request) (*http.Response, error) { return reply(404, ""), nil })
	p.Has = func(string) bool { return false }
	if _, _, err := st.ClaimPR("k", "alpha", ""); err != nil {
		t.Fatal(err)
	}
	rs := &raiseStore{}
	g := notify.NewGrowler(rs)
	p.PRWarnSweep(g)
	p.PRWarnSweep(g)
	if rs.raised != 1 {
		t.Fatalf("the warning was raised %d times after a failed first try and a second pass, wanted 1", rs.raised)
	}
}
