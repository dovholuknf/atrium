package link

import (
	"sort"
	"time"

	"github.com/dovholuknf/atrium/internal/capability"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// CapabilityMatch is one room and how it measures against a need.
type CapabilityMatch struct {
	Room    string            `json:"room"`
	Online  bool              `json:"online"`
	OK      bool              `json:"ok"`
	Stale   bool              `json:"stale,omitempty"`
	Results map[string]string `json:"results"`
}

type capCell struct {
	Cap     string `json:"cap"`
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
	Reason  string `json:"reason,omitempty"`
	At      string `json:"at,omitempty"`
}

// CapabilityWhich is the rooms that can do everything in need. A room is OK only when it is online and each need passed
// no longer ago than fresh. A room whose passes are all there but older is a candidate with Stale set, and an offline
// room is never OK. Optional changes how a failure is shown, never whether a need was met.
func CapabilityWhich(v CapabilityView, need []string, fresh time.Duration, now time.Time) []CapabilityMatch {
	got := map[string]map[string]capCell{}
	for _, r := range v.Results {
		k := wire.KeyOf(r.Room)
		if got[k] == nil {
			got[k] = map[string]capCell{}
		}
		got[k][r.Cap] = capCell{Cap: r.Cap, State: r.State, Version: r.Version, Reason: r.Reason, At: r.At}
	}
	var out []CapabilityMatch
	for _, rm := range v.Rooms {
		m := CapabilityMatch{Room: rm.Name, Online: rm.Online, Results: map[string]string{}}
		all, stale := true, false
		for _, n := range need {
			c, ok := got[wire.KeyOf(rm.Name)][n]
			if !ok {
				c, ok = hardwareCell(n, rm.Hardware)
			}
			switch {
			case !ok:
				m.Results[n] = "unknown"
				all = false
			case c.State != "pass":
				m.Results[n] = c.State
				all = false
			default:
				at, _ := time.Parse(time.RFC3339, c.At)
				if now.Sub(at) > fresh {
					m.Results[n] = "pass, stale"
					stale = true
				} else {
					m.Results[n] = "pass"
				}
			}
		}
		if all {
			m.OK, m.Stale = rm.Online && !stale, stale
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].OK && !out[j].OK })
	return out
}

// hardwareCell judges a need like gpu:cuda or vram>=12g from the room's hardware, false for any other need.
func hardwareCell(n string, h *capability.Hardware) (capCell, bool) {
	if h == nil {
		return capCell{}, false
	}
	handled, ok, why := capability.HardwareNeed(n, *h)
	if !handled {
		return capCell{}, false
	}
	if ok {
		return capCell{Cap: n, State: "pass", At: h.At}, true
	}
	return capCell{Cap: n, State: "fail", Reason: why, At: h.At}, true
}
