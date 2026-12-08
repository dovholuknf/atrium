//go:build integration

package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/link"
)

func classClient(t *testing.T, tags []string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	s := mcp.NewServer(&mcp.Implementation{Name: "atrium-control"}, nil)
	s.AddReceivingMiddleware(classFilter(&stdioClass{me: "w1",
		tagsOf: func(context.Context, string) []string { return tags }}))
	addPeerTools(s)
	addCloseTool(s)
	addNeedTool(s)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func listed(t *testing.T, cs *mcp.ClientSession) map[string]bool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	return got
}

func TestStdioControlServesAWorkerOnlyTheHubsWorkerTools(t *testing.T) {
	cs := classClient(t, []string{link.SubagentTag, link.OriginTag})
	got := listed(t, cs)
	for _, want := range []string{"atrium_say", "atrium_done", "atrium_blocked", "atrium_ready", "atrium_close"} {
		if !got[want] {
			t.Errorf("a worker lacks %s: %v", want, got)
		}
	}
	for _, gone := range []string{"atrium_exit", "atrium_launch"} {
		if got[gone] {
			t.Errorf("a worker was served %s", gone)
		}
	}
	_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "atrium_exit", Arguments: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("atrium_exit by a worker: err = %v, want unknown tool", err)
	}
}

func TestStdioControlServesAnItemWorkerNoSay(t *testing.T) {
	got := listed(t, classClient(t, []string{link.SubagentTag, link.ItemTag}))
	if got["atrium_say"] || got["atrium_peers"] || !got["atrium_done"] {
		t.Fatalf("an item worker was served %v", got)
	}
}

func TestStdioControlServesACardItCannotReadEverything(t *testing.T) {
	got := listed(t, classClient(t, nil))
	if !got["atrium_exit"] || !got["atrium_launch"] || !got["atrium_say"] {
		t.Fatalf("a card with no tags was served %v", got)
	}
}
