package cli

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/base/forge"
	"github.com/dovholuknf/atrium/internal/link"
)

// `atrium ci`, which is link.CIDoor. This only reaches the hub's forge through this room's daemon
// (internal/daemon/hubci.go). Nothing here runs gh.

// ciWait bounds a CI question: the hub runs gh, and an artifact download may take a while.
const ciWait = 6 * time.Minute

var errOlderCIRoom = errors.New("this room predates atrium ci. update the room")

func roomCIDoor() link.CIDoor {
	return link.CIDoor{
		Ask: func(ctx context.Context, _ *mcp.CallToolRequest, in forge.HubCIAsk) (forge.HubCI, error) {
			var ans forge.HubCI
			err := askFor(ctx, ciWait, http.MethodPost, "/v1/hub/ci", in, &ans)
			if olderRoom(err) {
				return ans, errOlderCIRoom
			}
			return ans, err
		},
	}
}
