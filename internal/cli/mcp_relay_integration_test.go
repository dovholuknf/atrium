//go:build integration

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The hub is down for the first request, then comes back on the same address. The
// relay answers once it is up, and sends the identity headers.
func TestMCPRelayRidesOutAHubRestart(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // the hub is down

	var out bytes.Buffer
	r := &mcpRelay{
		url: "http://" + addr + "/_hub/mcp", client: &http.Client{}, retryFor: 10 * time.Second,
		backoff: 20 * time.Millisecond, cap: 50 * time.Millisecond,
		headers: map[string]string{"X-Atrium-Agent": "w1", "X-Atrium-Room": "m1"},
		out:     &out,
	}
	var gotAgent, gotRoom atomic.Value
	go func() {
		time.Sleep(300 * time.Millisecond) // wait: the hub staying down while the relay retries is what is under test
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return
		}
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			gotAgent.Store(q.Header.Get("X-Atrium-Agent"))
			gotRoom.Store(q.Header.Get("X-Atrium-Room"))
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}\n\n"))
		}))
	}()

	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
	if err := r.run(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}` {
		t.Fatalf("out = %q", got)
	}
	if gotAgent.Load() != "w1" || gotRoom.Load() != "m1" {
		t.Fatalf("headers = %v %v", gotAgent.Load(), gotRoom.Load())
	}
}

// A hub that stays down answers the caller with a JSON-RPC error, not silence.
func TestMCPRelayGivesUpWithAnError(t *testing.T) {
	var out bytes.Buffer
	r := &mcpRelay{
		url: "http://127.0.0.1:1/_hub/mcp", client: &http.Client{}, retryFor: 100 * time.Millisecond,
		backoff: 20 * time.Millisecond, cap: 20 * time.Millisecond, out: &out,
	}
	_ = r.run(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call"}`+"\n"))
	if !strings.Contains(out.String(), `"id":7`) || !strings.Contains(out.String(), "unreachable") {
		t.Fatalf("out = %q", out.String())
	}
}

// A hub that reads the request and drops the connection may have run it. The relay
// must not send it again: exactly one POST, and the caller gets an error.
func TestMCPRelayDoesNotResendAReadRequest(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		_, _ = io.ReadAll(q.Body)
		posts.Add(1)
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	}))
	defer srv.Close()
	var out bytes.Buffer
	r := &mcpRelay{
		url: srv.URL, client: &http.Client{}, retryFor: 2 * time.Second,
		backoff: 10 * time.Millisecond, cap: 10 * time.Millisecond, out: &out,
	}
	_ = r.run(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/call"}`+"\n"))
	if n := posts.Load(); n != 1 {
		t.Fatalf("posts = %d, want 1", n)
	}
	if !strings.Contains(out.String(), `"id":3`) || !strings.Contains(out.String(), "error") {
		t.Fatalf("out = %q", out.String())
	}
}

// A hub that comes back from a deploy with other tools answers with another fingerprint. The relay passes the
// answer and then tells the client the list changed, once. The first fingerprint is not a change.
func TestMCPRelaySaysToolsChangedWhenTheHubsFingerprintDoes(t *testing.T) {
	var fp atomic.Value
	fp.Store("aaa")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("X-Atrium-Tools", fp.Load().(string))
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer srv.Close()
	var out bytes.Buffer
	r := &mcpRelay{url: srv.URL, client: &http.Client{}, retryFor: time.Second, out: &out}
	line := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"
	_ = r.run(context.Background(), strings.NewReader(line+line))
	if strings.Contains(out.String(), "list_changed") {
		t.Fatalf("the same fingerprint said changed: %q", out.String())
	}
	fp.Store("bbb")
	out.Reset()
	_ = r.run(context.Background(), strings.NewReader(line+line))
	if n := strings.Count(out.String(), `"method":"notifications/tools/list_changed"`); n != 1 {
		t.Fatalf("list_changed %d times, want 1: %q", n, out.String())
	}
}

// A session that listed its tools against a hub from before the fingerprint, then sees the hub come back from a
// deploy with new tools and a fingerprint, is told the list changed and lists the new schema.
func TestMCPRelayTellsASessionListedOnAnOldHubThatToolsChanged(t *testing.T) {
	type oldIn struct {
		Task string `json:"task"`
	}
	type newIn struct {
		Task     string `json:"task"`
		TopLevel bool   `json:"top_level,omitempty"`
	}
	hub := func(add func(*mcp.Server)) http.Handler {
		s := mcp.NewServer(&mcp.Implementation{Name: "hub"}, nil)
		add(s)
		return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true})
	}
	oldHub := hub(func(s *mcp.Server) {
		mcp.AddTool(s, &mcp.Tool{Name: "atrium_launch_worker"}, func(context.Context, *mcp.CallToolRequest, oldIn) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{}, nil, nil
		})
	})
	newMux := hub(func(s *mcp.Server) {
		mcp.AddTool(s, &mcp.Tool{Name: "atrium_launch_worker"}, func(context.Context, *mcp.CallToolRequest, newIn) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{}, nil, nil
		})
	})
	newHub := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("X-Atrium-Tools", "new")
		newMux.ServeHTTP(w, q)
	})
	var cur atomic.Pointer[http.Handler]
	cur.Store(&oldHub)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		(*cur.Load()).ServeHTTP(w, q)
	}))
	defer srv.Close()

	cr, rw := io.Pipe()
	rr, cw := io.Pipe()
	r := &mcpRelay{url: srv.URL, client: &http.Client{}, retryFor: time.Second, out: rw}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = r.run(ctx, rr)
		_ = rw.Close()
	}()
	changed := make(chan struct{}, 4)
	c := mcp.NewClient(&mcp.Implementation{Name: "session"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	})
	cs, err := c.Connect(ctx, &mcp.IOTransport{Reader: cr, Writer: cw}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cs.Close()
		_ = cw.Close()
		<-done
	}()
	schema := func() string {
		res, err := cs.ListTools(ctx, nil)
		if err != nil || len(res.Tools) != 1 {
			t.Fatalf("list = %v %v", res, err)
		}
		b, _ := json.Marshal(res.Tools[0].InputSchema)
		return string(b)
	}
	if s := schema(); strings.Contains(s, "top_level") {
		t.Fatalf("old hub schema = %s", s)
	}

	nh := http.Handler(newHub)
	cur.Store(&nh)
	if err := cs.Ping(ctx, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-ctx.Done():
		t.Fatal("no tools/list_changed after the hub came back with new tools")
	}
	if s := schema(); !strings.Contains(s, "top_level") {
		t.Fatalf("new hub schema = %s", s)
	}
}
