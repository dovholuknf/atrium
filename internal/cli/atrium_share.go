package cli

import (
	"fmt"
	"net"
	"strings"

	linktransport "github.com/dovholuknf/atrium/internal/link/transport"
	"github.com/openziti/zrok/v2/environment/env_core"
	zroksdk "github.com/openziti/zrok/v2/sdk/golang/sdk"
)

// Serving the hub's board onto a zrok share: the same handler on a second listener.

// boardShare is a zrok share the hub is answering its board on.
type boardShare struct {
	root  env_core.Root
	share *zroksdk.Share
	// Address is what the other end is given: an access command for a private
	// share, a frontend URL for a public one.
	Address string
	// Mode is "private" or "public", kept for the log line.
	Mode string
}

// openBoardShare creates a zrok share for the board and returns the listener to serve on. The caller calls release on
// the way out.
func openBoardShare(mode string) (*boardShare, net.Listener, error) {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		mode = "private"
	}
	if mode != "private" && mode != "public" {
		return nil, nil, fmt.Errorf("board share mode must be private or public, not %q", mode)
	}

	root, err := linktransport.LoadZrokRoot("")
	if err != nil {
		return nil, nil, fmt.Errorf("could not read this machine's zrok environment: %w", err)
	}
	if !root.IsEnabled() {
		return nil, nil, fmt.Errorf("this machine has no zrok environment yet. " +
			"run `atrium zrok enable` first")
	}

	req := &zroksdk.ShareRequest{
		// Proxy, because the board is HTTP. The link transport uses a tunnel for raw bytes.
		BackendMode: zroksdk.ProxyBackendMode,
		ShareMode:   zroksdk.ShareMode(mode),
		// A private share is closed: only this account, and accounts granted by name. A public one is the sign-in's.
		PermissionMode: closedIfPrivate(mode),
		// Nothing dials it. The `atrium-` prefix makes a leftover share identifiable on the account.
		Target: "atrium-hub-board",
	}
	if mode == "public" {
		// zrok v2 gives a public share a URL only through a name. One reserved per environment survives a restart.
		name := linktransport.ZrokEntryName(linktransport.Entry{ID: "hub-board-" + root.Environment().ZitiIdentity})
		if err := linktransport.ReserveZrokName(root, linktransport.ZrokPublicNamespace, name); err != nil {
			return nil, nil, err
		}
		req.NameSelections = []zroksdk.NameSelection{{NamespaceToken: linktransport.ZrokPublicNamespace, Name: name}}
	}

	shr, err := zroksdk.CreateShare(root, req)
	if err != nil {
		return nil, nil, fmt.Errorf("could not create a %s zrok share for the board: %w", mode, err)
	}
	ln, err := zroksdk.NewListener(shr.Token, root)
	if err != nil {
		// The share exists and nothing is answering it, so it goes rather than
		// lingering on the account as a dead entry to clean up by hand.
		_ = zroksdk.DeleteShare(root, shr)
		return nil, nil, fmt.Errorf("the share was created but nothing could answer it: %w", err)
	}

	bs := &boardShare{root: root, share: shr, Mode: mode}
	// The address as data. A public share carries its frontend URLs, a private
	// one has none and the token is what the other end runs.
	if len(shr.FrontendEndpoints) > 0 {
		bs.Address = shr.FrontendEndpoints[0]
	} else {
		bs.Address = "zrok access private " + shr.Token
	}
	return bs, ln, nil
}

// release deletes the share, or every restart would leave a dead one on the account.
func (b *boardShare) release() {
	if b == nil || b.share == nil || b.root == nil {
		return
	}
	_ = zroksdk.DeleteShare(b.root, b.share)
	b.share = nil
}

func closedIfPrivate(mode string) zroksdk.PermissionMode {
	if mode == "private" {
		return zroksdk.ClosedPermissionMode
	}
	return ""
}
