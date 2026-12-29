//go:build integration

package link

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

// A fake room's board: some cards, the messages posted to them, and what a
// `/v1/say` was asked. Enough of a room for the hub to resolve a name on it and
// deliver to it, which is all the relay asks of a room.
type relayRoom struct {
	mu    sync.Mutex
	tasks []map[string]any
	got   []map[string]string // messages posted, with the card id under "id"
	said  []map[string]string // bodies of POST /v1/say
	// noSay is a room older than /v1/say, and msgCode a room whose message
	// post fails with this status.
	noSay   bool
	msgCode int
	// sayAnswer, when set, is what POST /v1/say answers, and sayCode the status it answers it with.
	sayAnswer map[string]any
	sayCode   int
	// launched is the body of the last POST /v1/launch, and launchCode a status the
	// room answers it with instead of starting anything.
	launched   map[string]any
	launchCode int
	// exited is the card ids asked to exit, and exitBodies the JSON each was asked with.
	exited     []string
	exitBodies []map[string]any
	// leaves is the park and pause paths asked of this room, with the body each carried.
	leaves []string
	// posts is every POST body a cull route received, keyed by path, verbatim.
	// noCull is a room older than the cull, answering those routes bare 404.
	posts  map[string][]string
	noCull bool
	// preflights counts GET /v1/preflight.
	preflights int
	// parked is the card ids this room holds parked: a message to one with no wake is answered
	// `parked` and not delivered, and one with wake resumes it (into resumed) first. wakeCode
	// is a status the resume fails with instead, delivering nothing.
	parked   map[string]bool
	resumed  []string
	wakeCode int
	// asks is what POST /v1/tasks/{id}/gate recorded, by card id, as the room's asks route answers it.
	asks map[string][]map[string]any
}

// stringsOf is a decoded body with its strings kept and `wake: true` written as "wake"="true",
// which is all the fake room's tests read of it.
func stringsOf(in map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		switch x := v.(type) {
		case string:
			out[k] = x
		case bool:
			if x {
				out[k] = "true"
			}
		}
	}
	return out
}

func (f *relayRoom) resumes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.resumed...)
}

func (f *relayRoom) posted(path string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.posts[path]...)
}

func (f *relayRoom) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/v1/tasks" && r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": f.tasks})
	case strings.HasPrefix(r.URL.Path, "/v1/tasks/") && r.Method == http.MethodGet &&
		!strings.Contains(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/"):
		// One card, as a real room answers it. The hub asks this to find which
		// room holds a plain id (item 63).
		id := strings.TrimPrefix(r.URL.Path, "/v1/tasks/")
		for _, t := range f.tasks {
			if t["id"] == id {
				_ = json.NewEncoder(w).Encode(t)
				return
			}
		}
		http.NotFound(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/tasks/") && r.Method == http.MethodPost &&
		(strings.HasSuffix(r.URL.Path, "/park") || strings.HasSuffix(r.URL.Path, "/pause")):
		raw, _ := io.ReadAll(r.Body)
		f.leaves = append(f.leaves, r.URL.Path+" "+strings.TrimSpace(string(raw)))
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	case strings.HasPrefix(r.URL.Path, "/v1/tasks/") && strings.HasSuffix(r.URL.Path, "/exit") &&
		r.Method == http.MethodPost:
		f.exited = append(f.exited, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/exit"))
		var eb map[string]any
		_ = json.NewDecoder(r.Body).Decode(&eb)
		f.exitBodies = append(f.exitBodies, eb)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	case r.Method == http.MethodPost && !f.noCull && (r.URL.Path == "/v1/merged" ||
		strings.HasSuffix(r.URL.Path, "/cull") || strings.HasSuffix(r.URL.Path, "/cull/hold")):
		raw, _ := io.ReadAll(r.Body)
		if f.posts == nil {
			f.posts = map[string][]string{}
		}
		f.posts[r.URL.Path] = append(f.posts[r.URL.Path], string(raw))
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "marked": []any{}, "exited": true,
			"worktree_removed": true, "branch_deleted": true})
	case strings.HasPrefix(r.URL.Path, "/v1/tasks/") && strings.HasSuffix(r.URL.Path, "/gate") &&
		r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/gate")
		var raw map[string]any
		_ = json.NewDecoder(r.Body).Decode(&raw)
		if f.asks == nil {
			f.asks = map[string][]map[string]any{}
		}
		f.asks[id] = append(f.asks[id], map[string]any{"text": raw["text"], "asked_at": "2026-12-08T14:00:00Z"})
		for _, t := range f.tasks {
			if t["id"] == id {
				t["status"] = "needs-input"
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "recorded": true})
	case strings.HasPrefix(r.URL.Path, "/v1/tasks/") && strings.HasSuffix(r.URL.Path, "/asks") &&
		r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/asks")
		_ = json.NewEncoder(w).Encode(map[string]any{"asks": f.asks[id]})
	case r.URL.Path == "/v1/preflight":
		f.preflights++
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	case r.URL.Path == "/v1/launch" && r.Method == http.MethodPost && f.launchCode != 0:
		w.WriteHeader(f.launchCode)
		_, _ = w.Write([]byte(`{"error":"the room fell over"}`))
	case r.URL.Path == "/v1/launch" && r.Method == http.MethodPost:
		_ = json.NewDecoder(r.Body).Decode(&f.launched)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "kid", "wire_name": "kid", "status": "running"})
	case r.URL.Path == "/v1/say" && r.Method == http.MethodPost && !f.noSay:
		var raw map[string]any
		_ = json.NewDecoder(r.Body).Decode(&raw)
		body := stringsOf(raw)
		f.said = append(f.said, body)
		if f.sayAnswer != nil {
			if f.sayCode != 0 {
				w.WriteHeader(f.sayCode)
			}
			_ = json.NewEncoder(w).Encode(f.sayAnswer)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"delivered": "queued", "to": body["to"], "card": "x~1",
			"when": "immediate"})
	case strings.HasPrefix(r.URL.Path, "/v1/tasks/") && strings.HasSuffix(r.URL.Path, "/message"):
		if f.msgCode != 0 {
			w.WriteHeader(f.msgCode)
			_, _ = w.Write([]byte(`{"error":"the room fell over"}`))
			return
		}
		var raw map[string]any
		_ = json.NewDecoder(r.Body).Decode(&raw)
		body := stringsOf(raw)
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/message")
		body["id"] = id
		if f.parked[id] {
			if body["wake"] != "true" {
				_ = json.NewEncoder(w).Encode(map[string]any{"delivered": "parked", "warning": "not sent: this card is parked"})
				return
			}
			if f.wakeCode != 0 {
				w.WriteHeader(f.wakeCode)
				_, _ = w.Write([]byte(`{"error":"could not resume it"}`))
				return
			}
			delete(f.parked, id)
			f.resumed = append(f.resumed, id)
		}
		f.got = append(f.got, body)
		_ = json.NewEncoder(w).Encode(map[string]any{"delivered": "queued", "when": "immediate"})
	default:
		http.NotFound(w, r)
	}
}

func (f *relayRoom) messages() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]string(nil), f.got...)
}

func (f *relayRoom) exits() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.exited...)
}

func (f *relayRoom) exitAsks() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.exitBodies...)
}

func (f *relayRoom) says() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]string(nil), f.said...)
}

// relayPair is a hub serving its board and control tools on loopback, and two
// fake rooms attached to it: room-a and room-e.
type relayPair struct {
	hub           *Hub
	proxy         *Proxy
	board         string
	mini, roomE   *relayRoom
	miniR, roomER *Room
	stop          func()
	control       *controlMCP
}

func newRelayPair(t *testing.T) *relayPair {
	t.Helper()
	hub := NewHub(Timings{Beat: 200 * time.Millisecond, Silence: time.Second, Warm: 1})
	p := NewProxy(hub, nil, "", nil)
	boardLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = http.Serve(boardLn, p) }()
	p.SetControl(boardLn.Addr().String())

	hubLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = hub.Serve(ctx, hubLn) }()

	x := &relayPair{hub: hub, proxy: p, board: "http://" + boardLn.Addr().String()}
	x.mini = &relayRoom{tasks: []map[string]any{
		{"id": "m1", "wire_name": "sa1", "status": "working", "alias": "sa1"},
	}}
	x.roomE = &relayRoom{tasks: []map[string]any{
		{"id": "s1", "wire_name": "atrium-87300", "status": "needs-input", "alias": "orch", "seen": map[string]any{"unseen": true}},
		{"id": "s2", "wire_name": "gone", "status": "done", "tags": []string{"atrium:closed"}},
	}}
	room := func(name string, h http.Handler) *Room {
		r := &Room{Name: name, Version: "b-" + name, Dial: plain{addr: hubLn.Addr().String()}, Handler: h,
			T: Timings{Beat: 200 * time.Millisecond, Warm: 1, Backoff: 50 * time.Millisecond}}
		go func() { _ = r.Run(ctx) }()
		return r
	}
	x.miniR, x.roomER = room("room-a", x.mini), room("room-e", x.roomE)
	waitFor(t, 5*time.Second, func() bool { return hub.Has("room-a") && hub.Has("room-e") })
	waitFor(t, 5*time.Second, func() bool { return x.miniR.State().Up && x.roomER.State().Up })
	x.control = newControl(x.board, hub, nil)
	x.stop = func() { cancel(); _ = hubLn.Close(); _ = boardLn.Close() }
	return x
}

func relayCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// THE FEATURE. A card on room-a names a card on room-e as `name@room`, the hub
// carries it, and it arrives as a PEER message from `sa1@room-a`, never as the
// operator.
func TestARelayedMessageArrivesFromTheSenderAtItsRoom(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelaySay, From: "sa1", Room: "room-e",
		To: "atrium-87300", Text: "the build is green"})
	if err != nil {
		t.Fatalf("relay: %v", err)
	}
	if !ans.OK || ans.To != "atrium-87300@room-e" || ans.Card != "room-e~s1" || ans.Delivered != "queued" {
		t.Fatalf("answer = %+v", ans)
	}
	got := x.roomE.messages()
	if len(got) != 1 || got[0]["id"] != "s1" || got[0]["from"] != "sa1@room-a" || got[0]["text"] != "the build is green" {
		t.Fatalf("room-e got %+v, want one message to s1 from sa1@room-a", got)
	}
}

// An alias works on the far side as it does at home, and the room part folds
// case the way the hub folds room names.
func TestARelayResolvesAnAliasAndFoldsTheRoomName(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelaySay, From: "sa1", Room: "ROOM-E", To: "@orch", Text: "hi"})
	if err != nil || !ans.OK || ans.To != "atrium-87300@ROOM-E" {
		t.Fatalf("relay by alias = %+v, %v", ans, err)
	}
}

// The name comes from the connection, so a room cannot speak as another. The
// sender's handle carries the asking room's name, whatever the body says.
func TestTheSendersRoomComesFromTheConnection(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, _ = x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelaySay, From: "sa1@room-e", Room: "room-e", To: "atrium-87300", Text: "x"})
	got := x.roomE.messages()
	if len(got) != 1 || !strings.HasSuffix(got[0]["from"], "@room-a") {
		t.Fatalf("from = %+v, want it to end in the asking room @room-a", got)
	}
}

// RULE 3. A message with no sender would be typed as the operator, so the relay
// refuses it.
func TestARelayWithNoSenderIsRefused(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelaySay, Room: "room-e", To: "atrium-87300", Text: "x"})
	if err != nil || ans.OK || ans.Code != http.StatusBadRequest || !strings.Contains(ans.Error, "operator") {
		t.Fatalf("answer = %+v, %v, want a 400 naming the operator", ans, err)
	}
	if len(x.roomE.messages()) != 0 {
		t.Fatal("nothing should have been delivered")
	}
}

// A name nobody has on that room is a refusal that lists who is there. Not
// unreachable, so the sender's room will not hold it.
func TestANameTheTargetDoesNotHaveIsARefusalThatListsWhoIs(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelaySay, From: "sa1", Room: "room-e", To: "nobody", Text: "x"})
	if err != nil || ans.OK || ans.Unreachable || ans.Code != http.StatusNotFound || !strings.Contains(ans.Error, "atrium-87300") {
		t.Fatalf("answer = %+v, %v", ans, err)
	}
}

// A room this hub has never heard of is a typo, said at once, not held.
func TestARoomTheHubDoesNotKnowIsARefusal(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelaySay, From: "sa1", Room: "atlantis", To: "x", Text: "x"})
	if err != nil || ans.OK || ans.Unreachable || ans.Code != http.StatusNotFound || !strings.Contains(ans.Error, "atlantis") {
		t.Fatalf("answer = %+v, %v", ans, err)
	}
}

// C1 from the design review. A message post that fails after it may have
// landed is UNCONFIRMED, never unreachable, so it is not sent twice.
func TestAFailedPostIsUnconfirmedNotUnreachable(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()
	x.roomE.mu.Lock()
	x.roomE.msgCode = http.StatusBadGateway
	x.roomE.mu.Unlock()

	ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelaySay, From: "sa1", Room: "room-e", To: "atrium-87300", Text: "x"})
	if err != nil || ans.OK || ans.Unreachable || !ans.Unconfirmed {
		t.Fatalf("answer = %+v, %v, want unconfirmed", ans, err)
	}
}

// RULE 4. Peers on other rooms come back marked with their room, and the
// asking room's own are left out.
func TestPeersAcrossRoomsAreMarkedWithTheirRoom(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelayPeers})
	if err != nil || !ans.OK {
		t.Fatalf("peers = %+v, %v", ans, err)
	}
	if len(ans.Peers) != 1 || ans.Peers[0].Handle != "atrium-87300@room-e" || ans.Peers[0].Room != "room-e" ||
		ans.Peers[0].Card != "room-e~s1" || ans.Peers[0].Alias != "orch@room-e" {
		t.Fatalf("peers = %+v, want only atrium-87300@room-e (the done card and room-a's own left out)", ans.Peers)
	}
}

// A room that is not attached right now has no link to relay over, and says
// so as ErrRelayDown, which is the one worth holding for.
func TestARelayFromADetachedRoomIsDown(t *testing.T) {
	r := &Room{Name: "lonely", Dial: plain{addr: "127.0.0.1:1"}}
	_, err := r.Relay(context.Background(), wire.RelayRequest{Op: RelaySay})
	if !errors.Is(err, ErrRelayDown) {
		t.Fatalf("err = %v, want ErrRelayDown", err)
	}
}

// THE HUB-SIDE DOOR. A card on the hub's machine saying `name@room` is
// forwarded to its OWN room's /v1/say, which keeps the record and relays it.
func TestAHubSideSayToAnotherRoomGoesThroughTheSendersRoom(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, out, err := x.control.sayHandler(relayCtx(t), ctlReq("sa1", "room-a"),
		sayInput{To: "atrium-87300@room-e", Text: "hello"})
	if err != nil {
		t.Fatalf("say: %v", err)
	}
	said := x.mini.says()
	if len(said) != 1 || said[0]["from"] != "sa1" || said[0]["to"] != "atrium-87300@room-e" || said[0]["text"] != "hello" {
		t.Fatalf("room-a's /v1/say got %+v", said)
	}
	if out.Delivered != "queued" || out.To != "atrium-87300@room-e" {
		t.Fatalf("out = %+v", out)
	}
	if len(x.roomE.messages()) != 0 {
		t.Fatal("the hub delivered it itself, when the sender's room should have")
	}
}

// A held or unconfirmed answer from the sender's room reaches the hub-side
// caller with its note, since that note is the whole of what to do next.
func TestAHubSideSayPassesAHeldAnswerOn(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()
	for _, word := range []string{"held", "unconfirmed"} {
		x.mini.mu.Lock()
		x.mini.sayAnswer = map[string]any{"delivered": word, "to": "atrium-87300@room-e", "note": "the note for " + word}
		x.mini.mu.Unlock()
		_, out, err := x.control.sayHandler(relayCtx(t), ctlReq("sa1", "room-a"),
			sayInput{To: "atrium-87300@room-e", Text: "hello"})
		if err != nil || out.Delivered != word || out.Note != "the note for "+word {
			t.Fatalf("%s: out = %+v, %v", word, out, err)
		}
	}
}

// A sender's room older than /v1/say: the hub delivers it itself, as
// `sa1@room-a`, and says the ledger did not see it.
func TestAHubSideSayFromAnOldRoomIsDeliveredDirectly(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()
	x.mini.mu.Lock()
	x.mini.noSay = true
	x.mini.mu.Unlock()

	_, out, err := x.control.sayHandler(relayCtx(t), ctlReq("sa1", "room-a"),
		sayInput{To: "atrium-87300@room-e", Text: "hello"})
	if err != nil {
		t.Fatalf("say: %v", err)
	}
	got := x.roomE.messages()
	if len(got) != 1 || got[0]["from"] != "sa1@room-a" {
		t.Fatalf("room-e got %+v", got)
	}
	if !strings.Contains(out.Note, "older") {
		t.Fatalf("note = %q, want it to say the room is older", out.Note)
	}
}

// RULE 3 at the hub-side door: an unnamed caller cannot reach another room.
func TestAHubSideSayToAnotherRoomNeedsTheSender(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, _, err := x.control.sayHandler(relayCtx(t), ctlReq("", "room-a"), sayInput{To: "atrium-87300@room-e", Text: "x"})
	if err == nil || !strings.Contains(err.Error(), "operator") {
		t.Fatalf("err = %v, want a refusal naming the operator", err)
	}
}

// A bare name is still the caller's own room, and naming the caller's own
// room is the same as naming none.
func TestAHubSideSayToOwnRoomIsLocal(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	for _, to := range []string{"atrium-87300", "atrium-87300@room-e", "@orch@ROOM-E"} {
		_, out, err := x.control.sayHandler(relayCtx(t), ctlReq("other", "room-e"), sayInput{To: to, Text: "x"})
		if err != nil || out.ToCard != "s1" {
			t.Fatalf("say %q = %+v, %v", to, out, err)
		}
	}
	if len(x.mini.says()) != 0 || len(x.roomE.says()) != 0 {
		t.Fatal("a same-room say took the cross-room path")
	}
}

// RULE 5's lineage. A launch onto another room records the launcher as
// `me@myroom` and its card as `myroom~id`, lands on the named room, and hands
// back the new card's handle as `name@room`.
func TestALaunchOntoAnotherRoomRecordsTheLauncherAcross(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, out, err := x.control.launchHandler(relayCtx(t), ctlReq("sa1", "room-a"), launchInput{StayOpen: true, Item: "f-test", Cwd: "/w", Room: "room-e"})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	x.roomE.mu.Lock()
	got := x.roomE.launched
	x.roomE.mu.Unlock()
	x.mini.mu.Lock()
	wrong := x.mini.launched
	x.mini.mu.Unlock()
	if wrong != nil || got["spawned_by"] != "sa1@room-a" || got["spawned_by_id"] != "room-a~m1" {
		t.Fatalf("room-e launched with %+v, room-a with %+v", got, wrong)
	}
	if out.Handle != "kid@room-e" || out.Card != "room-e~kid" {
		t.Fatalf("out = %+v, want the handle and card named across", out)
	}
}

// RULE 4 at the hub-side door.
func TestHubSidePeersListOtherRoomsWhenAsked(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, out, err := x.control.peersHandler(relayCtx(t), ctlReq("sa1", "room-a"), peersInput{Rooms: true})
	if err != nil {
		t.Fatalf("peers: %v", err)
	}
	var far *peer
	for i := range out.Peers {
		if out.Peers[i].Room == "room-e" {
			far = &out.Peers[i]
		}
	}
	if far == nil || far.Handle != "atrium-87300@room-e" {
		t.Fatalf("peers = %+v, want atrium-87300@room-e marked with its room", out.Peers)
	}
	_, out, _ = x.control.peersHandler(relayCtx(t), ctlReq("sa1", "room-a"), peersInput{})
	for _, p := range out.Peers {
		if p.Room != "" {
			t.Fatalf("without rooms, no other room's peer should be listed: %+v", out.Peers)
		}
	}
}

// An atrium_ask lands on the card, and both a same-room and a cross-room atrium_peers list it in waits_on.
func TestAnAskShowsInWaitsOnInRoomAndAcrossRooms(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, got, err := x.control.askHandler(relayCtx(t), ctlReq("sa1", "room-a"), askInput{Text: "which list?"})
	if err != nil || !got.Recorded || got.Card != "m1" {
		t.Fatalf("ask = %+v, %v", got, err)
	}
	for _, c := range []struct {
		name string
		req  *mcp.CallToolRequest
		in   peersInput
	}{
		{"same room", ctlReq("other", "room-a"), peersInput{}},
		{"across rooms", ctlReq("sa9", "room-e"), peersInput{Rooms: true}},
	} {
		_, out, err := x.control.peersHandler(relayCtx(t), c.req, c.in)
		if err != nil {
			t.Fatalf("%s: peers: %v", c.name, err)
		}
		var w []waitsOn
		for _, p := range out.Peers {
			if p.Card == "m1" || p.Card == "room-a~m1" {
				w = p.WaitsOn
			}
		}
		if len(w) != 1 || w[0].Kind != "ask" || w[0].Text != "which list?" {
			t.Errorf("%s: waits_on = %+v in %+v", c.name, w, out.Peers)
		}
	}
}

// ITEM 68 over the relay. A room reads and exits a card on another room
// through its hub, by handle, alias or bare id, and gets it named across.
func TestARelayReadsAndExitsACardOnAnotherRoom(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelayCard, Room: "room-e", To: "@orch"})
	if err != nil || !ans.OK || ans.Task == nil || ans.Task.Card != "room-e~s1" ||
		ans.Task.Handle != "atrium-87300@room-e" || ans.Task.Status != "needs-input" ||
		!strings.Contains(string(ans.Task.Seen), `"unseen":true`) {
		t.Fatalf("card = %+v (task %+v), %v", ans, ans.Task, err)
	}
	ans, err = x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelayExit, Room: "room-e", To: "s1"})
	if err != nil || !ans.OK || ans.Card != "room-e~s1" || ans.To != "atrium-87300@room-e" {
		t.Fatalf("exit = %+v, %v", ans, err)
	}
	if got := x.roomE.exits(); len(got) != 1 || got[0] != "s1" {
		t.Fatalf("room-e exits = %v", got)
	}
	if ans, _ = x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelayExit, Room: "ROOM-A", To: "sa1"}); ans.OK ||
		ans.Code != http.StatusBadRequest {
		t.Fatalf("own room = %+v", ans)
	}
	if ans, _ = x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelayExit, Room: "room-e", To: "nobody"}); ans.OK ||
		ans.Code != http.StatusNotFound || !strings.Contains(ans.Error, "atrium-87300") {
		t.Fatalf("unknown name = %+v", ans)
	}
	if ans, _ = x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelayCard, Room: "atlantis", To: "x"}); ans.OK ||
		!strings.Contains(ans.Error, "atlantis") {
		t.Fatalf("unknown room = %+v", ans)
	}
	if len(x.mini.exits()) != 0 || len(x.roomE.exits()) != 1 {
		t.Fatal("a refused exit reached a room")
	}
}

// ITEM 68. atrium_exit takes a card on another room the way atrium_say does,
// as `name@room`, `alias@room` or `room~id`, and asks that room, not the
// caller's.
func TestAHubSideExitReachesACardOnAnotherRoom(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	for _, card := range []string{"atrium-87300@room-e", "orch@room-e", "@orch@ROOM-E", "room-e~s1"} {
		_, out, err := x.control.exitHandler(relayCtx(t), ctlReq("sa1", "room-a"), exitInput{Card: card})
		if err != nil {
			t.Fatalf("exit %q: %v", card, err)
		}
		if !out.Asked || !strings.EqualFold(out.Card, "room-e~s1") || !strings.EqualFold(out.Handle, "atrium-87300@room-e") {
			t.Fatalf("exit %q = %+v, want room-e~s1 named across", card, out)
		}
	}
	if got := x.roomE.exits(); len(got) != 4 || got[0] != "s1" || got[3] != "s1" {
		t.Fatalf("room-e was asked to exit %v, want s1 four times", got)
	}
	if got := x.mini.exits(); len(got) != 0 {
		t.Fatalf("room-a was asked to exit %v", got)
	}
}

// A bare name and the caller's own room stay home, and a room the hub has
// never heard of is refused by name rather than asked.
func TestAHubSideExitStaysHomeAndRefusesAnUnknownRoom(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, out, err := x.control.exitHandler(relayCtx(t), ctlReq("other", "room-a"), exitInput{Card: "sa1@room-a"})
	if err != nil || out.Card != "m1" || out.Handle != "sa1" {
		t.Fatalf("exit on own room = %+v, %v", out, err)
	}
	if got := x.mini.exits(); len(got) != 1 || got[0] != "m1" {
		t.Fatalf("room-a exits = %v", got)
	}
	_, _, err = x.control.exitHandler(relayCtx(t), ctlReq("sa1", "room-a"), exitInput{Card: "x@atlantis"})
	if err == nil || !strings.Contains(err.Error(), "atlantis") {
		t.Fatalf("err = %v, want a refusal naming atlantis", err)
	}
	if len(x.roomE.exits()) != 0 {
		t.Fatal("an unknown room's exit reached room-e")
	}
}

// What atrium_launch with `room` hands back is what atrium_exit then takes, card
// and handle both.
func TestACardLaunchedOnAnotherRoomCanBeExited(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, launched, err := x.control.launchHandler(relayCtx(t), ctlReq("sa1", "room-a"), launchInput{StayOpen: true, Item: "f-test", Cwd: "/w", Room: "room-e"})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	x.roomE.mu.Lock()
	x.roomE.tasks = append(x.roomE.tasks, map[string]any{"id": "kid", "wire_name": "kid", "status": "running"})
	x.roomE.mu.Unlock()
	for _, card := range []string{launched.Card, launched.Handle} {
		_, out, err := x.control.exitHandler(relayCtx(t), ctlReq("sa1", "room-a"), exitInput{Card: card})
		if err != nil || out.Card != launched.Card || out.Handle != launched.Handle {
			t.Fatalf("exit %q = %+v, %v", card, out, err)
		}
	}
	if got := x.roomE.exits(); len(got) != 2 || got[0] != "kid" {
		t.Fatalf("room-e exits = %v", got)
	}
}

// atrium_exit with no card exits the CALLER, and with no caller says so rather
// than guessing. The id an atrium_say reply names is the recipient's: it is
// `to_card`, and there is no `card` left to be mistaken for one's own.
func TestAHubSideExitWithNoCardExitsTheCaller(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	_, out, err := x.control.exitHandler(relayCtx(t), ctlReq("sa1", "room-a"), exitInput{})
	if err != nil || !out.Asked || out.Card != "m1" || out.Handle != "sa1" {
		t.Fatalf("exit with no card = %+v, %v", out, err)
	}
	if got := x.mini.exits(); len(got) != 1 || got[0] != "m1" {
		t.Fatalf("room-a exits = %v, want only the caller's own m1", got)
	}
	if _, _, err := x.control.exitHandler(relayCtx(t), ctlReq("", "room-a"), exitInput{}); err == nil {
		t.Fatal("an exit with no card and no caller was accepted")
	}
	raw, _ := json.Marshal(sayOutput{To: "sa1", ToCard: "m1"})
	if strings.Contains(string(raw), `"card"`) || !strings.Contains(string(raw), `"to_card"`) {
		t.Fatalf("a say reply is %s: the recipient must be to_card and there must be no card", raw)
	}
}

// THE CROSS-ROOM GUARD ARRIVES. Every hop of an ask to exit a card on another room
// has to carry who is asking: the room tool, the hub's relay op, and the hub's
// own tool. A hop that drops it turns an agent into the operator at the target,
// where an empty `from` is not checked. The target must receive `from` as
// `<asker>@<its room>`, `foreign: true`, and the force as given, for a director
// and for a stranger alike.
func TestACrossRoomExitCarriesWhoIsAskingToTheTarget(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()
	x.roomE.mu.Lock()
	x.roomE.tasks = append(x.roomE.tasks, map[string]any{"id": "s3", "wire_name": "boss", "status": "working",
		"alias": "boss", "tags": []string{"atrium:director"}})
	x.roomE.mu.Unlock()

	want := func(t *testing.T, got map[string]any, force bool) {
		t.Helper()
		if got["from"] != "sa1@room-a" || got["foreign"] != true || (got["force"] == true) != force {
			t.Fatalf("the target room was asked with %v, want from sa1@room-a, foreign true, force %v", got, force)
		}
	}
	// The hub's own tool, called by sa1 on room-a.
	for _, c := range []struct {
		card  string
		force bool
	}{{"room-e~s1", false}, {"room-e~s1", true}, {"room-e~s3", false}, {"room-e~s3", true}} {
		before := len(x.roomE.exitAsks())
		if _, _, err := x.control.exitHandler(relayCtx(t), ctlReq("sa1", "room-a"),
			exitInput{Card: c.card, Force: c.force}); err != nil {
			t.Fatalf("hub tool %+v: %v", c, err)
		}
		asks := x.roomE.exitAsks()
		if len(asks) != before+1 {
			t.Fatalf("hub tool %+v: the target room was asked %d times", c, len(asks)-before)
		}
		want(t, asks[len(asks)-1], c.force)
	}
	// The relay op, sent by a room for a session on it.
	for _, force := range []bool{false, true} {
		for _, to := range []string{"orch", "boss"} {
			before := len(x.roomE.exitAsks())
			ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelayExit, Room: "room-e", To: to, From: "sa1", Force: force})
			if err != nil || !ans.OK {
				t.Fatalf("relay exit %s: %+v, %v", to, ans, err)
			}
			asks := x.roomE.exitAsks()
			if len(asks) != before+1 {
				t.Fatalf("relay exit %s: the target room was asked %d times", to, len(asks)-before)
			}
			want(t, asks[len(asks)-1], force)
		}
	}
	// An ask with no asker is the operator's, and says so by sending nothing.
	before := len(x.roomE.exitAsks())
	if ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelayExit, Room: "room-e", To: "orch"}); err != nil || !ans.OK {
		t.Fatalf("operator relay exit: %+v, %v", ans, err)
	}
	if asks := x.roomE.exitAsks(); len(asks) != before+1 || asks[len(asks)-1]["from"] != nil {
		t.Fatalf("an ask with no asker arrived as %v", asks[len(asks)-1])
	}
}

// atrium_exit with mode park or pause asks the owning room's park or pause route with the same from, foreign and
// force the exit carries, so the room's guard decides. An unknown mode is refused before anything is asked.
func TestAHubSideExitModeParkAndPauseAskTheirOwnRoute(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	for _, c := range []struct{ mode, route string }{{"park", "/park"}, {"pause", "/pause"}} {
		_, out, err := x.control.exitHandler(relayCtx(t), ctlReq("sa1", "room-a"),
			exitInput{Card: "room-e~s1", Mode: c.mode, Force: true})
		if err != nil || !out.Asked {
			t.Fatalf("%s = %+v, %v", c.mode, out, err)
		}
		x.roomE.mu.Lock()
		got := x.roomE.leaves[len(x.roomE.leaves)-1]
		x.roomE.mu.Unlock()
		if !strings.Contains(got, "/v1/tasks/s1"+c.route+" ") || !strings.Contains(got, `"from":"sa1@room-a"`) ||
			!strings.Contains(got, `"foreign":true`) || !strings.Contains(got, `"force":true`) {
			t.Fatalf("%s asked %q", c.mode, got)
		}
	}
	if got := x.roomE.exits(); len(got) != 0 {
		t.Fatalf("park and pause also asked an exit: %v", got)
	}
	if _, _, err := x.control.exitHandler(relayCtx(t), ctlReq("sa1", "room-a"),
		exitInput{Card: "room-e~s1", Mode: "nap"}); err == nil || !strings.Contains(err.Error(), "exit, park or pause") {
		t.Fatalf("an unknown mode answered %v", err)
	}
}
