//go:build integration

package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A deploy puts a new build over the exe a live session's `atrium control` came from. The next request reaches a
// child of the new build, which serves its own tools, and the client is told the list changed, on both handshakes:
// the stateless one, where the notice rides the moved subscriptions/listen stream, and initialize.
func TestControlSuperviseServesTheNewBuildAfterADeploy(t *testing.T) {
	for _, v := range []string{"", "2025-11-25"} {
		t.Run("protocol="+v, func(t *testing.T) { superviseDeploy(t, v) })
	}
}

func superviseDeploy(t *testing.T, version string) {
	file := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(file, []byte("tool_old"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CONTROL_TOOL_FILE", file)
	var stamp atomic.Value
	stamp.Store("old")
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &ctlSuper{
		exe: os.Args[0], args: []string{"-test.run=^TestControlSuperviseFakeServer$"},
		out: outW, errw: os.Stderr, stamp: func() string { return stamp.Load().(string) },
	}
	ran := make(chan error, 1)
	go func() { ran <- s.run(context.Background(), inR); _ = outW.Close() }()

	changed := make(chan struct{}, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	}).Connect(ctx, &mcp.IOTransport{Reader: outR, Writer: inW}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	names := func() []string {
		res, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, tl := range res.Tools {
			out = append(out, tl.Name)
		}
		return out
	}
	if got := names(); len(got) != 1 || got[0] != "tool_old" {
		t.Fatalf("before the deploy: %v", got)
	}

	if err := os.WriteFile(file, []byte("tool_new"), 0o644); err != nil {
		t.Fatal(err)
	}
	stamp.Store("new")
	if got := names(); len(got) != 1 || got[0] != "tool_new" {
		t.Fatalf("after the deploy: %v", got)
	}
	select {
	case <-changed:
	case <-ctx.Done():
		t.Fatal("no notifications/tools/list_changed after the swap")
	}
	if got := names(); len(got) != 1 || got[0] != "tool_new" {
		t.Fatalf("a second list: %v", got)
	}

	_ = cs.Close()
	select {
	case <-ran:
	case <-ctx.Done():
		t.Fatal("the supervisor did not end when the client left")
	}
	for i, c := range s.all {
		select {
		case <-c.done:
		default:
			t.Fatalf("child %d still running", i)
		}
	}
}

// TestControlSuperviseFakeServer is the child the test above starts: an MCP server whose one tool is named by a file.
func TestControlSuperviseFakeServer(t *testing.T) {
	file := os.Getenv("FAKE_CONTROL_TOOL_FILE")
	if file == "" {
		t.Skip("only as the child of TestControlSuperviseServesTheNewBuildAfterADeploy")
	}
	name, err := os.ReadFile(file)
	if err != nil {
		os.Exit(2)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "fake"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: string(name)}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, struct{}, error) {
		return nil, struct{}{}, nil
	})
	_ = s.Run(context.Background(), &mcp.StdioTransport{})
	os.Exit(0)
}
