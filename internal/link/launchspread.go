package link

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

// spreadRoom is one room a launch could go to, with what the pick needs to know.
type spreadRoom struct {
	Name    string
	Host    string
	Running int // this room's workers plus launches in flight
	Cap     int
	Light   bool
	Idle    float64 // idle CPU percent, -1 when the room does not say
	Own     bool    // the launcher's own room
}

// pickSpread picks the least busy room that is under its cap, or "" when every one is full.
// Busy is the workers on the room's whole machine (rooms with one Host count together) over the room's cap. A light
// room is taken only when no other room is eligible.
func pickSpread(rooms []spreadRoom) (room, why string) {
	byHost := map[string]int{}
	for _, r := range rooms {
		if r.Host != "" {
			byHost[strings.ToLower(r.Host)] += r.Running
		}
	}
	load := func(r spreadRoom) int {
		if r.Host != "" {
			return byHost[strings.ToLower(r.Host)]
		}
		return r.Running
	}
	var ok []spreadRoom
	for _, r := range rooms {
		if r.Running < r.Cap {
			ok = append(ok, r)
		}
	}
	if len(ok) == 0 {
		return "", ""
	}
	ratio := func(r spreadRoom) float64 { return float64(load(r)) / float64(r.Cap) }
	sort.SliceStable(ok, func(i, j int) bool {
		a, b := ok[i], ok[j]
		if a.Light != b.Light {
			return !a.Light
		}
		if ra, rb := ratio(a), ratio(b); ra != rb {
			return ra < rb
		}
		if a.Idle != b.Idle {
			return a.Idle > b.Idle
		}
		if a.Own != b.Own {
			return a.Own
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	w := ok[0]
	why = fmt.Sprintf("placed on %s: %d of %d workers on its machine, the least busy of %d rooms", w.Name, load(w), w.Cap, len(ok))
	if w.Light {
		why = fmt.Sprintf("placed on %s: kept light, but every other room is full or away", w.Name)
	}
	return w.Name, why
}

// localRepoPath reports a repo that is a directory on one machine, not a host/owner/repo.
func localRepoPath(repo string) bool {
	r := strings.TrimSpace(repo)
	return strings.HasPrefix(r, "/") || strings.HasPrefix(r, `\`) || (len(r) >= 3 && r[1] == ':' && (r[2] == '/' || r[2] == '\\'))
}

// spreadRoomFor places an unnamed launch. It returns "" to leave the launch where it was: the
// launch names a directory on one machine, or the rooms could not be read.
func (c *controlMCP) spreadRoomFor(ctx context.Context, in launchInput, callerRoom string) (room, why string) {
	if c.hub == nil || strings.TrimSpace(in.Room) != "" || strings.TrimSpace(in.Cwd) != "" ||
		localRepoPath(in.Repo) {
		return "", ""
	}
	var light []string
	if c.spread != nil {
		light = c.spread()
	}
	rooms := c.hub.Rooms()
	if c.leaving != nil {
		rooms = c.leaving(rooms)
	}
	var needOK map[string]bool
	if len(in.Needs) > 0 {
		var v CapabilityView
		if c.Ask(ctx, "GET", "/_hub/capabilities", "", nil, &v) != nil {
			return "", ""
		}
		needOK = map[string]bool{}
		for _, m := range CapabilityWhich(v, in.Needs, launchNeedsFresh, time.Now()) {
			if m.OK {
				needOK[strings.ToLower(m.Room)] = true
			}
		}
	}
	var cands []spreadRoom
	for _, a := range rooms {
		if needOK != nil && !needOK[strings.ToLower(a.Name)] {
			continue
		}
		n, err := c.runningForCap(ctx, a.Name)
		if err != nil {
			continue
		}
		sr := spreadRoom{Name: a.Name, Host: a.Host, Running: n + c.pendingFor(a.Name), Cap: c.capOf(a.Name), Idle: -1,
			Own: wire.EqualFold(a.Name, callerRoom)}
		if a.IdleCPU != nil {
			sr.Idle = *a.IdleCPU
		}
		for _, l := range light {
			if wire.EqualFold(l, a.Name) {
				sr.Light = true
			}
		}
		cands = append(cands, sr)
	}
	return pickSpread(cands)
}

// spreadLight reads the rooms marked light off the launch caps.
func (p *Proxy) spreadLight() []string { return p.launchCaps().Light }
