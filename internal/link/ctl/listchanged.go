package ctl

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
)

// HTTPHeader marks an HTTP registration of atrium-control. The stdio relay says tools/list_changed itself.
const HTTPHeader = "X-Atrium-Mcp"

const listChanged = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"

// ToolsChangedOnce exists because Claude Code lists tools once per session, and a session outlives a deploy.
func ToolsChangedOnce(next http.Handler) http.Handler {
	var mu sync.Mutex
	listed := map[string]bool{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := strings.TrimSpace(r.Header.Get(AgentHeader))
		if r.Method != http.MethodPost || who == "" || r.Header.Get(HTTPHeader) == "" {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var head struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &head)
		mu.Lock()
		tell := head.Method == "tools/call" && !listed[who]
		if head.Method == "tools/list" || tell {
			listed[who] = true
		}
		mu.Unlock()
		if tell {
			w = &prefixWriter{ResponseWriter: w}
		}
		next.ServeHTTP(w, r)
	})
}

// prefixWriter writes the notification ahead of an event stream's first byte. A JSON answer is passed as it is.
type prefixWriter struct {
	http.ResponseWriter
	done bool
}

func (p *prefixWriter) Write(b []byte) (int, error) {
	if !p.done {
		p.done = true
		if strings.HasPrefix(p.Header().Get("Content-Type"), "text/event-stream") {
			if _, err := io.WriteString(p.ResponseWriter, listChanged); err != nil {
				return 0, err
			}
		}
	}
	return p.ResponseWriter.Write(b)
}

func (p *prefixWriter) Flush() {
	if f, ok := p.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
