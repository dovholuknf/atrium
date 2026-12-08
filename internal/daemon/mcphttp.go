package daemon

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// MCPTokenEnv carries a card's /mcp token. In the environment and nowhere else: never in argv, a file or a log.
const MCPTokenEnv = "ATRIUM_CARD_PROOF"

// MCPTokenHeader carries the token, accepted on /mcp alone. No TOKEN in the name: Claude Code blanks such a header.
const MCPTokenHeader = "X-Atrium-Card-Proof"

// mcpKeySetting is the room's key the tokens are derived from. Never exported and never served.
const mcpKeySetting = "mcp_card_key"

// MCPCard is the card a request to /mcp proved it is.
type MCPCard struct {
	Agent, Task, Room, Cwd string
	Chat                   bool
}

type mcpCardKey struct{}

// MCPCardFrom is the card a request to /mcp proved, for a tool reading who called it.
func MCPCardFrom(ctx context.Context) (MCPCard, bool) {
	c, ok := ctx.Value(mcpCardKey{}).(MCPCard)
	return c, ok
}

// WithMCPCard is ctx carrying c, as /mcp hands it to the control server.
func WithMCPCard(ctx context.Context, c MCPCard) context.Context {
	return context.WithValue(ctx, mcpCardKey{}, c)
}

var mcpKeyMu sync.Mutex

// mcpKey is the room's token key, made and stored on first use when create is set.
func (d *Daemon) mcpKey(create bool) []byte {
	mcpKeyMu.Lock()
	defer mcpKeyMu.Unlock()
	if v, err := d.st.Setting(mcpKeySetting); err == nil {
		if k, err := hex.DecodeString(strings.TrimSpace(v)); err == nil && len(k) == 32 {
			return k
		}
	}
	if !create {
		return nil
	}
	k := make32()
	if k == nil || d.st.SetSetting(mcpKeySetting, hex.EncodeToString(k)) != nil {
		return nil
	}
	return k
}

func make32() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil
	}
	return k
}

// mcpSecret binds the card and the agent name it was launched as, so a token opens one card under one name.
func mcpSecret(key []byte, card, agent string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(card + "\n" + agent))
	return m.Sum(nil)
}

// mcpToken is derived, not stored, so a runner the pty host kept through a restart still has a good one.
func (d *Daemon) mcpToken(card, agent string) string {
	key := d.mcpKey(true)
	if key == nil {
		return ""
	}
	return card + "." + hex.EncodeToString(mcpSecret(key, card, agent))
}

// mcpCheck is the card a token and agent name belong to, while that card is live.
func (d *Daemon) mcpCheck(token, agent string) (string, bool) {
	i := strings.LastIndexByte(token, '.')
	key := d.mcpKey(false)
	if i <= 0 || key == nil || strings.TrimSpace(agent) == "" {
		return "", false
	}
	card := token[:i]
	got, err := hex.DecodeString(token[i+1:])
	if err != nil || subtle.ConstantTimeCompare(got, mcpSecret(key, card, agent)) != 1 {
		return "", false
	}
	if !d.CardLive(card) {
		return "", false
	}
	return card, true
}

// mcpHTTPFor leaves outside code on stdio: a token for this room's /mcp is the room's to hand out, not a fork's.
func (d *Daemon) mcpHTTPFor(h *store.Harness, outside bool) bool {
	if d.ControlMCP == nil || outside || !shared.IsClaude(h) || d.mcpURL() == "" {
		return false
	}
	if v, _ := d.st.Setting(api.SettingMCPHTTP); strings.TrimSpace(v) != "on" {
		return false
	}
	return d.mcpKey(true) != nil
}

// mcpURL is this room's /mcp on loopback, "" until the agent listener is bound.
func (d *Daemon) mcpURL() string {
	b := d.HubRemoteBase()
	if b == "" {
		return ""
	}
	return strings.TrimSuffix(b, "git/") + "mcp"
}

// serveMCP is /mcp: the token and agent name prove the card, and the control server gets that card on its context.
func (d *Daemon) serveMCP(w http.ResponseWriter, r *http.Request) {
	if d.ControlMCP == nil {
		http.NotFound(w, r)
		return
	}
	agent := strings.TrimSpace(r.Header.Get(ctl.AgentHeader))
	card, ok := d.mcpCheck(strings.TrimSpace(r.Header.Get(MCPTokenHeader)), agent)
	if !ok {
		http.Error(w, "atrium-control over HTTP needs this card's own token and name, from the environment it was "+
			"launched with", http.StatusUnauthorized)
		return
	}
	c := MCPCard{Agent: agent, Task: card, Room: strings.TrimSpace(d.opts.Room)}
	if t, err := d.st.Get(card); err == nil && t != nil {
		c.Cwd, c.Chat = t.Worktree, small.HasTag(t.Tags, ChatTag)
	}
	d.ControlMCP.ServeHTTP(w, r.WithContext(WithMCPCard(r.Context(), c)))
}

// mcpHTTPArgs rewrites inline, so no file is written and the runner's own config is left as it is.
func mcpHTTPArgs(args []string, roomURL string, readFile func(string) ([]byte, error)) []string {
	out := append([]string(nil), args...)
	for i := 0; i < len(out); i++ {
		if out[i] != "--mcp-config" {
			continue
		}
		for i+1 < len(out) && !strings.HasPrefix(out[i+1], "-") {
			i++
			raw := []byte(out[i])
			if !strings.HasPrefix(strings.TrimSpace(out[i]), "{") {
				b, err := readFile(out[i])
				if err != nil {
					continue
				}
				raw = b
			}
			if s, ok := httpControl(raw, roomURL); ok {
				out[i] = s
			}
		}
	}
	return out
}

// httpControl leaves any server it does not recognize as atrium's: it is the operator's.
func httpControl(raw []byte, roomURL string) (string, bool) {
	doc := map[string]json.RawMessage{}
	servers := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &doc) != nil || json.Unmarshal(doc["mcpServers"], &servers) != nil {
		return "", false
	}
	var cur struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if json.Unmarshal(servers["atrium-control"], &cur) != nil || (cur.Type != "" && cur.Type != "stdio") ||
		len(cur.Args) == 0 || !strings.HasPrefix(strings.ToLower(filepath.Base(filepath.FromSlash(cur.Command))), "atrium") {
		return "", false
	}
	headers := map[string]string{ctl.AgentHeader: "${ATRIUM_AGENT_NAME}", ctl.HTTPHeader: "http"}
	url := roomURL
	switch cur.Args[0] {
	case "control":
		headers[MCPTokenHeader] = "${" + MCPTokenEnv + "}"
	case "mcp-relay":
		url = "http://127.0.0.1:7778/_hub/mcp"
		for j := 1; j+1 < len(cur.Args); j++ {
			if cur.Args[j] == "--url" {
				url = cur.Args[j+1]
			}
		}
		headers["X-Atrium-Room"] = "${ATRIUM_ROOM}"
	default:
		return "", false
	}
	servers["atrium-control"], _ = json.Marshal(map[string]any{"type": "http", "url": url, "headers": headers})
	doc["mcpServers"], _ = json.Marshal(servers)
	b, err := json.Marshal(doc)
	if err != nil {
		return "", false
	}
	return string(b), true
}
