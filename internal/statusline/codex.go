package statusline

import (
	"bufio"
	"encoding/json"
	"io"
	"regexp"
	"time"
)

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;]*m")

type codexWindow struct {
	UsedPercent float64  `json:"used_percent"`
	ResetsAt    *float64 `json:"resets_at"`
}

// codexState is the part of codex's StatuslineState the bar shows. See `create-statusline`'s statusline.d.ts.
type codexState struct {
	Account struct {
		RateLimits []struct {
			LimitID   string       `json:"limit_id"`
			Primary   *codexWindow `json:"primary_limit"`
			Secondary *codexWindow `json:"secondary_limit"`
		} `json:"rate_limits"`
	} `json:"account"`
	App struct {
		CLIVersion string `json:"cli_version"`
	} `json:"app"`
	Thread struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Model struct {
			ID             string `json:"id"`
			DisplayName    string `json:"display_name"`
			ReasoningLevel string `json:"reasoning_level"`
		} `json:"model"`
		Workspace struct {
			Cwd string `json:"cwd"`
		} `json:"workspace"`
		Usage struct {
			Context struct {
				Size int64   `json:"context_window_size"`
				Used int64   `json:"used_tokens"`
				Pct  float64 `json:"used_percentage"`
			} `json:"context"`
		} `json:"usage"`
	} `json:"thread"`
}

// codexPayload is codex's statusline state as the JSON Claude Code would have piped in. The primary window is the
// five hour one and the secondary the weekly one, and the snapshot is codex's own limit when it has several.
func codexPayload(state []byte) []byte {
	var s codexState
	_ = json.Unmarshal(state, &s)
	lim := func(w *codexWindow) map[string]any {
		if w == nil {
			return nil
		}
		return map[string]any{"used_percentage": w.UsedPercent, "resets_at": w.ResetsAt}
	}
	rl := map[string]any{}
	for i, r := range s.Account.RateLimits {
		if i == 0 || r.LimitID == "codex" {
			rl = map[string]any{"five_hour": lim(r.Primary), "seven_day": lim(r.Secondary)}
		}
	}
	ctx := map[string]any{"total_input_tokens": s.Thread.Usage.Context.Used,
		"context_window_size": s.Thread.Usage.Context.Size}
	if c := s.Thread.Usage.Context; c.Size > 0 || c.Pct > 0 {
		ctx["used_percentage"] = c.Pct
	}
	out, _ := json.Marshal(map[string]any{
		"session_id": s.Thread.ID, "session_name": s.Thread.Name, "version": s.App.CLIVersion,
		"model":       map[string]any{"id": s.Thread.Model.ID, "display_name": s.Thread.Model.DisplayName},
		"effort":      map[string]any{"level": s.Thread.Model.ReasoningLevel},
		"workspace":   map[string]any{"current_dir": s.Thread.Workspace.Cwd},
		"rate_limits": rl, "context_window": ctx,
	})
	return out
}

// RenderCodex is the bar for the state codex hands a statusline provider, without colors since codex draws its own.
func RenderCodex(state []byte, home string, now time.Time, spawn func(url string, body []byte)) string {
	return ansiRe.ReplaceAllString(render(codexPayload(state), home, now, spawn, false), "")
}

const codexURI = "ui://atrium-statusline/footer"

// ServeCodex answers codex's newline-delimited MCP over stdio as a statusline provider until in ends. Codex reads a
// resource per redraw, the state is in its _meta, and the answer is the UI tree to draw.
func ServeCodex(in io.Reader, out io.Writer, home string, spawn func(url string, body []byte)) {
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 1<<24)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				URI  string `json:"uri"`
				Meta struct {
					State json.RawMessage `json:"com.openai/codex-statusline-state"`
				} `json:"_meta"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || len(req.ID) == 0 {
			continue
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			reply["result"] = map[string]any{"protocolVersion": "2025-06-18",
				"capabilities": map[string]any{"tools": map[string]any{}, "resources": map[string]any{}},
				"serverInfo":   map[string]any{"name": "atrium-statusline", "version": "1.0"}}
		case "ping":
			reply["result"] = map[string]any{}
		case "tools/list":
			reply["result"] = map[string]any{"tools": []any{map[string]any{
				"name": "statusline", "title": "Atrium statusline", "description": "Atrium's bar for the Codex footer.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				"_meta": map[string]any{"openai/ui": map[string]any{"entrypoints": []any{
					map[string]any{"type": "statusline", "resourceUri": codexURI}}}}}}}
		case "tools/call":
			reply["result"] = map[string]any{"content": []any{map[string]any{"type": "text", "text": "The statusline resource is " + codexURI + "."}}}
		case "resources/list":
			reply["result"] = map[string]any{"resources": []any{map[string]any{"name": "footer", "uri": codexURI, "mimeType": "application/json"}}}
		case "resources/templates/list":
			reply["result"] = map[string]any{"resourceTemplates": []any{}}
		case "resources/read":
			if req.Params.URI != codexURI {
				reply["error"] = map[string]any{"code": -32602, "message": "Unknown resource URI"}
				break
			}
			tree, _ := json.Marshal(map[string]any{"type": "text",
				"children": []string{RenderCodex(req.Params.Meta.State, home, time.Now(), spawn)}})
			reply["result"] = map[string]any{"contents": []any{map[string]any{"uri": codexURI, "mimeType": "application/json", "text": string(tree)}}}
		default:
			reply["error"] = map[string]any{"code": -32601, "message": "Method not found"}
		}
		_ = enc.Encode(reply)
	}
}
