package cli

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/link/ctl"
)

// controlServersKept bounds the per-card servers controlHTTP keeps. Past it they are built again.
const controlServersKept = 256

// controlHTTP keeps one server per proved card, because each reads that card where stdio reads its environment.
func controlHTTP() http.Handler {
	var mu sync.Mutex
	kept := map[daemon.MCPCard]*mcp.Server{}
	chat := chatControlServer()
	return ctl.ToolsChangedOnce(mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		c, _ := daemon.MCPCardFrom(r.Context())
		if c.Chat {
			return chat
		}
		mu.Lock()
		defer mu.Unlock()
		if s, ok := kept[c]; ok {
			return s
		}
		if len(kept) >= controlServersKept {
			clear(kept)
		}
		s := controlServerFor(r.Context())
		kept[c] = s
		return s
	}, &mcp.StreamableHTTPOptions{Stateless: true}))
}

// cardEnv prefers the card the room proved, since the room's own environment names no card.
func cardEnv(ctx context.Context, key string) string {
	if c, ok := daemon.MCPCardFrom(ctx); ok {
		switch key {
		case "ATRIUM_AGENT_NAME":
			return c.Agent
		case "ATRIUM_TASK_ID":
			return c.Task
		case "ATRIUM_ROOM":
			return c.Room
		}
	}
	return os.Getenv(key)
}

// cardDir is the calling card's working directory, where a stdio server was started.
func cardDir(ctx context.Context) string {
	if c, ok := daemon.MCPCardFrom(ctx); ok && c.Cwd != "" {
		return filepath.FromSlash(c.Cwd)
	}
	dir, _ := os.Getwd()
	return dir
}
