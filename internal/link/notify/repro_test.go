package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

type roundFn func(*http.Request) (*http.Response, error)

func (f roundFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Quality audit, pass 2 example 4: a renewal in flight when auto-approve goes off cannot be the room's last word.
func TestReproLeaseRenewalInFlightDoesNotOutliveTheSwitch(t *testing.T) {
	var mu sync.Mutex
	var applied []int // lease seconds in the order each request finished at the room
	inFlight := make(chan struct{}, 1)
	zeroApplied := make(chan struct{}, 1)
	gate := make(chan struct{})
	rt := roundFn(func(r *http.Request) (*http.Response, error) {
		var in struct {
			Seconds int `json:"seconds"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &in)
		if in.Seconds > 0 {
			inFlight <- struct{}{}
			<-gate
		}
		mu.Lock()
		applied = append(applied, in.Seconds)
		mu.Unlock()
		if in.Seconds == 0 {
			zeroApplied <- struct{}{}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(http.NoBody)}, nil
	})
	a := NewAutoApprover(Calls{
		Rooms:      func() []wire.Attached { return []wire.Attached{{Name: "alpha"}} },
		HostFor:    func(room string) string { return room + ".test" },
		RoomClient: func(string) *http.Client { return &http.Client{Transport: rt} },
		Subscribe:  func(string) (<-chan wire.Event, func()) { return make(chan wire.Event), func() {} },
	})
	a.watch(nil)
	select {
	case <-inFlight: // the first renewal tick has posted and is held at the room
	case <-time.After(45 * time.Second):
		t.Fatal("no renewal was posted")
	}
	off := make(chan struct{})
	go func() { a.unwatch(); close(off) }()
	select {
	case <-zeroApplied:
	case <-time.After(500 * time.Millisecond): // wait: a fixed unwatch holds the zero back until the renewal returns
	}
	close(gate)
	select {
	case <-off:
	case <-time.After(10 * time.Second):
		t.Fatal("unwatch never returned")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(applied) == 0 || applied[len(applied)-1] != 0 {
		t.Fatalf("the room's last lease word was %v, wanted it to end on 0", applied)
	}
}
