//go:build integration

package link

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// fakeBoardTasks stands in for the hub's own board API. It records the room
// header each request carried, so a test can prove the control tools scope the
// way a scoped board does.
type fakeBoardTasks struct {
	sawRoom string
	tasks   []map[string]any
	health  map[string]any
}

func (f *fakeBoardTasks) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.sawRoom = r.Header.Get(wire.RoomHeader)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/health":
			_ = json.NewEncoder(w).Encode(f.health)
		case "/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": f.tasks})
		default:
			http.NotFound(w, r)
		}
	})
}

// req builds a tool request carrying the identity headers a session would send.
func ctlReq(agent, room string) *mcp.CallToolRequest {
	h := http.Header{}
	if agent != "" {
		h.Set(ctl.AgentHeader, agent)
	}
	if room != "" {
		h.Set(wire.RoomHeader, room)
	}
	return &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: h}}
}

func TestPeersReadsIdentityFromHeadersAndScopesByRoom(t *testing.T) {
	board := &fakeBoardTasks{tasks: []map[string]any{
		{"id": "1", "wire_name": "alice", "status": "working"},
		{"id": "2", "wire_name": "bob", "status": "needs-input", "supervised": true},
		{"id": "3", "wire_name": "old", "status": "done"},
	}}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, out, err := c.peersHandler(context.Background(), ctlReq("alice", "beta"), peersInput{})
	if err != nil {
		t.Fatalf("peers: %v", err)
	}
	if out.Me != "alice" {
		t.Errorf("me = %q, want alice (read off %s)", out.Me, ctl.AgentHeader)
	}
	if board.sawRoom != "beta" {
		t.Errorf("board saw room %q, want the header forwarded as beta", board.sawRoom)
	}
	// alice is self (dropped), old is done (dropped without All), so only bob.
	if len(out.Peers) != 1 || out.Peers[0].Handle != "bob" {
		t.Fatalf("peers = %+v, want just bob", out.Peers)
	}
	if !out.Peers[0].Owned {
		t.Errorf("bob is supervised, so atrium_owns_terminal should be true")
	}
}

func TestPeersAllIncludesFinishedCards(t *testing.T) {
	board := &fakeBoardTasks{tasks: []map[string]any{
		{"id": "3", "wire_name": "old", "status": "done"},
	}}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, out, err := c.peersHandler(context.Background(), ctlReq("me", "r"), peersInput{All: true})
	if err != nil {
		t.Fatalf("peers: %v", err)
	}
	if len(out.Peers) != 1 {
		t.Fatalf("with All, the done card should show: %+v", out.Peers)
	}
}

func TestPeersWithNoAgentHeaderSaysSo(t *testing.T) {
	board := &fakeBoardTasks{tasks: []map[string]any{}}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, out, err := c.peersHandler(context.Background(), ctlReq("", ""), peersInput{})
	if err != nil {
		t.Fatalf("peers: %v", err)
	}
	if out.Me != "" || out.Note == "" {
		t.Errorf("a session with no handle should get Me empty and a note, got %+v", out)
	}
}

func TestLaunchForwardsBriefToTheRoom(t *testing.T) {
	var gotBrief, gotRoom string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRoom = r.Header.Get(wire.RoomHeader)
		var body struct {
			Brief string `json:"brief"`
			Cwd   string `json:"cwd"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotBrief = body.Brief
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "card1", "wire_name": "kid"})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, out, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir", Brief: "read this"})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	if gotBrief != itemBriefDown+"\nread this" {
		t.Errorf("the room got brief %q, want it forwarded below the line saying the item could not be read", gotBrief)
	}
	if gotRoom != "beta" {
		t.Errorf("the room header was %q, want beta", gotRoom)
	}
	if out.Brief != "/work/dir/BRIEF.md" {
		t.Errorf("out.Brief = %q, want the room path named back", out.Brief)
	}
}

func TestLaunchWithNoBriefStillCarriesTheItemBody(t *testing.T) {
	var gotBrief string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/_hub/backlog/g-1" {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "g-1", "title": "the bug", "body": "the item's own words"})
			return
		}
		var body struct {
			Brief string `json:"brief"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotBrief = body.Brief
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "card1", "wire_name": "kid"})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	if _, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "g-1", Cwd: "/work/dir"}); err != nil {
		t.Fatalf("launch: %v", err)
	}
	if !strings.Contains(gotBrief, "the item's own words") {
		t.Errorf("an item launch with no brief should still carry the item body, got %q", gotBrief)
	}
}

func TestLaunchPutsTheItemBodyAheadOfTheBrief(t *testing.T) {
	var gotBrief string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_hub/backlog/g-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "g-1", "title": "the bug", "body": "the item's own words"})
		case r.Method == http.MethodPost && r.URL.Path == "/_hub/backlog":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "g-2", "title": "filed now"})
		case r.Method == http.MethodGet && r.URL.Path == "/_hub/backlog/g-2":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "g-2", "title": "filed now"})
		case r.URL.Path == "/v1/launch":
			var body struct {
				Brief string `json:"brief"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotBrief = body.Brief
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "card1", "wire_name": "kid"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	if _, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "g-1", Cwd: "/work/dir", Brief: "read this"}); err != nil {
		t.Fatalf("launch: %v", err)
	}
	head, rest, ok := strings.Cut(gotBrief, "the item's own words")
	if !ok || !strings.Contains(head, "Item `g-1`: the bug") || !strings.HasSuffix(rest, "\nread this") {
		t.Errorf("want the item's title and body ahead of the brief, got %q", gotBrief)
	}

	if _, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "new:filed now", Cwd: "/work/dir2", Brief: "read this"}); err != nil {
		t.Fatalf("launch new: %v", err)
	}
	if strings.Contains(gotBrief, "the item's own words") || strings.Contains(gotBrief, "unavailable") {
		t.Errorf("a new: launch has no body to add, got %q", gotBrief)
	}
}

func TestLaunchForwardsThemeToTheRoom(t *testing.T) {
	var gotTheme string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Theme string `json:"theme"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotTheme = body.Theme
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "card1", "wire_name": "kid"})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir", Theme: "tangent"})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	if gotTheme != "tangent" {
		t.Errorf("the room got theme %q, want it forwarded", gotTheme)
	}
}

func TestLaunchIsLeanByDefaultAndForwardsTheMCPList(t *testing.T) {
	type sent struct {
		Lean bool     `json:"lean"`
		MCP  []string `json:"mcp"`
	}
	var got sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = sent{}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "card1", "wire_name": "kid"})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	off := false
	for _, tc := range []struct {
		name string
		in   launchInput
		want sent
	}{
		{"default claude", launchInput{StayOpen: true, Item: "f-test", Cwd: "/w"}, sent{Lean: true}},
		{"extra server", launchInput{StayOpen: true, Item: "f-test", Cwd: "/w", MCP: []string{"ziti"}}, sent{Lean: true, MCP: []string{"ziti"}}},
		{"turned off", launchInput{StayOpen: true, Item: "f-test", Cwd: "/w", Lean: &off}, sent{}},
		{"other runner", launchInput{StayOpen: true, Item: "f-test", Cwd: "/w", Runner: "codex"}, sent{}},
	} {
		if _, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"), tc.in); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.Lean != tc.want.Lean || strings.Join(got.MCP, ",") != strings.Join(tc.want.MCP, ",") {
			t.Errorf("%s: room got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// The launch options reach the room as given, and a room that hands back a card
// without them (one older than launch options) gets a warning in the result
// rather than silence. See docs/runtime/launch-options-design.md.
func TestLaunchForwardsItsOptionsAndWarnsWhenARoomDropsThem(t *testing.T) {
	type sent struct {
		Model  string            `json:"model"`
		Effort string            `json:"effort"`
		Args   []string          `json:"args"`
		Env    map[string]string `json:"env"`
	}
	var got sent
	echo := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = sent{}
		_ = json.NewDecoder(r.Body).Decode(&got)
		card := map[string]any{"id": "card1", "wire_name": "kid"}
		if echo {
			card["model"], card["effort"] = got.Model, got.Effort
			card["launch_args"] = got.Args
			card["launch_env_keys"] = []string{"K"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(card)
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	in := launchInput{StayOpen: true, Item: "f-test", Cwd: "/w", Model: "claude-haiku-4-5-20251001", Effort: "low",
		Args: []string{"--x"}, Env: map[string]string{"K": "v"}}

	_, out, err := c.launchHandler(context.Background(), ctlReq("a", "beta"), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != in.Model || got.Effort != "low" || strings.Join(got.Args, " ") != "--x" || got.Env["K"] != "v" {
		t.Fatalf("the room got %+v", got)
	}
	if out.Model != in.Model || out.Effort != "low" || strings.Contains(out.Note, "WARNING") {
		t.Fatalf("a room that applied them: out %+v", out)
	}

	echo = false
	_, out, err = c.launchHandler(context.Background(), ctlReq("a", "beta"), in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Note, "effort, args, env were NOT applied") {
		t.Fatalf("an older room's silence was passed on as success: %q", out.Note)
	}
}

// capBoard stands in for the hub's own board when exercising the launch cap. It
// serves a fixed task list on GET /v1/tasks and records whether a launch was
// forwarded to POST /v1/launch, so a test can prove a refusal never reached the
// room and an allowed launch did.
type capBoard struct {
	tasks    []map[string]any
	launched bool
}

func (b *capBoard) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": b.tasks})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/launch":
			b.launched = true
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "new", "wire_name": "kid"})
		default:
			http.NotFound(w, r)
		}
	})
}

func TestLaunchRefusesAtTheCap(t *testing.T) {
	// Five live supervised runners, plus cards that must NOT count: a done card, a
	// backlog card, and an unsupervised one. So the live total is exactly the cap.
	tasks := []map[string]any{
		{"id": "6", "status": "done", "supervised": true},
		{"id": "7", "status": "backlog", "supervised": true},
		{"id": "8", "status": "working", "supervised": false},
	}
	for i := 0; i < DefaultLaunchCap; i++ {
		tasks = append(tasks, map[string]any{
			"id": string(rune('a' + i)), "status": "running", "supervised": true,
			"tags": []string{OriginTag, SubagentTag},
		})
	}
	board := &capBoard{tasks: tasks}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"})
	if err == nil {
		t.Fatal("at the cap, launch should be refused")
	}
	if board.launched {
		t.Fatal("a refused launch must not be forwarded to the room")
	}
}

func TestLaunchProceedsUnderTheCap(t *testing.T) {
	// One under the cap: only running/supervised sessions count, so the done and
	// backlog cards below leave room for one more.
	tasks := []map[string]any{
		{"id": "x", "status": "done", "supervised": true},
		{"id": "y", "status": "backlog", "supervised": true},
	}
	for i := 0; i < DefaultLaunchCap-1; i++ {
		tasks = append(tasks, map[string]any{
			"id": string(rune('a' + i)), "status": "running", "supervised": true,
			"tags": []string{OriginTag, SubagentTag},
		})
	}
	board := &capBoard{tasks: tasks}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, out, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"})
	if err != nil {
		t.Fatalf("under the cap, launch should proceed: %v", err)
	}
	if !board.launched {
		t.Fatal("an allowed launch should be forwarded to the room")
	}
	if out.Card != "new" {
		t.Errorf("out.Card = %q, want the room's card id", out.Card)
	}
}

func TestLaunchCapCountsOnlyAgentSessions(t *testing.T) {
	// More supervised human sessions than the cap, none of them agent-launched, so
	// none carry OriginTag. The cap counts only agent launches, so a launch still
	// proceeds: the operator's hand-started work never consumes the agent cap.
	var tasks []map[string]any
	for i := 0; i < DefaultLaunchCap+5; i++ {
		tasks = append(tasks, map[string]any{
			"id": string(rune('a' + i)), "status": "running", "supervised": true,
		})
	}
	board := &capBoard{tasks: tasks}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"})
	if err != nil {
		t.Fatalf("unmarked human sessions must not consume the agent cap: %v", err)
	}
	if !board.launched {
		t.Fatal("the launch should have been forwarded past the human sessions")
	}
}

func TestLaunchCapCountsOnlyRunningSubagents(t *testing.T) {
	// One slot left, and everything else on the board must not take it: running
	// origin:agent cards without the subagent tag (orchestrators, the merger), and
	// subagent cards that are idle at needs-input, done, dead, paused, shelved or backlog.
	tasks := []map[string]any{
		{"id": "idle1", "status": "needs-input", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
		{"id": "idle2", "status": "needs-input", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
		{"id": "p", "status": "paused", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
		{"id": "held", "status": "needs-permission", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
		{"id": "orch", "status": "running", "supervised": true, "tags": []string{OriginTag}},
		{"id": "merger", "status": "needs-input", "supervised": true, "tags": []string{OriginTag}},
		{"id": "d", "status": "done", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
		{"id": "x", "status": "dead", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
		{"id": "s", "status": "shelved", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
		{"id": "b", "status": "backlog", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
	}
	for i := 0; i < DefaultLaunchCap-2; i++ {
		tasks = append(tasks, map[string]any{
			"id": string(rune('a' + i)), "status": "running", "supervised": true,
			"tags": []string{OriginTag, " Atrium:Subagent "},
		})
	}
	board := &capBoard{tasks: tasks}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	if n, err := c.runningForCap(context.Background(), "beta"); err != nil || n != DefaultLaunchCap-1 {
		t.Fatalf("runningForCap = %d, %v; want only the %d mid-turn subagents", n, err, DefaultLaunchCap-1)
	}
	if _, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"}); err != nil {
		t.Fatalf("untagged and finished cards must not consume the cap: %v", err)
	}
	if !board.launched {
		t.Fatal("the launch should have been forwarded into the last slot")
	}
}

func TestLaunchStampsTheOriginTag(t *testing.T) {
	var gotTags []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tasks" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{}})
			return
		}
		// A tag shaped like an item id is folded into the work tag when the hub knows it, and ticket-42 is no item.
		if strings.HasPrefix(r.URL.Path, "/_hub/backlog/") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotTags = body.Tags
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "new", "wire_name": "kid"})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir", Tags: []string{"ticket-42"}})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	if !hasOriginTag(gotTags) {
		t.Errorf("the room got tags %v, want the origin marker stamped on", gotTags)
	}
	var kept bool
	for _, tag := range gotTags {
		if tag == "ticket-42" {
			kept = true
		}
	}
	if !kept {
		t.Errorf("the caller's tags were lost: %v", gotTags)
	}
}

// A launch from an agent is a worker unless it asks to be a director, so the
// merged-cull can tell the two apart.
func TestLaunchTagsAWorkerUnlessADirectorIsAsked(t *testing.T) {
	var gotTags []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/tasks" {
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{}})
			return
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotTags = body.Tags
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "new", "wire_name": "kid"})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	if _, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"}); err != nil {
		t.Fatal(err)
	}
	if !hasTag(gotTags, SubagentTag) || hasTag(gotTags, DirectorTag) {
		t.Errorf("plain launch tags = %v, want the subagent tag", gotTags)
	}
	if _, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir", Tags: []string{DirectorTag}}); err != nil {
		t.Fatal(err)
	}
	if hasTag(gotTags, SubagentTag) || !hasTag(gotTags, DirectorTag) {
		t.Errorf("director launch tags = %v, want no subagent tag", gotTags)
	}
}

func TestLaunchCapEnvOverride(t *testing.T) {
	t.Setenv(LaunchCapEnv, "1")
	// One live supervised session, cap overridden to one, so the next is refused.
	board := &capBoard{tasks: []map[string]any{
		{"id": "a", "status": "running", "supervised": true, "tags": []string{OriginTag, SubagentTag}},
	}}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"})
	if err == nil {
		t.Fatal("with the cap overridden to 1 and one session live, launch should refuse")
	}
	if board.launched {
		t.Fatal("a refused launch must not be forwarded to the room")
	}
}

func TestLaunchReservationStopsTwoLaunchesOvershooting(t *testing.T) {
	// The board reports one under the cap and never changes: the second launch sees
	// the same live count the first did, exactly the race that a plain count loses.
	// The reservation the first launch takes is what the second must see.
	var tasks []map[string]any
	for i := 0; i < DefaultLaunchCap-1; i++ {
		tasks = append(tasks, map[string]any{
			"id": string(rune('a' + i)), "status": "running", "supervised": true,
			"tags": []string{OriginTag, SubagentTag},
		})
	}
	board := &capBoard{tasks: tasks}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, _, err1 := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"})
	if err1 != nil {
		t.Fatalf("first launch should fill the last slot: %v", err1)
	}
	_, _, err2 := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"})
	if err2 == nil {
		t.Fatal("second launch should be refused by the reservation the first took")
	}
}

func TestLaunchReservationLapsesAfterTTL(t *testing.T) {
	// At the cap only because of one reservation, and that reservation is stale.
	// A launch must sweep it and proceed, so a launch that died before its card
	// appeared cannot hold a slot forever.
	var tasks []map[string]any
	for i := 0; i < DefaultLaunchCap-1; i++ {
		tasks = append(tasks, map[string]any{
			"id": string(rune('a' + i)), "status": "running", "supervised": true,
			"tags": []string{OriginTag, SubagentTag},
		})
	}
	board := &capBoard{tasks: tasks}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	c.reservations = []reservation{{id: "stale", at: time.Now().Add(-2 * reservationTTL)}}

	_, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"})
	if err != nil {
		t.Fatalf("a lapsed reservation must not hold the slot: %v", err)
	}
	if !board.launched {
		t.Fatal("the launch should have been forwarded once the stale reservation lapsed")
	}
	if len(c.reservations) != 1 || c.reservations[0].id == "stale" {
		t.Fatalf("the stale reservation should be swept and the new one recorded: %+v", c.reservations)
	}
}

func TestLaunchAllowsWhenCountLookupFails(t *testing.T) {
	// The task list errors (500). Fail sane: allow the launch rather than brick it
	// on an infrastructure hiccup.
	var launched bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tasks" {
			http.Error(w, `{"error":"board is down"}`, http.StatusInternalServerError)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/launch" {
			launched = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "new", "wire_name": "kid"})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, _, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
		launchInput{StayOpen: true, Item: "f-test", Cwd: "/work/dir"})
	if err != nil {
		t.Fatalf("a failed count lookup should not block the launch: %v", err)
	}
	if !launched {
		t.Fatal("the launch should have been forwarded when the count could not be read")
	}
}

// sayBoard stands in for the hub's own board: it lists one peer so resolvePeer
// finds it, and records the message body so a test can prove the caller is
// attached to the delivered message.
type sayBoard struct {
	gotFrom string
	sawMsg  bool
}

func (b *sayBoard) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
				{"id": "1", "wire_name": "bob", "status": "working"},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tasks/1/message":
			b.sawMsg = true
			var body struct {
				From string `json:"from"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			b.gotFrom = body.From
			_ = json.NewEncoder(w).Encode(map[string]any{"delivered": "queued"})
		default:
			http.NotFound(w, r)
		}
	})
}

func TestSayAttachesTheCallerFromTheHeader(t *testing.T) {
	board := &sayBoard{}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, out, err := c.sayHandler(context.Background(), ctlReq("alice", "beta"),
		sayInput{To: "bob", Text: "have you got the lock"})
	if err != nil {
		t.Fatalf("say: %v", err)
	}
	if !board.sawMsg {
		t.Fatal("the message was never posted to the board")
	}
	if board.gotFrom != "alice" {
		t.Errorf("the board got from %q, want the caller read off %s", board.gotFrom, ctl.AgentHeader)
	}
	if out.Delivered != "queued" {
		t.Errorf("delivered = %q, want it carried through", out.Delivered)
	}
}

// A card's alias resolves like its handle: live cards only, newest first, with
// or without the `@`, and the handle and the id still win.
func TestResolvePeerAcceptsAnAlias(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
			{"id": "old", "wire_name": "sa89-first", "alias": "sa89", "status": "dead",
				"created_at": "2026-09-27T10:00:00.000Z"},
			{"id": "new", "wire_name": "sa89-second", "alias": "sa89", "status": "running",
				"created_at": "2026-09-28T10:00:00.000Z"},
			{"id": "dot", "wire_name": "dotfiles-41800", "alias": "dotfiles", "status": "needs-input",
				"created_at": "2026-09-28T09:00:00.000Z"},
			{"id": "shadow", "wire_name": "dotfiles", "status": "running",
				"created_at": "2026-09-28T09:00:00.000Z"},
		}})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	for who, want := range map[string]string{
		"sa89": "new", "@sa89": "new", "@SA89": "new",
		// A handle is matched first, so a card whose handle is `dotfiles`
		// answers to that and the alias does not shadow it.
		"dotfiles": "shadow", "dotfiles-41800": "dot",
	} {
		id, _, err := c.ResolvePeer(context.Background(), "", who)
		if err != nil || id != want {
			t.Errorf("resolvePeer(%q) = %q, %v; want %q", who, id, err, want)
		}
	}
	_, _, err := c.ResolvePeer(context.Background(), "", "nobody")
	if err == nil || !strings.Contains(err.Error(), "(@sa89)") {
		t.Errorf("a miss does not list the aliases that would have worked: %v", err)
	}
}

// A worker that reported done waits at its prompt to be sent back or exited,
// so its alias still resolves, behind a live card and never past a dead one.
// atrium_exit takes it by alias too.
func TestADoneCardAnswersToItsAliasAndCanBeExited(t *testing.T) {
	var mu sync.Mutex
	var exited []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/exit") {
			mu.Lock()
			exited = append(exited, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/exit"))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
			{"id": "d1", "wire_name": "sa21-first", "alias": "sa21", "status": "done",
				"created_at": "2026-09-28T10:00:00.000Z"},
			{"id": "live", "wire_name": "sa89-second", "alias": "sa89", "status": "running",
				"created_at": "2026-09-27T10:00:00.000Z"},
			{"id": "d2", "wire_name": "sa89-first", "alias": "sa89", "status": "done",
				"created_at": "2026-09-28T10:00:00.000Z"},
			{"id": "gone", "wire_name": "sa90-x", "alias": "sa90", "status": "dead",
				"created_at": "2026-09-28T10:00:00.000Z"},
		}})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	for who, want := range map[string]string{"sa21": "d1", "@sa21": "d1", "sa89": "live"} {
		id, _, err := c.ResolvePeer(context.Background(), "", who)
		if err != nil || id != want {
			t.Errorf("resolvePeer(%q) = %q, %v, want %q", who, id, err, want)
		}
	}
	if _, _, err := c.ResolvePeer(context.Background(), "", "sa90"); err == nil {
		t.Error("a dead card's alias resolved")
	}
	_, out, err := c.exitHandler(context.Background(), ctlReq("orch", ""), exitInput{Card: "@sa21"})
	if err != nil || !out.Asked || out.Card != "d1" {
		t.Fatalf("exit by alias of a done card = %+v, %v", out, err)
	}
	if len(exited) != 1 || exited[0] != "d1" {
		t.Fatalf("the room was asked to exit %v", exited)
	}
}

func TestSayWithNoCallerStillDelivers(t *testing.T) {
	board := &sayBoard{}
	srv := httptest.NewServer(board.handler())
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	// No agent header, as a human or non-atrium caller sends. It must deliver
	// with an empty sender rather than fail over the missing header.
	_, _, err := c.sayHandler(context.Background(), ctlReq("", "beta"),
		sayInput{To: "bob", Text: "your turn"})
	if err != nil {
		t.Fatalf("say with no caller: %v", err)
	}
	if !board.sawMsg {
		t.Fatal("the message was never posted to the board")
	}
	if board.gotFrom != "" {
		t.Errorf("the board got from %q, want empty when no header was sent", board.gotFrom)
	}
}

func TestRestartRefusesWithNoRoom(t *testing.T) {
	c := &controlMCP{hub: NewHub(Timings{})}
	_, _, err := c.restartHandler(context.Background(), ctlReq("a", ""), restartInput{})
	if err == nil {
		t.Fatal("a restart with no room named should be refused")
	}
}

func TestRestartForwardsToTheHub(t *testing.T) {
	// No room attached to this hub, so the forward fails at AskRestart, which is
	// enough to prove the handler routes a named room to the hub rather than
	// answering a stub. A live round trip is covered in restart_test.go.
	c := &controlMCP{hub: NewHub(Timings{})}
	_, out, err := c.restartHandler(context.Background(), ctlReq("a", "beta"), restartInput{})
	if err == nil {
		t.Fatal("restarting an unattached room should surface the hub's error")
	}
	if out.Room != "beta" {
		t.Errorf("the output should name the room it tried: %q", out.Room)
	}
}

func TestControlEndpointIsLoopbackOnly(t *testing.T) {
	hub := NewHub(Timings{})
	p := NewProxy(hub, nil, "", nil)
	p.SetControl(":7778")

	// A request from off the machine is refused before it reaches the MCP server.
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/_hub/mcp", nil)
	r.RemoteAddr = "203.0.113.7:5555"
	p.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("off-machine control call = %d, want 403", rec.Code)
	}

	// A loopback request gets past the gate and into the MCP server, which
	// refuses a bare GET/POST without a proper MCP body. Anything but 403 proves
	// the gate let it through.
	rec = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodPost, "/_hub/mcp", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	r.Host = "127.0.0.1:7778"
	p.ServeHTTP(rec, r)
	if rec.Code == http.StatusForbidden {
		t.Fatalf("loopback control call was refused by the gate")
	}
}

func TestControlUnmountedIs404(t *testing.T) {
	hub := NewHub(Timings{})
	p := NewProxy(hub, nil, "", nil) // no SetControl
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/_hub/mcp", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	p.ServeHTTP(rec, r)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a hub with no control server = %d, want 404", rec.Code)
	}
}

func TestLoopbackBase(t *testing.T) {
	cases := map[string]string{
		":7778":            "http://127.0.0.1:7778",
		"0.0.0.0:7778":     "http://127.0.0.1:7778",
		"127.0.0.1:7800":   "http://127.0.0.1:7800",
		"192.168.1.5:9000": "http://192.168.1.5:9000",
		"garbage":          "http://127.0.0.1:7778",
	}
	for in, want := range cases {
		if got := loopbackBase(in); got != want {
			t.Errorf("loopbackBase(%q) = %q, want %q", in, got, want)
		}
	}
}

// A HAND-STARTED SHARE IS NOT THE OPERATOR. zrok's proxy connects from loopback
// with the public Host and forwarding headers, and every operator-only route
// refuses it, saying why. See edge.LocalOperator.
func TestOperatorRoutesRefuseALocalProxy(t *testing.T) {
	p := NewProxy(NewHub(Timings{}), nil, "", nil)
	p.SetLaunchCaps(&fakeSettings{m: map[string]string{}})
	for _, route := range []struct{ method, path, body string }{
		{http.MethodPut, "/_hub/launch-caps", `{"default":50}`},
		{http.MethodPut, "/_hub/hosts", `{"hosts":["*.example.org"]}`},
		{http.MethodPost, "/_hub/restart", `{}`},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
		r.RemoteAddr = "127.0.0.1:50123"
		r.Host = "atrium.shares.zrok.io"
		r.Header.Set("X-Forwarded-For", "198.51.100.4")
		r.Header.Set("X-Proxy", "zrok")
		p.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "came through a proxy") {
			t.Errorf("%s %s through a share answered %d %s", route.method, route.path, w.Code, w.Body.String())
		}
	}
}

func TestPeersNameWhatANeedsInputCardWaitsOn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
				{"id": "c1", "wire_name": "waiter", "status": "needs-input"},
				{"id": "c2", "wire_name": "stalled", "status": "needs-input"},
				{"id": "c3", "wire_name": "busy", "status": "working"},
			}})
		case "/v1/tasks/c1/asks":
			_ = json.NewEncoder(w).Encode(map[string]any{"asks": []map[string]any{
				{"text": "which list", "asked_at": "2026-11-23T21:57:00Z"},
				{"text": "approve the mock", "verb": "approve", "stage": "mock", "asked_at": "2026-11-23T21:58:00Z"},
			}})
		case "/v1/tasks/c2/asks":
			_ = json.NewEncoder(w).Encode(map[string]any{"asks": []map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	_, out, err := c.peersHandler(context.Background(), ctlReq("me", "r1"), peersInput{})
	if err != nil {
		t.Fatalf("peers: %v", err)
	}
	by := map[string]peer{}
	for _, p := range out.Peers {
		by[p.Handle] = p
	}
	w := by["waiter"].WaitsOn
	if len(w) != 2 || w[0].Kind != "ask" || w[1].Kind != "gate" || w[0].Text != "which list" ||
		w[0].Link != srv.URL+"/r1/terminal/waiter" {
		t.Errorf("waiter waits on %+v", w)
	}
	if len(by["stalled"].WaitsOn) != 0 || len(by["busy"].WaitsOn) != 0 {
		t.Errorf("a card with no open ask, or one not needing input, waits on nothing: %+v", out.Peers)
	}
}

func TestTwoRepoLaunchesNameTheirOwnBriefPaths(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/launch" {
			http.NotFound(w, r)
			return
		}
		n++
		card := fmt.Sprintf("card%d", n)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": card, "wire_name": card,
			"worktree": "/cards/repo/" + card, "brief_path": "/state/" + card + "/BRIEF.md"})
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}

	var got []string
	for _, brief := range []string{"first job", "second job"} {
		_, out, err := c.launchHandler(context.Background(), ctlReq("a", "beta"),
			launchInput{StayOpen: true, Item: "f-test", Repo: "github.com/o/r", Brief: brief})
		if err != nil {
			t.Fatalf("launch: %v", err)
		}
		got = append(got, out.Brief)
	}
	if got[0] != "/state/card1/BRIEF.md" || got[1] != "/state/card2/BRIEF.md" {
		t.Fatalf("brief paths = %v, want one per card", got)
	}
}

func TestAnAskLinkIsTheCardsTerminalLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"name_links": true})
		case "/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
				{"id": "c1", "wire_name": "sg3/waiter", "status": "needs-input"},
			}})
		case "/v1/tasks/c1/asks":
			_ = json.NewEncoder(w).Encode(map[string]any{"asks": []map[string]any{{"text": "which list"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &controlMCP{board: srv.URL, client: srv.Client()}
	_, out, err := c.peersHandler(context.Background(), ctlReq("me", "r1"), peersInput{})
	if err != nil || len(out.Peers) != 1 || len(out.Peers[0].WaitsOn) != 1 ||
		out.Peers[0].WaitsOn[0].Link != srv.URL+"/r1/terminal/waiter" {
		t.Fatalf("peers = %+v, err = %v", out.Peers, err)
	}
}
