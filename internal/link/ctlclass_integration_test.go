//go:build integration

package link

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// headerTransport stamps a session's identity on every request, as Claude Code
// does with the headers in its MCP config.
type headerTransport struct{ agent, room string }

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if h.agent != "" {
		r.Header.Set(ctl.AgentHeader, h.agent)
	}
	if h.room != "" {
		r.Header.Set(wire.RoomHeader, h.room)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// classHarness is the control handler over a fake board that counts task lookups.
type classHarness struct {
	c       *controlMCP
	mcpURL  string
	board   *httptest.Server
	lookups *atomic.Int32
	audits  *[]auditLine
	// launches is every body posted to /v1/launch.
	launches *[]map[string]any
	mu       sync.Mutex
	clock    time.Time
	// flow is the flow row the fake hub answers for an item id.
	flow map[string]map[string]any
}

func newClassHarness(t *testing.T, tasks []map[string]any) *classHarness {
	t.Helper()
	h := &classHarness{lookups: &atomic.Int32{}, clock: time.Now(), launches: &[]map[string]any{}}
	h.board = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks":
			h.lookups.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": tasks})
		case strings.HasPrefix(r.URL.Path, "/_hub/flow/items/") && h.flow[strings.TrimPrefix(r.URL.Path, "/_hub/flow/items/")] != nil:
			_ = json.NewEncoder(w).Encode(h.flow[strings.TrimPrefix(r.URL.Path, "/_hub/flow/items/")])
		case r.Method == http.MethodPost && r.URL.Path == "/v1/launch":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			h.mu.Lock()
			*h.launches = append(*h.launches, body)
			h.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "new1", "wire_name": "kid"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(h.board.Close)
	var lines []auditLine
	h.audits = &lines
	h.c = &controlMCP{board: h.board.URL, client: h.board.Client(),
		audit: func(room, kind, detail string) { lines = append(lines, auditLine{room, kind, detail}) },
		now: func() time.Time {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.clock
		}}
	ts := httptest.NewServer(h.c.handler())
	t.Cleanup(ts.Close)
	h.mcpURL = ts.URL
	return h
}

func (h *classHarness) advance(d time.Duration) {
	h.mu.Lock()
	h.clock = h.clock.Add(d)
	h.mu.Unlock()
}

// connect opens a real MCP session as one caller.
func (h *classHarness) connect(t *testing.T, agent, room string) *mcp.ClientSession {
	t.Helper()
	cl := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "v0"}, nil)
	sess, err := cl.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             h.mcpURL,
		HTTPClient:           &http.Client{Transport: headerTransport{agent, room}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func toolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	res, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	sort.Strings(names)
	return names
}

// workerSeven is the six a worker talks and reports with, and atrium_publish, because workers write the reports, and
// atrium_git_push, because the cards that push to the hub are workers, and atrium_git_url, because the cards that read code they do not have are too.
// The name is the count it had before those.
var workerSeven = []string{"atrium_alias", "atrium_blocked", "atrium_capabilities", "atrium_ci", "atrium_close", "atrium_done", "atrium_export", "atrium_files", "atrium_gate", "atrium_get", "atrium_git_push", "atrium_git_sync", "atrium_git_url", "atrium_link", "atrium_merge", "atrium_need", "atrium_peers", "atrium_prompt", "atrium_publish", "atrium_put", "atrium_record", "atrium_remind", "atrium_report", "atrium_reports", "atrium_resources", "atrium_say", "atrium_status"}

// fullFifteen is f-021's eleven, f-019's two git tools, atrium_deploy, and atrium_model, and atrium_publish,
// all full-only. The name is the count it had before atrium_model.
var fullFifteen = []string{"atrium_alias", "atrium_backlog", "atrium_blocked", "atrium_capabilities", "atrium_ci", "atrium_close", "atrium_deploy", "atrium_done", "atrium_exit", "atrium_export", "atrium_files",
	"atrium_flow", "atrium_gate", "atrium_get", "atrium_git_collect", "atrium_git_push", "atrium_git_sync", "atrium_git_url", "atrium_item", "atrium_launch", "atrium_link", "atrium_merge", "atrium_model", "atrium_need", "atrium_peers", "atrium_prompt", "atrium_publish", "atrium_put", "atrium_record", "atrium_remind", "atrium_report", "atrium_reports", "atrium_resources",
	"atrium_say", "atrium_status", "atrium_transport", "atrium_worktrees", "restart_atrium", "restart_pty_host"}

func sameNames(t *testing.T, who string, got, want []string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s tools = %v, want %v", who, got, want)
	}
}

var classTasks = []map[string]any{
	{"id": "w1", "wire_name": "worker1", "status": "working", "tags": []string{"atrium:subagent", "origin:agent"}},
	{"id": "d1", "wire_name": "boss", "status": "working", "tags": []string{"atrium:director", "origin:agent"}},
	{"id": "u1", "wire_name": "human", "status": "working"},
	{"id": "b1", "wire_name": "both", "status": "working", "tags": []string{"atrium:subagent", "atrium:director"}},
}

func TestWorkerSeesSixToolsAndCannotReclaim(t *testing.T) {
	h := newClassHarness(t, classTasks)
	s := h.connect(t, "worker1", "alpha")
	sameNames(t, "worker", toolNames(t, s), workerSeven)

	for _, tool := range []string{"atrium_cull", "atrium_model"} {
		_, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool,
			Arguments: map[string]any{"card": "x", "model": "opus"}})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unknown tool") {
			t.Fatalf("%s by a worker: err = %v, want unknown tool", tool, err)
		}
	}
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "atrium_close",
		Arguments: map[string]any{"card": "x", "merged": true}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "does not reclaim") {
		t.Fatalf("atrium_close merged by a worker: err = %v, res = %+v", err, res)
	}

	res, err = h.connect(t, "boss", "alpha").CallTool(context.Background(), &mcp.CallToolParams{Name: "atrium_close",
		Arguments: map[string]any{"card": "worker1", "merged": true}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "predates cull") {
		t.Fatalf("atrium_close merged by a director did not reach the cull route: err = %v, res = %+v", err, res)
	}
}

func TestDirectorUntaggedAndBothGetEveryTool(t *testing.T) {
	h := newClassHarness(t, classTasks)
	for _, who := range []string{"boss", "human", "both"} {
		sameNames(t, who, toolNames(t, h.connect(t, who, "alpha")), fullFifteen)
	}
}

func TestUnknownAgentAndNoHeaderGetEveryTool(t *testing.T) {
	h := newClassHarness(t, classTasks)
	sameNames(t, "unknown agent", toolNames(t, h.connect(t, "nobody", "alpha")), fullFifteen)
	sameNames(t, "no header", toolNames(t, h.connect(t, "", "")), fullFifteen)
}

func TestFailedLookupFailsOpenToEveryTool(t *testing.T) {
	h := newClassHarness(t, classTasks)
	h.board.Close()
	sameNames(t, "board down", toolNames(t, h.connect(t, "worker1", "alpha")), fullFifteen)
}

// A found answer is remembered for a minute and looked up again after that.
func TestClassLookupIsCachedThenExpires(t *testing.T) {
	h := newClassHarness(t, classTasks)
	s := h.connect(t, "worker1", "alpha")
	_ = toolNames(t, s)
	_ = toolNames(t, s)
	if n := h.lookups.Load(); n != 1 {
		t.Fatalf("lookups inside a minute = %d, want 1", n)
	}
	h.advance(classTTL - time.Second)
	_ = toolNames(t, s)
	if n := h.lookups.Load(); n != 1 {
		t.Fatalf("lookups just inside the TTL = %d, want 1", n)
	}
	h.advance(2 * time.Second)
	_ = toolNames(t, s)
	if n := h.lookups.Load(); n != 2 {
		t.Fatalf("lookups after the TTL = %d, want 2", n)
	}
}

// A card the board does not know yet is not remembered as full.
func TestUnknownCardIsNotCached(t *testing.T) {
	h := newClassHarness(t, classTasks)
	s := h.connect(t, "nobody", "alpha")
	before := h.lookups.Load()
	_ = toolNames(t, s)
	if h.lookups.Load() == before {
		t.Fatalf("an unknown card was cached, want a lookup per request")
	}
}

func TestClassCacheIsBounded(t *testing.T) {
	h := newClassHarness(t, classTasks)
	for i := 0; i < classCacheMax+50; i++ {
		r, _ := http.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set(ctl.AgentHeader, "worker1")
		r.Header.Set(wire.RoomHeader, "room"+strings.Repeat("x", i))
		h.c.classOf(r)
	}
	if n := len(h.c.classes); n > classCacheMax {
		t.Fatalf("cache holds %d entries, cap is %d", n, classCacheMax)
	}
	h.advance(classTTL + time.Second)
	r, _ := http.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set(ctl.AgentHeader, "worker1")
	h.c.classOf(r)
	if n := len(h.c.classes); n != 1 {
		t.Fatalf("expired entries kept: %d entries, want 1", n)
	}
}

// The f-020 audit still wraps a launch made from the full set.
func TestFullSetLaunchIsStillAudited(t *testing.T) {
	h := newClassHarness(t, classTasks)
	s := h.connect(t, "boss", "alpha")
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "atrium_launch",
		Arguments: map[string]any{"cwd": "/work/dir"}})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	if res.IsError {
		t.Logf("launch answered an error result: %+v", res.Content)
	}
	found := false
	for _, l := range *h.audits {
		if l.kind == "ctl-launch" && strings.Contains(l.detail, "by boss@alpha (claimed)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit lines = %+v, want a ctl-launch by boss@alpha", *h.audits)
	}
}

func TestAResidentCallerGetsResidentEndingWords(t *testing.T) {
	h := newClassHarness(t, []map[string]any{
		{"id": "r1", "wire_name": "minion", "status": "working", "tags": []string{"atrium:subagent", "atrium:resident"}},
		{"id": "w1", "wire_name": "worker1", "status": "working", "tags": []string{"atrium:subagent"}},
	})
	descOf := func(s *mcp.ClientSession, tool string) string {
		res, err := s.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tl := range res.Tools {
			if tl.Name == tool {
				return tl.Description
			}
		}
		return ""
	}
	r := h.connect(t, "minion", "alpha")
	if d := descOf(r, "atrium_done"); !strings.HasPrefix(d, "Report that this task is finished") {
		t.Errorf("a resident's atrium_done reads %q", d)
	}
	if d := descOf(r, "atrium_blocked"); !strings.HasPrefix(d, "Report that something stops this task") {
		t.Errorf("a resident's atrium_blocked reads %q", d)
	}
	sameNames(t, "resident", toolNames(t, r), workerSeven)
	if d := descOf(h.connect(t, "worker1", "alpha"), "atrium_done"); !strings.HasPrefix(d, "End your work") {
		t.Errorf("a plain worker's atrium_done reads %q", d)
	}
}

func TestAChatCardSeesAtriumNeedAndNoOtherTool(t *testing.T) {
	h := newClassHarness(t, []map[string]any{
		{"id": "c1", "wire_name": "chatty", "status": "working", "tags": []string{"atrium:lean", "atrium:superlean", ChatTag, ElevatedTag}},
	})
	sameNames(t, "chat", toolNames(t, h.connect(t, "chatty", "alpha")), []string{"atrium_need"})
}

func TestTheHubsItemToolCarriesTheWaitsAndARoomsRefusesThem(t *testing.T) {
	h := newClassHarness(t, classTasks)
	s := h.connect(t, "boss", "alpha")
	wants := map[string]string{"wait_check": "wait_check needs id", "wait_bogus": "is not one of wait_add"}
	for args, want := range wants {
		res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "atrium_item",
			Arguments: map[string]any{"action": args}})
		if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, want) {
			t.Fatalf("atrium_item %s: err = %v, res = %+v", args, err, res)
		}
	}
	_, _, err := ownerItemTools{}.itemHandler(context.Background(), nil, itemInput{Action: "wait_list"})
	if err == nil || !strings.Contains(err.Error(), "hub's atrium_item") {
		t.Fatalf("a room's atrium_item wait_list = %v", err)
	}
}
