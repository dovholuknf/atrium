package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/daemon/hublink"
)

const hubFlagsTTL = 20 * time.Second

// hubFlagCache is the hub's board flags as last read, so a session start does not wait on the link every time.
var hubFlagCache struct {
	mu   sync.Mutex
	at   time.Time
	flag map[string]bool
}

// boardFlags are the board's flags: the hub's when this room is linked to one, otherwise this room's own. A hub that
// does not answer leaves the last answer, and none read yet reads as every flag off.
func (d *Daemon) boardFlags() map[string]bool {
	ha, _ := d.Relay().(hublink.HubAsker)
	if ha == nil {
		raw, _ := d.st.Setting(boardflags.Setting)
		return boardflags.Read(raw).Flags
	}
	c := &hubFlagCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flag != nil && time.Since(c.at) < hubFlagsTTL {
		return c.flag
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := ha.Hub(ctx, "", http.MethodGet, "/v1/flags", nil)
	if err != nil || !res.OK {
		return c.flag
	}
	var v boardflags.View
	if json.Unmarshal(res.Data, &v) == nil && v.Flags != nil {
		c.flag, c.at = v.Flags, time.Now()
	}
	return c.flag
}

// reviewOn is whether the review switch is on, which decides whether a session is told to print review links.
func (d *Daemon) reviewOn() bool {
	return d.boardFlags()["walk"]
}
