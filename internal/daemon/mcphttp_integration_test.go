//go:build integration

package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/store"
)

func liveMCPCard(t *testing.T, d *Daemon, name string) string {
	t.Helper()
	c, _, err := d.st.Register(store.Observed{WireName: name, Worktree: "/tmp/" + name, Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetStatus(c.ID, store.StatusRunning); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func TestAnMCPTokenOpensItsOwnCardUnderItsOwnNameOnly(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	a, b := liveMCPCard(t, d, "a"), liveMCPCard(t, d, "b")
	ta, tb := d.mcpToken(a, "a"), d.mcpToken(b, "b")
	if ta == "" || tb == "" || ta == tb {
		t.Fatalf("tokens %q %q", ta, tb)
	}
	if card, ok := d.mcpCheck(ta, "a"); !ok || card != a {
		t.Fatalf("own token: %q %v", card, ok)
	}
	for _, tc := range []struct{ name, token, agent string }{
		{"another name", ta, "b"},
		{"another card's token", tb, "a"},
		{"a token for another card id", b + ta[len(a):], "a"},
		{"no name", ta, ""},
		{"garbage", "nope", "a"},
	} {
		if _, ok := d.mcpCheck(tc.token, tc.agent); ok {
			t.Errorf("%s was let in", tc.name)
		}
	}
	if err := d.st.SetStatus(a, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.mcpCheck(ta, "a"); ok {
		t.Fatal("a card that is not live was let in")
	}
}

func TestServeMCPHandsTheProvedCardOnAndRefusesTheRest(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	a := liveMCPCard(t, d, "a")
	var got MCPCard
	d.ControlMCP = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = MCPCardFrom(r.Context())
	})
	call := func(token, agent string) int {
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		r.Header.Set(ctl.AgentHeader, agent)
		r.Header.Set(MCPTokenHeader, token)
		w := httptest.NewRecorder()
		d.serveMCP(w, r)
		return w.Code
	}
	if code := call("", "a"); code != http.StatusUnauthorized {
		t.Fatalf("no proof: %d", code)
	}
	if code := call(d.mcpToken(a, "a"), "b"); code != http.StatusUnauthorized {
		t.Fatalf("another name: %d", code)
	}
	if got.Task != "" {
		t.Fatalf("a refused call reached the server: %+v", got)
	}
	if code := call(d.mcpToken(a, "a"), "a"); code != http.StatusOK {
		t.Fatalf("own proof: %d", code)
	}
	if got.Task != a || got.Agent != "a" || got.Cwd != "/tmp/a" || got.Chat {
		t.Fatalf("the server got %+v", got)
	}
}
