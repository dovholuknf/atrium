package edge

import (
	"context"
	"net/http"
)

// Reach is which of the board's listeners a request came in on. The main listener is the empty Reach: its requests are
// told apart by their address, with LocalOperator.
//
// The listener's own handler sets it, never the request, so a caller cannot change it. The hub's git store uses it to
// refuse a zrok public share. See docs/fabric/hub-forge-design.md 3.4.
type Reach string

const (
	// ReachZrokPublic is a zrok public share: the internet behind the share's login.
	ReachZrokPublic Reach = "zrok-public"
	// ReachZrokPrivate is a zrok private share: only a peer holding the share token.
	ReachZrokPrivate Reach = "zrok-private"
	// ReachOverlay is an OpenZiti service: who may reach it is a policy on that network.
	ReachOverlay Reach = "overlay"
)

type reachKey struct{}

// MarkReach wraps the handler of a second listener, so ReachOf can tell its requests from the main one's.
func MarkReach(h http.Handler, r Reach) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		h.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), reachKey{}, r)))
	})
}

// ReachOf is the mark the listener put on a request, or "".
func ReachOf(r *http.Request) Reach {
	v, _ := r.Context().Value(reachKey{}).(Reach)
	return v
}
