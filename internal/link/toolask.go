package link

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/link/deploy"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// What restart_atrium, restart_pty_host, atrium_deploy, atrium_record and atrium_prompt did, asked by the CLI
// verbs of the same names through a room's link. Each runs the handler the tool ran, audited the same way, with the
// caller FROM THE LINK: the room that relayed it and the card it names there, never a field of the body.

const (
	hubRestartPath        = "/_hub/restart"
	hubRestartPtyHostPath = "/_hub/restart-pty-host"
	hubDeployPath         = "/_hub/deploy"
	hubRecordPath         = "/_hub/record"
	hubPromptPath         = "/_hub/prompt"
)

func toolAskPath(base string) bool {
	return base == hubRestartPath || base == hubRestartPtyHostPath || base == hubDeployPath || base == hubRecordPath ||
		base == hubPromptPath
}

// toolAsk answers one of them. A restart is only ever of the caller's own room.
func (c *controlMCP) toolAsk(ctx context.Context, from, base string, req wire.RelayRequest) RelayAnswer {
	h := http.Header{}
	h.Set(ctl.AgentHeader, req.From)
	h.Set(wire.RoomHeader, from)
	call := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: h}}
	switch base {
	case hubRestartPath:
		return runToolAsk(ctx, call, req.Body, audited(c, "ctl-restart", describeRestart, c.restartHandler), nil)
	case hubRecordPath:
		return runToolAsk(ctx, call, req.Body, c.recordHandler, nil)
	case hubPromptPath:
		return runToolAsk(ctx, call, req.Body, c.docsMCP().PromptHandler, nil)
	case hubRestartPtyHostPath:
		return runToolAsk(ctx, call, req.Body, audited(c, "ctl-restart-pty-host", describeRestartPtyHost,
			c.restartPtyHostHandler), func(in *restartPtyHostInput) { in.Room = "" })
	default:
		m := c.deployMCP()
		return runToolAsk(ctx, call, req.Body, ctl.Audited(c, "ctl-deploy", deploy.DescribeDeploy, m.DeployHandler), nil)
	}
}

func runToolAsk[In, Out any](ctx context.Context, call *mcp.CallToolRequest, body json.RawMessage,
	h func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error), pin func(*In)) RelayAnswer {

	var in In
	if len(body) > 0 && json.Unmarshal(body, &in) != nil {
		return RelayAnswer{Code: http.StatusBadRequest, Error: "the body is not a JSON object"}
	}
	if pin != nil {
		pin(&in)
	}
	_, out, err := h(ctx, call, in)
	if err != nil {
		var be *ctl.BoardError
		if errors.As(err, &be) {
			return RelayAnswer{Code: be.Code, Error: be.Msg}
		}
		return RelayAnswer{Code: http.StatusBadRequest, Error: err.Error()}
	}
	data, _ := json.Marshal(out)
	return RelayAnswer{OK: true, Data: data}
}
