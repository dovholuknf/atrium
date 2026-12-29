package notify

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/link/conn"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// A growler that must be acknowledged: it cannot be dismissed or snoozed, no clock ends it, and it outlives its card.
// Only `ack` ends it. Any raiser asks for one by setting MustAck on its row. It is experimental: with the switch off
// the same row is an ordinary growler. Auto-park is the first to use it.

// flagMustAck is the board flag that switches it on, off unless set.
const flagMustAck = "mustack"

func (g *Growler) mustAckOn() bool {
	raw, err := g.st.Setting(boardflags.Setting)
	return err == nil && boardflags.Read(raw).Flags[flagMustAck]
}

// mustAck is whether a stored row has to be acknowledged right now.
func (g *Growler) mustAck(r GrowlRow) bool { return r.MustAck && g.mustAckOn() }

// needsAck is mustAck by id, for a row that is live.
func (g *Growler) needsAck(id string) bool {
	if !g.mustAckOn() {
		return false
	}
	live, err := g.st.Live()
	if err != nil {
		return false
	}
	for _, r := range live {
		if r.ID == id {
			return r.MustAck
		}
	}
	return false
}

// ackSwitched reports whether the switch moved since the last tick, so the open screens are told.
func (g *Growler) ackSwitched() bool {
	on := g.mustAckOn()
	g.mu.Lock()
	defer g.mu.Unlock()
	moved := on != g.ackOn
	g.ackOn = on
	return moved
}

// raiseAutoParks raises one growler for each card the room's idle clock parked. The id is the card and when it was
// parked, so the same park announced again, or by a hub that restarted, is the same row and says nothing.
func (g *Growler) raiseAutoParks(room string, cards []conn.CardState) (changed bool) {
	rs, ok := g.Raiser()
	if !ok {
		return false
	}
	for _, c := range cards {
		var p struct {
			Title      string `json:"title"`
			Alias      string `json:"alias"`
			ParkedAt   string `json:"parked_at"`
			ParkedIdle int64  `json:"parked_idle_seconds"`
		}
		if json.Unmarshal(c.Payload, &p) != nil || p.ParkedAt == "" || p.ParkedIdle <= 0 {
			continue
		}
		id := growlID(room, c.ID+"|"+ReasonAutoPark+"|"+p.ParkedAt)
		g.mu.Lock()
		said := g.parkSaid[id]
		g.mu.Unlock()
		if said {
			continue
		}
		name := strings.TrimSpace(p.Alias)
		if name == "" {
			name = strings.TrimSpace(p.Title)
		}
		if name == "" {
			name = c.ID
		}
		idle := idleWords(time.Duration(p.ParkedIdle) * time.Second)
		raised, err := rs.Raise(room, GrowlRow{ID: id, CardID: c.ID, Reason: ReasonAutoPark, MustAck: true,
			Title: name + " was parked after " + idle + " idle",
			Body:  "Its session is stopped and its conversation is kept. Resume the card to carry on."})
		if err != nil {
			log.Printf("[hub] growlers could not raise %s: %v", id, err)
			continue
		}
		g.mu.Lock()
		g.parkSaid[id] = true
		g.mu.Unlock()
		if !raised {
			continue
		}
		changed = true
		if g.phone != nil {
			g.phone(Notice{Name: name, Reason: ReasonAutoPark, Card: wire.TagFor(room, c.ID), Room: room, Idle: idle})
		}
	}
	return changed
}

// idleWords is a length of idleness to the day, or to the hour under two days.
func idleWords(d time.Duration) string {
	n, unit := int(d/(24*time.Hour)), "days"
	if n < 2 {
		n, unit = int(d/time.Hour), "hours"
	}
	if n == 1 {
		unit = strings.TrimSuffix(unit, "s")
	}
	return fmt.Sprintf("%d %s", n, unit)
}
