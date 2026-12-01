//go:build integration

package link

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/link/ctl"
)

// Every answer from /_hub/mcp carries the fingerprint of the tools served, the same on every request of one build,
// so the stdio relay can tell a client its list changed after a hub deploy.
func TestControlAnswersCarryTheToolsFingerprint(t *testing.T) {
	h := newControl("", nil, nil).handler()
	var seen []string
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/_hub/mcp",
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		seen = append(seen, w.Header().Get(ctl.ToolsHeader))
	}
	if seen[0] == "" || seen[0] != seen[1] {
		t.Fatalf("fingerprints %q, want one non-empty value twice", seen)
	}
}
