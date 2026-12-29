//go:build integration

package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/link/ctl"
)

type headerTrip struct{ agent string }

func (h headerTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(ctl.AgentHeader, h.agent)
	r.Header.Set(ctl.HTTPHeader, "http")
	return http.DefaultTransport.RoundTrip(r)
}

func controlHTTPAs(t *testing.T, c daemon.MCPCard) *httptest.Server {
	t.Helper()
	h := controlHTTP()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(daemon.WithMCPCard(r.Context(), c)))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestControlOverHTTPIsTheCardTheRoomProvedNotTheRoomsOwnEnvironment(t *testing.T) {
	stdioAgainst(t, &stdioBoard{}, "room-a")
	srv := controlHTTPAs(t, daemon.MCPCard{Agent: "sa2", Task: "c2", Room: "room-a", Cwd: t.TempDir()})

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL,
		HTTPClient: &http.Client{Transport: headerTrip{agent: "sa2"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "atrium_peers", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("atrium_peers: %v %+v", err, res)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out PeersOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Me != "sa2" {
		t.Fatalf("me = %q, want the proved card sa2, not the environment's sa1", out.Me)
	}
	for _, p := range out.Peers {
		if p.Handle == "sa2" {
			t.Fatalf("the caller is listed as its own peer: %+v", out.Peers)
		}
	}
	if c := newStdioClass(daemon.WithMCPCard(ctx, daemon.MCPCard{Agent: "sa2"})); c.me != "sa2" {
		t.Fatalf("the tool class is read for %q, not the proved card sa2", c.me)
	}
}

func TestControlOverHTTPSaysToolsChangedOnceToACallerThatNeverListed(t *testing.T) {
	stdioAgainst(t, &stdioBoard{}, "room-a")
	srv := controlHTTPAs(t, daemon.MCPCard{Agent: "sa3", Task: "c3", Room: "room-a"})
	post := func(method string) string {
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{"name":"atrium_peers","arguments":{}}}`
		r, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set(ctl.AgentHeader, "sa3")
		r.Header.Set(ctl.HTTPHeader, "http")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	const said = "notifications/tools/list_changed"
	first := post("tools/call")
	if !strings.Contains(first, said) || !strings.Contains(first, `"result"`) {
		t.Fatalf("first call: %s", first)
	}
	if strings.Index(first, said) > strings.Index(first, `"result"`) {
		t.Fatalf("list_changed came after the result: %s", first)
	}
	if again := post("tools/call"); strings.Contains(again, said) || !strings.Contains(again, `"result"`) {
		t.Fatalf("second call: %s", again)
	}
}

func TestDoneOverHTTPEndsTheProvedCardWhenTheRoomsEnvironmentNamesNone(t *testing.T) {
	b := &stdioBoard{}
	stdioAgainst(t, b, "room-a")
	t.Setenv("ATRIUM_AGENT_NAME", "")
	ctx := daemon.WithMCPCard(context.Background(), daemon.MCPCard{Agent: "sa2", Task: "c2", Room: "room-a"})
	out, err := endReport(ctx, nil, map[string]any{"status": "done", "sha": "abc"})
	if err != nil || !out.Recorded || b.reportedTo != "/v1/tasks/c2/report" {
		t.Fatalf("done as sa2 over HTTP: %v %+v, reported to %q", err, out, b.reportedTo)
	}
}
