package cli

import (
	"context"
	"log"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

// pathsEvery is how often a running hub recomputes the addresses it tells rooms about. Shorter than
// advertiseEvery, which only warns, because this one fixes the problem for every attached room.
const pathsEvery = 30 * time.Second

// advertiseSet is every direct address a room may dial this hub at, best first: the --link-advertise values, then this
// machine's own addresses when the hub is bound wide.
func advertiseSet(bind, advertise string, local func() ([]net.IP, error)) []string {
	var out []string
	seen := map[string]bool{}
	add := func(a string) {
		a = strings.TrimSpace(a)
		if a == "" || seen[strings.ToLower(a)] {
			return
		}
		seen[strings.ToLower(a)] = true
		out = append(out, a)
	}
	for _, a := range strings.Split(advertise, ",") {
		add(a)
	}
	host, port, err := net.SplitHostPort(bind)
	if err != nil || (host != "0.0.0.0" && host != "::") {
		if len(out) == 0 {
			if a, err := advertiseFor(bind, ""); err == nil {
				add(a)
			}
		}
		return out
	}
	ips, err := local()
	if err != nil {
		return out
	}
	var found []string
	for _, ip := range ips {
		if dialableInterface(ip) {
			found = append(found, net.JoinHostPort(ip.String(), port))
		}
	}
	sort.Strings(found)
	for _, a := range found {
		add(a)
	}
	return out
}

// tunnelNet is the carrier grade NAT range the ziti-edge-tunnel adapter lives in. An address there is a
// tunnel to somewhere else, not a way in on the LAN.
var tunnelNet = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// dialableInterface is whether an interface address is one a room could be told to dial: not loopback, not
// link local, not unspecified, not multicast and not a tunnel adapter.
func dialableInterface(ip net.IP) bool {
	switch {
	case ip == nil, ip.IsLoopback(), ip.IsUnspecified(), ip.IsMulticast(),
		ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		return false
	}
	return !tunnelNet.Contains(ip)
}

// watchPaths calls push when the hub's paths change. The first answer is not pushed: every welcome carries it.
func watchPaths(ctx context.Context, every time.Duration, paths func() []wire.Path, push func()) {
	last := paths()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now := paths()
			if samePaths(last, now) {
				continue
			}
			last = now
			log.Printf("[hub] the addresses rooms are told to dial changed. telling attached rooms")
			push()
		}
	}
}
