//go:build integration

package link

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// streamer is a room that answers `/v1/events` and says what it is told to.
func streamer(say <-chan string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"tasks":[]}`)
			return
		}
		f, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flush", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		f.Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case line, ok := <-say:
				if !ok {
					return
				}
				fmt.Fprint(w, line)
				f.Flush()
			}
		}
	})
}

func sse(kind, data string) string { return "event: " + kind + "\ndata: " + data + "\n\n" }

// listen opens a stream and reads events off it.
func listen(t *testing.T, url string) (<-chan wire.Event, func()) {
	t.Helper()
	// The wait for the stream's headers is bounded: with none the request would
	// block until the whole run timed out. The bound is off once they arrive.
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "text/event-stream")
	opening := time.AfterFunc(30*time.Second, cancel)
	res, err := http.DefaultClient.Do(req)
	if !opening.Stop() && err != nil {
		t.Fatalf("the stream at %s sent no headers within 30s: %v", url, err)
	}
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("the stream answered %d", res.StatusCode)
	}
	return readSSE(res), func() { res.Body.Close(); cancel() }
}

// readSSE reads events off a stream already open.
func readSSE(res *http.Response) <-chan wire.Event {
	out := make(chan wire.Event, 16)
	go func() {
		defer close(out)
		br := bufio.NewReader(res.Body)
		kind, data := "", ""
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if data != "" {
					out <- wire.Event{Kind: kind, Data: []byte(data)}
				}
				kind, data = "", ""
			case strings.HasPrefix(line, "event: "):
				kind = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return out
}

func waitEvent(t *testing.T, ch <-chan wire.Event, kind string) wire.Event {
	t.Helper()
	// An upper bound, not a wait: it returns the moment the event arrives. Some callers start a PowerShell script first,
	// and on a loaded runner that alone takes longer than 5s.
	deadline := time.After(30 * time.Second)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				t.Fatalf("the stream ended before a %q event", kind)
			}
			if e.Kind == kind {
				return e
			}
		case <-deadline:
			t.Fatalf("no %q event arrived", kind)
		}
	}
}

// sayUntil says again every poll until got takes an event off the stream, since a pump takes a moment to attach.
func sayUntil(t *testing.T, ch <-chan wire.Event, limit time.Duration, what string, say func(), got func(wire.Event) bool) {
	t.Helper()
	tick := time.NewTicker(testwait.HTTP)
	defer tick.Stop()
	deadline := time.After(limit)
	for say(); ; {
		select {
		case e, ok := <-ch:
			if !ok {
				t.Fatalf("the stream ended before %s", what)
			}
			if got(e) {
				return
			}
		case <-tick.C:
			say()
		case <-deadline:
			t.Fatal(what)
		}
	}
}

func waitEventSaying(t *testing.T, ch <-chan wire.Event, kind string, say func()) wire.Event {
	t.Helper()
	var out wire.Event
	sayUntil(t, ch, 30*time.Second, fmt.Sprintf("no %q event arrived", kind), say, func(e wire.Event) bool {
		out = e
		return e.Kind == kind
	})
	return out
}

// offer sends unless the room's buffer is full, which a resend never needs to wait on.
func offer(say chan<- string, line string) {
	select {
	case say <- line:
	default:
	}
}

func fields(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("the payload was not an object: %s", raw)
	}
	return obj
}

// THE MERGED STREAM: every room, one connection, and every event says where it
// came from and carries an id the board can click.
func TestTheHubStreamCarriesEveryRoomTagged(t *testing.T) {
	a, b := make(chan string, 4), make(chan string, 4)
	front, _, done := two(t, streamer(a), streamer(b))
	defer done()

	ch, shut := listen(t, front.URL+"/v1/events/hub")
	defer shut()

	seen := map[string]string{}
	sayUntil(t, ch, 8*time.Second, "both rooms to be seen", func() {
		offer(a, sse("task", `{"id":"card1","title":"from alpha"}`))
		offer(b, sse("task", `{"id":"card2","title":"from beta"}`))
	}, func(e wire.Event) bool {
		if e.Kind != "task" {
			return false
		}
		obj := fields(t, e.Data)
		room, _ := obj["room"].(string)
		id, _ := obj["id"].(string)
		if room == "" {
			t.Fatalf("an event lost its room: %s", e.Data)
		}
		seen[room] = id
		return len(seen) == 2
	})
	// THE ID IS TAGGED, matching what `/v1/tasks` handed the board, or the
	// board would be told about a card it has never heard of.
	if seen["alpha"] != "alpha~card1" {
		t.Errorf("alpha's id came through as %q", seen["alpha"])
	}
	if seen["beta"] != "beta~card2" {
		t.Errorf("beta's id came through as %q", seen["beta"])
	}
}

// A ROOM-SCOPED STREAM IS THAT ROOM'S STREAM, byte for byte in meaning. No tag,
// no room field, because a board scoped to one room asked that room directly.
func TestARoomStreamArrivesUntouched(t *testing.T) {
	a, b := make(chan string, 4), make(chan string, 4)
	front, _, done := two(t, streamer(a), streamer(b))
	defer done()

	ch, shut := listen(t, front.URL+"/v1/events/room/beta")
	defer shut()

	e := waitEventSaying(t, ch, "task", func() {
		offer(a, sse("task", `{"id":"card1"}`))
		offer(b, sse("task", `{"id":"card2"}`))
	})
	obj := fields(t, e.Data)
	if obj["id"] != "card2" {
		t.Fatalf("a scoped stream carried %v, so it was either tagged or crossed", obj["id"])
	}
	if _, ok := obj["room"]; ok {
		t.Errorf("a scoped stream was rewritten: %s", e.Data)
	}
}

// Membership is an event, so the room counter in the header is live rather
// than polled.
func TestTheStreamSaysWhichRoomsAreAttached(t *testing.T) {
	a, b := make(chan string, 1), make(chan string, 1)
	front, _, done := two(t, streamer(a), streamer(b))
	defer done()

	ch, shut := listen(t, front.URL+"/v1/events/hub")
	defer shut()

	e := waitEvent(t, ch, "rooms")
	obj := fields(t, e.Data)
	rooms, _ := obj["rooms"].([]any)
	if len(rooms) != 2 {
		t.Fatalf("the hub named %v rooms", obj["rooms"])
	}
}

// One room means the lists come through untagged, so the stream must be
// untagged too or the two describe different cards.
func TestOneRoomStreamsUntagged(t *testing.T) {
	say := make(chan string, 4)
	front, _, done := pair(t, streamer(say))
	defer done()

	ch, shut := listen(t, front.URL+"/v1/events/hub")
	defer shut()

	e := waitEventSaying(t, ch, "task", func() { offer(say, sse("task", `{"id":"card1"}`)) })
	obj := fields(t, e.Data)
	if obj["id"] != "card1" {
		t.Fatalf("a single room's event was tagged: %s", e.Data)
	}
}

// One room attached and another remembered is the merged view, so the list comes
// back tagged and every event must be tagged to match. The stream once asked only
// whether one room was attached, and the board drew every card twice: the list's
// `testroom~card1` and the event's `card1`.
func TestOneRoomLiveAndOneRememberedStreamsTagged(t *testing.T) {
	seen := time.Now().Add(-time.Hour)
	stock := &remembering{
		rooms: []Known{{Name: "athens", FirstSeen: &seen, LastSeen: &seen}},
		cards: map[string][]CardState{
			"athens": {card("c1", "the work left on athens", "running")},
		},
	}
	say := make(chan string, 4)
	front, _, done := pairWith(t, streamer(say), func(p *Proxy) { p.SetInventory(stock) })
	defer done()

	for _, path := range []string{"/v1/events", "/v1/events/hub"} {
		ch, shut := listen(t, front.URL+path)
		e := waitEventSaying(t, ch, "task", func() { offer(say, sse("task", `{"id":"card1"}`)) })
		shut()
		obj := fields(t, e.Data)
		if obj["id"] != "testroom~card1" {
			t.Fatalf("%s: the list is merged but the event was not tagged: %s", path, e.Data)
		}
	}
}

// The address the board has always used still works, and picks the right one
// of the two behaviours.
func TestThePlainEventsPathStillAnswers(t *testing.T) {
	say := make(chan string, 4)
	front, _, done := pair(t, streamer(say))
	defer done()

	ch, shut := listen(t, front.URL+"/v1/events")
	defer shut()

	waitEventSaying(t, ch, "task", func() { offer(say, sse("task", `{"id":"card1"}`)) })
}

// A room that is not there is said so, rather than hanging a stream that will
// never carry anything.
func TestAnUnknownRoomStreamIsRefused(t *testing.T) {
	front, _, done := pair(t, streamer(make(chan string)))
	defer done()

	res, err := http.Get(front.URL + "/v1/events/room/nowhere")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("got %d, expected 503", res.StatusCode)
	}
}

// The upstream streams exist to serve connected boards. With nobody watching,
// the hub must not be holding one open per room across the network.
func TestNobodyWatchingMeansNothingStreaming(t *testing.T) {
	a, b := make(chan string, 1), make(chan string, 1)
	_, hub, done := two(t, streamer(a), streamer(b))
	defer done()

	// Its own front, so the pump count belongs to this test alone.
	p := NewProxy(hub, nil, "", nil)
	front := httptest.NewServer(p)
	defer front.Close()

	ch, shut := listen(t, front.URL+"/v1/events/hub")
	waitEvent(t, ch, "rooms")
	waitFor(t, 5*time.Second, func() bool { return p.feeds.count() == 2 })

	// The handler notices the client is gone, drops the last subscriber, and
	// the reconciler tears every pump down with it.
	shut()
	waitFor(t, 5*time.Second, func() bool { return p.feeds.count() == 0 })
}

// MEMBERSHIP CHANGES UNDER AN OPEN STREAM, and the stream has to change with
// it. A board that connected when one room was attached would otherwise keep
// hearing bare ids after a second room joined, while the lists had already
// started answering tagged ones.
func TestTaggingFollowsMembershipOnAnOpenStream(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	hub := NewHub(Timings{Beat: 200 * time.Millisecond, Silence: 2 * time.Second, Warm: 2})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() { _ = hub.Serve(ctx, ln) }()

	first := make(chan string, 8)
	one := &Room{Name: "alpha", Dial: plain{addr: ln.Addr().String()}, Handler: streamer(first),
		T: Timings{Beat: 200 * time.Millisecond, Warm: 2, Backoff: 50 * time.Millisecond}}
	go func() { _ = one.Run(ctx) }()
	waitFor(t, 5*time.Second, func() bool { return hub.Has("alpha") })

	front := httptest.NewServer(NewProxy(hub, nil, "", nil))
	defer front.Close()

	ch, shut := listen(t, front.URL+"/v1/events/hub")
	defer shut()

	// One room: untagged, matching what the lists answer.
	sayFirst := func() { offer(first, sse("task", `{"id":"card1"}`)) }
	if id := fields(t, waitEventSaying(t, ch, "task", sayFirst).Data)["id"]; id != "card1" {
		t.Fatalf("one room tagged its events: %v", id)
	}

	// A second room attaches. The lists start tagging, so this stream must too.
	second := make(chan string, 8)
	two := &Room{Name: "beta", Dial: plain{addr: ln.Addr().String()}, Handler: streamer(second),
		T: Timings{Beat: 200 * time.Millisecond, Warm: 2, Backoff: 50 * time.Millisecond}}
	go func() { _ = two.Run(ctx) }()
	waitFor(t, 5*time.Second, func() bool { return hub.Has("beta") })

	sayUntil(t, ch, 8*time.Second, "the stream never started tagging after a second room attached", sayFirst,
		func(e wire.Event) bool { return e.Kind == "task" && fields(t, e.Data)["id"] == "alpha~card1" })
}

// A ROOM WHOSE LISTENER STOPS IS GONE, not frozen in the list.
//
// A hub that is also a room serves a second listener, and turning that off
// cancels it while the hub keeps running. Nothing is watching that room any
// more, so nothing would ever notice it had stopped beating.
func TestARoomWhoseListenerStopsIsForgotten(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	hub := NewHub(Timings{Beat: 200 * time.Millisecond, Silence: 30 * time.Second, Warm: 1})

	// Its own context, the way a hub's own room gets one.
	own, stopOwn := context.WithCancel(context.Background())
	go func() { _ = hub.Serve(own, ln) }()

	rctx, stopRoom := context.WithCancel(context.Background())
	defer stopRoom()
	r := &Room{Name: "inhouse", Dial: plain{addr: ln.Addr().String()},
		Handler: http.NotFoundHandler(),
		T:       Timings{Beat: 200 * time.Millisecond, Warm: 1, Backoff: 50 * time.Millisecond}}
	go func() { _ = r.Run(rctx) }()
	waitFor(t, 5*time.Second, func() bool { return hub.Has("inhouse") })

	// The listener stops. Well inside `Silence`, so a heartbeat timeout cannot
	// be what removes it.
	stopOwn()
	waitFor(t, 5*time.Second, func() bool { return !hub.Has("inhouse") })
}

// A ROOM'S `going-down` STAYS OFF THE MERGED BOARD. One room shutting down is
// news only to a board scoped to that room. On the merged view it reads as the
// hub restarting and paints a banner that never clears, so the fan-out must
// keep it off the merged subscribers while still delivering it to the scoped
// one. Any other event kind still reaches both.
func TestGoingDownStaysOffTheMergedBoard(t *testing.T) {
	// Registered directly rather than through `add`, which would start the
	// reconciler and reach for an upstream this test does not stand up.
	f := newFeeds(nil)
	merged := &sub{room: "", ch: make(chan wire.Event, 4)}
	scoped := &sub{room: "room-e", ch: make(chan wire.Event, 4)}
	f.subs[merged] = struct{}{}
	f.subs[scoped] = struct{}{}

	f.emit(wire.Event{Room: "room-e", Kind: "going-down", Data: []byte(`{"why":"shutdown","at":1}`)})
	f.emit(wire.Event{Room: "room-e", Kind: "task", Data: []byte(`{"id":"c1"}`)})

	// The scoped board hears both, in order.
	if e := <-scoped.ch; e.Kind != "going-down" {
		t.Fatalf("the scoped board's first event was %q, not going-down", e.Kind)
	}
	if e := <-scoped.ch; e.Kind != "task" {
		t.Fatalf("the scoped board's second event was %q, not task", e.Kind)
	}

	// The merged board hears only the task. The going-down was dropped, so the
	// task is the first and only thing waiting.
	select {
	case e := <-merged.ch:
		if e.Kind != "task" {
			t.Fatalf("the merged board received a %q event, it should only see the task", e.Kind)
		}
	default:
		t.Fatal("the merged board received nothing, it should have seen the task")
	}
	select {
	case e := <-merged.ch:
		t.Fatalf("the merged board received an extra %q event", e.Kind)
	default:
	}
}

// A usage row forwarded by the hub names its room and its card the way the hub's
// lists do, so two rooms' cards with one id are two cards.
func TestUsageEventIsTaggedWithItsRoom(t *testing.T) {
	data := []byte(`{"task_id":"c1","output":5}`)
	a := fields(t, tagEvent(wire.Event{Room: "room-e", Kind: "usage", Data: data}))
	b := fields(t, tagEvent(wire.Event{Room: "room-f", Kind: "usage", Data: data}))
	if a["task_id"] != "room-e~c1" || a["room"] != "room-e" || b["task_id"] != "room-f~c1" || b["room"] != "room-f" {
		t.Fatalf("usage events came out %v and %v", a, b)
	}
}

// A room's own tagging table has to agree with the list one, because the board
// builds a url from whichever it saw last.
func TestEventTaggingMatchesTheListTagging(t *testing.T) {
	e := wire.Event{Room: "room-e", Kind: "permission", Data: []byte(`{"id":"p1","task_id":"c1"}`)}
	obj := fields(t, tagEvent(e))
	if obj["id"] != "room-e~p1" || obj["task_id"] != "room-e~c1" {
		t.Fatalf("a permission came out %v", obj)
	}
	if obj["room"] != "room-e" {
		t.Errorf("a permission lost its room: %v", obj)
	}

	// An event with no ids still says where it came from.
	plain := fields(t, tagEvent(wire.Event{Room: "room-e", Kind: "settings", Data: []byte(`{"auto":true}`)}))
	if plain["room"] != "room-e" || plain["auto"] != true {
		t.Fatalf("a payload with no ids was mangled: %v", plain)
	}
}

// A `null` payload decodes into a nil map without an error. Writing the room
// onto it panicked the stream, eleven times on the live hub.
func TestANullEventPassesThroughUntagged(t *testing.T) {
	e := wire.Event{Room: "room-e", Kind: "settings", Data: []byte(`null`)}
	if got := string(tagEvent(e)); got != "null" {
		t.Fatalf("a null payload came out %q", got)
	}
}

// The last board leaving and the next arriving overlap on a hub, and the stream
// the new one opens has to carry the room's events: the reconcile run on its
// way out once cancelled the pump the next run had just started.
func TestAStreamReopenedRightAfterACloseStillStreams(t *testing.T) {
	say := make(chan string, 4)
	front, _, done := pair(t, streamer(say))
	defer done()

	for i := 0; i < 25; i++ {
		ch, shut := listen(t, front.URL+"/v1/events/hub")
		waitEventSaying(t, ch, "task", func() { offer(say, sse("task", `{"id":"card1"}`)) })
		shut()
	}
}

// A remote card's turn start and end reach the merged board as whole rows, with the activity its spin is drawn from.
func TestARemoteTurnStartAndEndReachTheHubBoard(t *testing.T) {
	a, b := make(chan string, 4), make(chan string, 4)
	front, _, done := two(t, streamer(a), streamer(b))
	defer done()

	ch, shut := listen(t, front.URL+"/v1/events/hub")
	defer shut()

	for _, what := range []string{"tool", "idle"} {
		row := `{"id":"orch","row":1,"status":"running","supervised":true,"activity":{"what":"` + what + `"}}`
		sayUntil(t, ch, 8*time.Second, "the "+what+" row to reach the hub board", func() {
			offer(b, sse("task", row))
		}, func(e wire.Event) bool {
			if e.Kind != "task" {
				return false
			}
			obj := fields(t, e.Data)
			act, _ := obj["activity"].(map[string]any)
			if obj["id"] != "beta~orch" || act == nil || act["what"] != what {
				return false
			}
			if obj["row"] != float64(1) || obj["supervised"] != true {
				t.Fatalf("the hub dropped what the board needs to draw the turn: %s", e.Data)
			}
			return true
		})
	}
}
