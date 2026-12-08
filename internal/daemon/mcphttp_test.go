package daemon

import (
	"encoding/json"
	"errors"
	"testing"
)

func mcpServerOf(t *testing.T, raw, name string) map[string]any {
	t.Helper()
	var doc struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("not JSON: %v: %s", err, raw)
	}
	return doc.MCPServers[name]
}

func TestMCPHTTPArgsSwapsControlAndRelayAndKeepsTheRest(t *testing.T) {
	const room = "http://127.0.0.1:7801/mcp"
	control := `{"mcpServers":{"atrium-control":{"command":"C:/x/.atrium/bin/atrium.exe","args":["control"]},"other":{"command":"o"}}}`
	relay := `{"mcpServers":{"atrium-control":{"type":"stdio","command":"atrium","args":["mcp-relay","--url","http://h:9/_hub/mcp"]}}}`
	bare := `{"mcpServers":{"atrium-control":{"command":"atrium","args":["mcp-relay"]}}}`
	theirs := `{"mcpServers":{"atrium-control":{"type":"http","url":"http://mine/mcp"}}}`
	files := map[string]string{"/f/control.json": control}
	read := func(p string) ([]byte, error) {
		if s, ok := files[p]; ok {
			return []byte(s), nil
		}
		return nil, errors.New("no such file")
	}

	for _, tc := range []struct {
		name, in, url, proof, room string
		same                       bool
	}{
		{"control from a file", "/f/control.json", room, "${ATRIUM_CARD_PROOF}", "", false},
		{"control inline", control, room, "${ATRIUM_CARD_PROOF}", "", false},
		{"relay with a url", relay, "http://h:9/_hub/mcp", "", "${ATRIUM_ROOM}", false},
		{"relay without one", bare, "http://127.0.0.1:7778/_hub/mcp", "", "${ATRIUM_ROOM}", false},
		{"an operator's http entry", theirs, "", "", "", true},
		{"a file that is not there", "/f/missing.json", "", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--model", "m", "--mcp-config", tc.in, "--print"}
			out := mcpHTTPArgs(args, room, read)
			if len(out) != len(args) || out[0] != "--model" || out[4] != "--print" {
				t.Fatalf("args moved: %q", out)
			}
			if tc.same {
				if out[3] != tc.in {
					t.Fatalf("changed %q to %q", tc.in, out[3])
				}
				return
			}
			s := mcpServerOf(t, out[3], "atrium-control")
			h, _ := s["headers"].(map[string]any)
			if s["type"] != "http" || s["url"] != tc.url || h["X-Atrium-Agent"] != "${ATRIUM_AGENT_NAME}" ||
				h["X-Atrium-Mcp"] != "http" {
				t.Fatalf("atrium-control = %v", s)
			}
			if got, _ := h[MCPTokenHeader].(string); got != tc.proof {
				t.Fatalf("proof header = %q, want %q", got, tc.proof)
			}
			if got, _ := h["X-Atrium-Room"].(string); got != tc.room {
				t.Fatalf("room header = %q, want %q", got, tc.room)
			}
			if tc.in == control && mcpServerOf(t, out[3], "other")["command"] != "o" {
				t.Fatalf("the other server was lost: %s", out[3])
			}
		})
	}
	if args := []string{"--mcp-config", control}; mcpHTTPArgs(args, room, read)[1] == args[1] {
		t.Fatal("the last argument was not rewritten")
	}
}
