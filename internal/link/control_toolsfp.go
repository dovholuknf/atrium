package link

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"

	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolsFingerprint hashes the tools every class is served, read back through an in-memory client so it is exactly
// what `tools/list` answers. "" when a list cannot be read.
func toolsFingerprint(servers map[ctl.Class]*mcp.Server) string {
	classes := make([]int, 0, len(servers))
	for c := range servers {
		classes = append(classes, int(c))
	}
	sort.Ints(classes)
	h := sha256.New()
	ctx := context.Background()
	for _, c := range classes {
		st, ct := mcp.NewInMemoryTransports()
		ss, err := servers[ctl.Class(c)].Connect(ctx, st, nil)
		if err != nil {
			return ""
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "fingerprint"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			_ = ss.Close()
			return ""
		}
		var tools []*mcp.Tool
		for t, err := range cs.Tools(ctx, nil) {
			if err != nil {
				_ = cs.Close()
				return ""
			}
			tools = append(tools, t)
		}
		_ = cs.Close()
		b, _ := json.Marshal(tools)
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// withToolsHeader stamps every control answer with the fingerprint. See ctl.ToolsHeader.
func withToolsHeader(fp string, next http.Handler) http.Handler {
	if fp == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(ctl.ToolsHeader, fp)
		next.ServeHTTP(w, r)
	})
}
