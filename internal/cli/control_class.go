package cli

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/link"
	"github.com/dovholuknf/atrium/internal/link/ctl"
)

// classTTL is how long the card's class is remembered, as the hub remembers it.
const classTTL = time.Minute

// stdioClass is the class of the session this server serves, read from its card's tags on this room. A session
// atrium did not start, or a card the room cannot find yet, gets the full set and is asked again next time.
type stdioClass struct {
	me     string
	tagsOf func(ctx context.Context, me string) []string

	mu      sync.Mutex
	class   ctl.Class
	expires time.Time
}

func (c *stdioClass) of(ctx context.Context) ctl.Class {
	if c.me == "" {
		return ctl.ClassFull
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return c.class
	}
	tags := c.tagsOf(ctx, c.me)
	if tags == nil {
		return ctl.ClassFull
	}
	c.class, c.expires = link.ClassOfTags(tags), time.Now().Add(classTTL)
	return c.class
}

// classFilter serves a session only the tools the hub serves its class: tools/list leaves the rest out and
// tools/call refuses them as unknown.
func classFilter(c *stdioClass) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil &&
				!ctl.InClass(call.Params.Name, c.of(ctx)) {
				return nil, fmt.Errorf("unknown tool %q", call.Params.Name)
			}
			res, err := next(ctx, method, req)
			lr, ok := res.(*mcp.ListToolsResult)
			if err != nil || !ok {
				return res, err
			}
			class := c.of(ctx)
			out := *lr
			out.Tools = nil
			for _, t := range lr.Tools {
				if ctl.InClass(t.Name, class) {
					out.Tools = append(out.Tools, t)
				}
			}
			return &out, nil
		}
	}
}

func newStdioClass(ctx context.Context) *stdioClass {
	return &stdioClass{me: strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME")), tagsOf: myTags}
}
