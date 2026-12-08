package link

import (
	"context"
	"fmt"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/forge"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// CIDoor is how `atrium ci` reaches the hub's forge (internal/cli/control_ci.go). It is read only and runs no forge
// CLI where it is called.
type CIDoor struct {
	// Ask puts a CI question to the hub and answers what its forge said.
	Ask func(ctx context.Context, req *mcp.CallToolRequest, in forge.HubCIAsk) (forge.HubCI, error)
}

// ciRepo splits `repo` into host, owner and name. Two parts is github.com.
func ciRepo(s string) (host, org, repo string, err error) {
	s = strings.Trim(strings.TrimSpace(s), "/")
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://"), ".git")
	parts := strings.Split(s, "/")
	switch len(parts) {
	case 2:
		return "github.com", parts[0], parts[1], nil
	case 3:
		return strings.ToLower(parts[0]), parts[1], parts[2], nil
	}
	return "", "", "", fmt.Errorf("say the repository as <owner>/<repo> or <host>/<owner>/<repo>, not %q", s)
}

// AskRepo is one CI question about `repo`, as `atrium ci` says it.
func (d CIDoor) AskRepo(ctx context.Context, req *mcp.CallToolRequest, repo string, a forge.HubCIAsk) (forge.HubCI, error) {
	host, org, name, err := ciRepo(repo)
	if err != nil {
		return forge.HubCI{}, err
	}
	a.Host, a.Org, a.Repo, a.Action = host, org, name, strings.TrimSpace(a.Action)
	return d.Ask(ctx, req, a)
}
