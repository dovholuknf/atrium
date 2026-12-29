package cli

import (
	"context"
	"log"
	"net"
	"time"
)

// advertiseEvery is how often a running hub looks again, since a DHCP lease can move the machine.
const advertiseEvery = 5 * time.Minute

// advertiseProblem says why `adv` does not name this machine, or "" when it does or that cannot be told. A warning
// only: the address may belong to a forwarder.
func advertiseProblem(adv string, local func() ([]net.IP, error), lookup func(string) ([]string, error)) string {
	host, _, err := net.SplitHostPort(adv)
	if err != nil || host == "" {
		return ""
	}
	mine, err := local()
	if err != nil {
		return ""
	}
	has := func(ip net.IP) bool {
		if ip.IsLoopback() {
			return true
		}
		for _, m := range mine {
			if m.Equal(ip) {
				return true
			}
		}
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		if has(ip) {
			return ""
		}
		return "it is an address, and it is not on any interface of this machine"
	}
	got, err := lookup(host)
	if err != nil {
		return "the name does not resolve: " + err.Error()
	}
	for _, g := range got {
		if ip := net.ParseIP(g); ip != nil && has(ip) {
			return ""
		}
	}
	return "the name resolves to " + joinOr(got, "nothing") + ", none of which is on an interface of this machine"
}

func joinOr(s []string, none string) string {
	if len(s) == 0 {
		return none
	}
	out := s[0]
	for _, x := range s[1:] {
		out += ", " + x
	}
	return out
}

func interfaceIPs() ([]net.IP, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []net.IP
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			out = append(out, n.IP)
		}
	}
	return out, nil
}

// watchAdvertise checks the advertised address now and every advertiseEvery, and logs only a change.
func watchAdvertise(ctx context.Context, adv string) {
	wrong := false
	check := func(first bool) {
		why := advertiseProblem(adv, interfaceIPs, net.LookupHost)
		switch {
		case why != "" && !wrong:
			log.Printf("[hub] WARNING: this hub tells rooms to dial %s and that is not this machine: %s. "+
				"a direct room joined with that address cannot attach. restart with the right --link-advertise, "+
				"then point each room at it with `atrium room hub <addr>`", adv, why)
		case why == "" && wrong:
			log.Printf("[hub] the advertised address %s is this machine again", adv)
		}
		wrong = why != ""
	}
	check(true)
	t := time.NewTicker(advertiseEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check(false)
		}
	}
}
