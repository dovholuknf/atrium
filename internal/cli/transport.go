package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/dovholuknf/atrium/internal/link"
	"github.com/dovholuknf/atrium/internal/link/conn"
	linktransport "github.com/dovholuknf/atrium/internal/link/transport"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// Choosing a transport, on both sides. Only this file knows there is more than one.

// zitiIdentity is the identity file, set by the hub command's --identity flag.
var zitiIdentity string

// transports is what `--transport` accepts, in the order they are worth using.
var transports = []string{"direct", "ziti", "zrok"}

// hubSide is everything a hub needs to start on one transport.
type hubSide struct {
	// kind is the transport, and path is what rooms are told about it.
	kind   string
	path   wire.Path
	listen func() (net.Listener, error)
	// enrol is nil for a transport that carries its own identity.
	enrol func(conn net.Conn, br *bufio.Reader) (string, error)
	auth  func(net.Conn) bool
	// joinString makes a paste-able line for one named room: the store's name and secret, with what the transport adds.
	joinString func(name, secret string) (string, error)
	// release is called on the way out. Only zrok has anything to release.
	release func()
	// says is the line describing where rooms dial in.
	says string
	// set, when not nil, is every path this side offers right now, asked again at each welcome and on a
	// timer. Direct has one: its addresses move with the machine. Nil means `path` alone.
	set func() []wire.Path
	// enabled, when not nil, says whether the side is bound now. A side that is not is left out of the paths and of
	// overlay(). service, when not nil, is the service the side is bound to now.
	enabled func() bool
	service func() string
	// detail, when not nil, is the side's line in the hub transports list.
	detail func() string
}

func (s *hubSide) on() bool { return s.enabled == nil || s.enabled() }

// openHub prepares one side of one transport. `spend` answers a join secret with its room. It is passed in because
// `internal/link` does not know the hub has a database.
func openHub(kind string, keys linktransport.Keys, linkAddr, advertise, service string,
	spend func(string) (string, error)) (*hubSide, error) {
	switch kind {
	case "", "direct":
		// The address a room dials, which also names the hub in its certificate. A wide --link with no --link-advertise
		// is refused.
		adv, err := advertiseFor(linkAddr, advertise)
		if err != nil {
			return nil, err
		}
		if err := keys.EnsureCA(linktransport.Hosts(adv)); err != nil {
			return nil, fmt.Errorf("could not set this hub up: %w", err)
		}
		d := linktransport.Direct{Addr: linkAddr, Keys: keys, Spend: spend}
		return &hubSide{
			kind: "direct", path: wire.Path{Transport: "direct", Addr: adv},
			listen: d.Listen,
			enrol:  d.ServeEnrolment,
			auth:   linktransport.DirectAuthenticated,
			joinString: func(name, secret string) (string, error) {
				return keys.MintToken(adv, name, secret)
			},
			release: func() {},
			says:    adv,
			set: func() []wire.Path {
				addrs := advertiseSet(linkAddr, advertise, interfaceIPs)
				out := make([]wire.Path, len(addrs))
				for i, a := range addrs {
					out[i] = wire.Path{Transport: "direct", Addr: a}
				}
				return out
			},
		}, nil

	case "ziti":
		z := &linktransport.Ziti{Identity: zitiIdentity, Service: service}
		d, err := overlayDirect(keys, spend)
		if err != nil {
			return nil, err
		}
		return &hubSide{
			kind: "ziti", path: wire.Path{Transport: "ziti", Service: service},
			listen: overlayListen(z.Listen, d, "ziti"),
			// The overlay only decides who may reach this service. The certificate names the room, so enrolment runs
			// inside it.
			enrol: d.ServeEnrolment,
			auth:  linktransport.OverlayAuthenticated,
			joinString: func(name, secret string) (string, error) {
				return keys.MintProvenOverlayToken("ziti", name, service, "", secret)
			},
			release: z.Close,
			says:    "the ziti service " + service,
		}, nil

	case "zrok":
		return newZrokHub(keys, spend, nil)
	}
	return nil, fmt.Errorf("no transport called %q. one of: %s",
		kind, strings.Join(transports, ", "))
}

// overlayDirect is the direct transport's certificate authority and enrolment, for a hub over an overlay. The hub
// certificate names no host, because a room checks the issuer and ignores the address.
func overlayDirect(keys linktransport.Keys, spend func(string) (string, error)) (linktransport.Direct, error) {
	if _, _, err := keys.CA(); err != nil {
		if err := keys.EnsureCA(nil); err != nil {
			return linktransport.Direct{}, fmt.Errorf("could not set this hub up: %w", err)
		}
	}
	return linktransport.Direct{Keys: keys, Spend: spend}, nil
}

// hubSet is a hub on every transport `--transport` named, at once. Join strings are minted for the first.
type hubSet struct {
	sides []*hubSide
}

// openHubs opens a side for each transport in a comma list, `direct,ziti`.
func openHubs(kinds string, keys linktransport.Keys, linkAddr, advertise, service string,
	spend func(string) (string, error)) (hubSet, error) {
	order, err := linktransport.ParseOrder(kinds)
	if err != nil {
		return hubSet{}, err
	}
	if len(order) == 0 {
		order = []string{"direct"}
	}
	var set hubSet
	for _, k := range order {
		side, err := openHub(k, keys, linkAddr, advertise, service, spend)
		if err != nil {
			set.release()
			return hubSet{}, err
		}
		set.sides = append(set.sides, side)
	}
	return set, nil
}

func (s hubSet) primary() *hubSide { return s.sides[0] }

func (s hubSet) release() {
	for _, side := range s.sides {
		side.release()
	}
}

// says names where rooms dial in, every transport.
func (s hubSet) says() string {
	var out []string
	for _, side := range s.sides {
		if side.on() {
			out = append(out, side.says)
		}
	}
	return strings.Join(out, ", and ")
}

// overlay says whether any side is an overlay, which is when a room may arrive
// on the old, certificate-less path.
func (s hubSet) overlay() bool {
	for _, side := range s.sides {
		if side.kind != "direct" && side.on() {
			return true
		}
	}
	return false
}

// auth is `Hub.Authenticated` for the whole set. An overlay's also asks a direct connection for its certificate, so it
// serves for both.
func (s hubSet) auth() func(net.Conn) bool {
	if len(s.sides) == 1 || !s.overlay() {
		return s.primary().auth
	}
	return linktransport.OverlayAuthenticated
}

// paths is what a welcome tells rooms: every side but zrok, in `order`, and never
// a credential. zrok's share reaching an authenticated room is a later job.
func (s hubSet) paths(order []string) []wire.Path {
	var out []wire.Path
	for _, side := range s.sides {
		if side.kind == "zrok" || !side.on() {
			continue
		}
		if side.set != nil {
			if ps := side.set(); len(ps) > 0 {
				out = append(out, ps...)
				continue
			}
		}
		p := side.path
		if side.service != nil {
			p.Service = side.service()
		}
		p.Share, p.Identity, p.From = "", "", ""
		out = append(out, p)
	}
	return linktransport.Arrange(out, order)
}

// hubOrder reads the hub's order from its store. One that no longer parses is the default, so a typo leaves no room
// without a list.
func hubOrder(read func() (string, error)) []string {
	v, err := read()
	if err != nil {
		return nil
	}
	order, err := linktransport.ParseOrder(v)
	if err != nil {
		return nil
	}
	return order
}

// overlayListen wraps an overlay's room-link listener, so it serves certificate rooms and, until the operator says
// otherwise, rooms on the old path. Never the board's listener: a browser has no client certificate.
func overlayListen(inner func() (net.Listener, error), d linktransport.Direct, transport string) func() (net.Listener, error) {
	return func() (net.Listener, error) {
		cfg, err := d.ServerTLS()
		if err != nil {
			return nil, err
		}
		ln, err := inner()
		if err != nil {
			return nil, err
		}
		return linktransport.MixedListener(ln, cfg, transport), nil
	}
}

// roomZitiListen binds the room link's ziti service with a fresh context per call, for the hub's transport switch.
func roomZitiListen(keys linktransport.Keys, spend func(string) (string, error)) func(service, identity string) (net.Listener, error) {
	return func(service, identity string) (net.Listener, error) {
		d, err := overlayDirect(keys, spend)
		if err != nil {
			return nil, err
		}
		z := &linktransport.Ziti{Identity: identity, Service: service}
		return overlayListen(z.Listen, d, "ziti")()
	}
}

// zrokHub is the hub's side of the room link over a private zrok share. The share outlives the hub, because its token
// is in every zrok join string. A new one is reserved only when the written one is gone.
type zrokHub struct {
	keys linktransport.Keys
	z    *linktransport.Zrok
	d    linktransport.Direct
}

func newZrokHub(keys linktransport.Keys, spend func(string) (string, error), api linktransport.ZrokAPI) (*hubSide, error) {
	d, err := overlayDirect(keys, spend)
	if err != nil {
		return nil, err
	}
	h := &zrokHub{keys: keys, z: &linktransport.Zrok{API: api}, d: d}
	return &hubSide{
		kind: "zrok", path: wire.Path{Transport: "zrok"},
		listen: h.listen,
		enrol:  d.ServeEnrolment,
		auth:   linktransport.OverlayAuthenticated,
		joinString: func(name, secret string) (string, error) {
			token := h.z.Reserved()
			if token == "" {
				return "", errors.New("this hub has not reserved its zrok share yet")
			}
			return keys.MintProvenOverlayToken("zrok", name, "", token, secret)
		},
		release: func() {},
		says:    "a private zrok share",
		detail:  h.detail,
	}, nil
}

// detail is the share's masked token and this machine's zrok env, for the hub transports list.
func (h *zrokHub) detail() string {
	token := h.z.Reserved()
	if token == "" {
		token, _ = readZrokShare(h.keys)
	}
	s := "no share reserved yet"
	if token != "" {
		s = "share " + wire.MaskShare(token)
	}
	if env := h.z.Env(); env != "" {
		s += ", env " + env
	}
	return s
}

func (h *zrokHub) listen() (net.Listener, error) {
	saved, _ := readZrokShare(h.keys)
	token, err := h.z.Share(saved)
	if err != nil {
		return nil, err
	}
	if token != saved {
		log.Printf("[hub] reserved a private zrok share. rooms joined over the old one need `rooms token`")
	}
	if err := writeZrokShare(h.keys, token); err != nil {
		log.Printf("[hub] could not write the share down for `rooms token`: %v", err)
	}
	return overlayListen(h.z.Listen, h.d, "zrok")()
}

// zrokBinder binds a zrok-first hub's share in a loop, so a deleted share is replaced by the next bind.
func zrokBinder(s *hubSide, h *conn.Hub, audit func(kind, detail string)) *link.CIBinder {
	attempt := 0
	return &link.CIBinder{
		Name: "room-zrok",
		Listen: func() (net.Listener, error) {
			attempt++
			ln, err := s.listen()
			if err != nil {
				log.Printf("[hub] not listening for rooms over zrok yet (attempt %d), trying again: %v", attempt, err)
				return nil, err
			}
			attempt = 0
			log.Printf("[hub] listening for rooms over zrok: %s", s.says)
			return ln, nil
		},
		Serve: func(ctx context.Context, ln net.Listener) error {
			err := h.ServeVia(ctx, ln, "zrok")
			if err != nil && ctx.Err() == nil {
				log.Printf("[hub] the room listener over zrok stopped, binding the share again: %v", err)
			}
			return err
		},
		State: func(up bool, err error) { h.SetListener("zrok", up, err) },
		Audit: audit,
	}
}

// retireZrokShare deletes the share this hub saved and forgets it, so the next hub start reserves a new one.
func retireZrokShare(keys linktransport.Keys, api linktransport.ZrokAPI) (string, error) {
	token, err := readZrokShare(keys)
	if err != nil {
		return "", err
	}
	if err := (&linktransport.Zrok{API: api}).Retire(token); err != nil {
		return "", fmt.Errorf("could not delete the share: %w", err)
	}
	clearZrokShare(keys)
	return token, nil
}

// zrokShareFile is where a hub over zrok writes the private share it reserved, for a restart and for `atrium rooms
// token`. 0600, beside the CA key.
func zrokShareFile(keys linktransport.Keys) string { return filepath.Join(keys.Dir, "zrok-share") }
func writeZrokShare(keys linktransport.Keys, token string) error {
	if err := os.MkdirAll(keys.Dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(zrokShareFile(keys), []byte(token), 0o600)
}

func clearZrokShare(keys linktransport.Keys) { _ = os.Remove(zrokShareFile(keys)) }

// readZrokShare is the share a running zrok hub wrote down, or an error saying
// there is none.
func readZrokShare(keys linktransport.Keys) (string, error) {
	raw, err := os.ReadFile(zrokShareFile(keys))
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return "", errors.New("no hub is running over zrok from " + keys.Dir +
			". a zrok join string carries the share the running hub reserved, so start the hub " +
			"with --transport zrok first")
	}
	return strings.TrimSpace(string(raw)), nil
}

// roomDialer is the room's half, chosen by the join string. A new-form join with a certificate dials an overlay inside
// TLS. An old-form join never wraps, since a stray room.crt may be another hub's.
func roomDialer(j linktransport.Join, keys linktransport.Keys, identity string) (wire.Dialer, error) {
	d, err := rawRoomDialer(j, keys, identity)
	if err != nil {
		return nil, err
	}
	if j.Transport != "direct" && j.Proven() && keys.HasRoomCert() {
		return linktransport.Proven{Dialer: d, Keys: keys}, nil
	}
	return d, nil
}

// rawRoomDialer is the transport with nothing wrapped round it. Enrolment dials
// this, because the pinned handshake it runs is not the room's own.
func rawRoomDialer(j linktransport.Join, keys linktransport.Keys, identity string) (wire.Dialer, error) {
	switch j.Transport {
	case "direct":
		return linktransport.Direct{Addr: j.Addr, Keys: keys, Pin: j.Pin}, nil
	case "ziti":
		if strings.TrimSpace(identity) == "" {
			return nil, fmt.Errorf(
				"this join string is for the ziti service %q, so this room needs an enrolled "+
					"identity. pass --identity <file>", j.Service)
		}
		return &linktransport.Ziti{Identity: identity, Service: j.Service}, nil
	case "zrok":
		return &linktransport.Zrok{Token: j.ShareToken}, nil
	}
	return nil, fmt.Errorf("no transport called %q", j.Transport)
}

// roomLadder is every transport this room can reach its hub on, best first, from the join, the hub's list and this
// room's own settings. `skipped` names what could not be a rung and why.
func roomLadder(keys linktransport.Keys, saved linktransport.Saved, tr linktransport.RoomTransports) (*conn.Ladder, []string, error) {
	rungs, skipped := roomRungs(keys, saved, tr, nil)
	if len(rungs) == 0 {
		return nil, skipped, fmt.Errorf("this room has no transport it can reach its hub on: %s",
			strings.Join(skipped, "; "))
	}
	return conn.NewLadder(rungs), skipped, nil
}

// roomRungs builds the rungs, reusing a dialer from `had` for a path that has not
// changed, so learning the hub's list does not open a second ziti session.
func roomRungs(keys linktransport.Keys, saved linktransport.Saved, tr linktransport.RoomTransports, had []conn.Rung) ([]conn.Rung, []string) {
	paths, skipped := linktransport.Candidates(saved, tr)
	var rungs []conn.Rung
	for _, p := range paths {
		if d := reuse(had, p); d != nil {
			rungs = append(rungs, conn.Rung{Path: p, Dial: d})
			continue
		}
		d, err := rungDialer(keys, saved, p)
		if err != nil {
			skipped = append(skipped, p.Transport+": "+err.Error())
			continue
		}
		rungs = append(rungs, conn.Rung{Path: p, Dial: d})
	}
	return rungs, skipped
}

func reuse(had []conn.Rung, p wire.Path) wire.Dialer {
	for _, r := range had {
		q := r.Path
		if q.Transport == p.Transport && strings.EqualFold(q.Addr, p.Addr) && q.Service == p.Service &&
			q.Share == p.Share && q.Identity == p.Identity {
			return r.Dial
		}
	}
	return nil
}

// rungDialer is one rung's dialer. An overlay rung runs inside the room's certificate when it is this hub's, or the hub
// would refuse the name. An old-form overlay join never wraps.
func rungDialer(keys linktransport.Keys, saved linktransport.Saved, p wire.Path) (wire.Dialer, error) {
	d, err := rawRoomDialer(linktransport.Join{
		Transport: p.Transport, Addr: p.Addr, Service: p.Service, ShareToken: p.Share,
	}, keys, p.Identity)
	if err != nil {
		return nil, err
	}
	if p.Transport != "direct" && (saved.Transport == "direct" || saved.Proven) && keys.HasRoomCert() {
		return linktransport.Proven{Dialer: d, Keys: keys}, nil
	}
	return d, nil
}

// climbing is a ladder for a one-off connection, from a command rather than the
// running room: every dial climbs from the top, since nothing has climbed yet.
type climbing struct{ l *conn.Ladder }

func (c climbing) Dial(ctx context.Context) (net.Conn, error) {
	return c.l.Climb(ctx, wire.DefaultTimings().DialWait)
}

func (c climbing) Describe() string { return c.l.Describe() }

func (c climbing) Close() { c.l.Close() }

func closeDialer(d wire.Dialer) {
	if c, ok := d.(interface{ Close() }); ok {
		c.Close()
	}
}

// ladderSays is the rungs in one line, best first, for the log and `room transports`.
func ladderSays(rungs []conn.Rung) string {
	out := make([]string, len(rungs))
	for i, r := range rungs {
		out[i] = r.Path.Transport + " " + r.Dial.Describe()
		if r.Path.From != "" {
			out[i] += " (" + r.Path.From + ")"
		}
	}
	return strings.Join(out, ", then ")
}

// learnHubPaths writes the hub's list down when it changed and rebuilds the ladder, so the next start knows the
// fallback. Best effort.
func learnHubPaths(keys linktransport.Keys, saved linktransport.Saved, l *conn.Ladder, ps []wire.Path) {
	tr, err := keys.Transports()
	if err != nil {
		log.Printf("[link] could not read %s: %v", keys.TransportsPath(), err)
		return
	}
	for i := range ps {
		ps[i].From = ""
	}
	if samePaths(tr.Hub, ps) {
		return
	}
	tr.Hub = ps
	if err := keys.SaveTransports(tr); err != nil {
		log.Printf("[link] could not write the hub's transports down: %v", err)
	}
	rungs, skipped := roomRungs(keys, saved, tr, l.Rungs())
	for _, s := range skipped {
		log.Printf("[link] not a way to the hub: %s", s)
	}
	if len(rungs) > 0 {
		l.Set(rungs)
		log.Printf("[link] the hub's transports changed. will try %s", ladderSays(rungs))
	}
}

// reloadRungs rebuilds the ladder from disk, so an address `atrium room hub` changed is tried without a restart.
func reloadRungs(keys linktransport.Keys, l *conn.Ladder) {
	saved, err := keys.Joined()
	if err != nil {
		log.Printf("[link] could not read this room's join: %v", err)
		return
	}
	tr, err := keys.Transports()
	if err != nil {
		log.Printf("[link] could not read %s: %v", keys.TransportsPath(), err)
		return
	}
	had := l.Rungs()
	rungs, _ := roomRungs(keys, saved, tr, had)
	if len(rungs) == 0 || ladderSays(rungs) == ladderSays(had) {
		return
	}
	l.Set(rungs)
	log.Printf("[link] this room's hub addresses changed on disk. will try %s", ladderSays(rungs))
}

func samePaths(a, b []wire.Path) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		x.From, y.From = "", ""
		if x != y {
			return false
		}
	}
	return true
}

func onSeed(service, identity string) link.TransportSeed {
	on := true
	return link.TransportSeed{On: &on, Service: service, Identity: identity}
}

// listenAtStart says whether the hub binds side i at start. A zrok --transport does not name is never bound, since
// binding one reserves a share on the account.
func listenAtStart(transport, kind string, i int) bool {
	if kind == "ziti" && i > 0 {
		return false
	}
	return kind != "zrok" || roomZrokSeed(transport).On != nil
}

// roomZrokSeed is what --transport says of the room link's zrok: on when it names zrok.
func roomZrokSeed(transport string) link.TransportSeed {
	order, _ := linktransport.ParseOrder(transport)
	for _, k := range order {
		if k == "zrok" {
			return onSeed("", "")
		}
	}
	return link.TransportSeed{}
}

// roomZitiSeed is what --transport says of the room link's ziti: on when it names ziti.
func roomZitiSeed(transport, service, identity string) link.TransportSeed {
	order, _ := linktransport.ParseOrder(transport)
	for _, k := range order {
		if k == "ziti" {
			return onSeed(service, identity)
		}
	}
	return link.TransportSeed{}
}

// boardZitiSeed is what --board-transport says of the board's ziti.
func boardZitiSeed(boardTransport, service string) link.TransportSeed {
	if strings.TrimSpace(boardTransport) == "ziti" {
		return onSeed(service, "")
	}
	return link.TransportSeed{}
}

// ciHookSeed is what --ci-hook-service says of the CI hook.
func ciHookSeed(service string) link.TransportSeed {
	if strings.TrimSpace(service) != "" {
		return onSeed(service, "")
	}
	return link.TransportSeed{}
}
