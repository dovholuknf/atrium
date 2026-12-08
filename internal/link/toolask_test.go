package link

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

// A restart over the link is of the relaying room, whatever the body names, and is audited as the caller there.
func TestToolAskRestartsOnlyTheRelayingRoom(t *testing.T) {
	var rows []string
	c := &controlMCP{hub: NewHub(Timings{}), audit: func(room, kind, detail string) {
		rows = append(rows, room+"|"+kind+"|"+detail)
	}}
	if !hubAskPath(hubRestartPtyHostPath) || !hubAskPath(hubRestartPath) || !hubAskPath(hubDeployPath) {
		t.Fatal("a tool path is not relayable")
	}
	ans := c.hubAsk(context.Background(), "beta", wire.RelayRequest{Op: "hub", From: "sa1", Method: http.MethodPost,
		Path: hubRestartPtyHostPath, Body: json.RawMessage(`{"room":"gamma"}`)})
	if ans.OK || !strings.Contains(ans.Error, "ask beta to restart its pty host") {
		t.Fatalf("answer = %+v", ans)
	}
	if len(rows) != 1 || !strings.HasPrefix(rows[0], "beta|ctl-restart-pty-host|") || !strings.Contains(rows[0], "sa1") {
		t.Fatalf("rows = %v", rows)
	}
	if ans := c.hubAsk(context.Background(), "beta", wire.RelayRequest{Op: "hub", From: "sa1", Method: http.MethodGet,
		Path: hubRestartPath}); ans.OK || ans.Code != http.StatusBadRequest {
		t.Fatalf("a GET restart = %+v", ans)
	}
}
