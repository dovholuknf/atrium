package link

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/link/ctl"
)

// ── control tools ───────────────────────────────────────

// gitTimeout is how long a control tool waits for a sync or a collect. A first clone over
// an overlay is minutes.
const gitTimeout = gitsync.CommandBound + 2*time.Minute

// GitWait is gitTimeout for the stdio server's push, which waits on the same git.
const GitWait = gitTimeout

// registerGit adds the git tools to the control server being built, through `addTool`.
func (c *controlMCP) registerGit(s *mcp.Server, class ctl.Class) {
	// And the cards that read code they do not have. A read, so no audit line. See git_url.go.
	addTool(s, class, &mcp.Tool{Name: "atrium_git_url", Description: gitURLToolDesc}, c.gitURLHandler)
}

// gitDoor is atrium_git_url as the hub serves it: the caller's card and room from its headers,
// the room asked through the hub's board, and the lookup the hub's own.
func (c *controlMCP) gitDoor() GitDoor {
	return GitDoor{
		IsCard: func(req *mcp.CallToolRequest) bool { return ctl.AgentOf(req) != "" },
		Room: func(ctx context.Context, req *mcp.CallToolRequest, long bool, method, path string, body, out any) error {
			cl := c
			if long {
				cl = c.longClient()
			}
			return cl.Ask(ctx, method, path, ctl.RoomOf(req), body, out)
		},
		Lookup: func(ctx context.Context, _ *mcp.CallToolRequest, q url.Values) (gitsync.URLAnswer, error) {
			var ans gitsync.URLAnswer
			err := c.Ask(ctx, http.MethodGet, "/_hub/git/url?"+q.Encode(), "", nil, &ans)
			return ans, err
		},
	}
}

func (c *controlMCP) longClient() *controlMCP {
	return &controlMCP{board: c.board, client: &http.Client{Timeout: gitTimeout, Transport: c.client.Transport}}
}
