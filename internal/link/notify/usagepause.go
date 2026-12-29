package notify

import (
	"encoding/json"
	"log"
	"time"

	"github.com/dovholuknf/atrium/internal/link/conn"
)

// raiseUsagePauses raises one growler, about no card, for each account a room paused at its usage limit, and ends it
// when no card of the room says so any more. The id is when the pause began, so a repeat or a hub restart says nothing.
func (g *Growler) raiseUsagePauses(room string, cards []conn.CardState) (changed bool) {
	rs, ok := g.Raiser()
	if !ok {
		return false
	}
	now := map[string]string{}
	for _, c := range cards {
		var p struct {
			Hold *struct {
				Runner   string    `json:"runner"`
				Since    string    `json:"since"`
				Text     string    `json:"text"`
				ResetsAt time.Time `json:"resets_at"`
			} `json:"usage_hold"`
		}
		if json.Unmarshal(c.Payload, &p) != nil || p.Hold == nil || p.Hold.Since == "" ||
			(!p.Hold.ResetsAt.IsZero() && !g.now().Before(p.Hold.ResetsAt)) {
			continue
		}
		now[growlID(room, "usage|"+p.Hold.Runner+"|"+p.Hold.Since)] = p.Hold.Text
	}
	g.mu.Lock()
	var fresh, over []string
	for id := range now {
		if _, said := g.usageSaid[id]; !said {
			fresh = append(fresh, id)
		}
	}
	for id, r := range g.usageSaid {
		if _, still := now[id]; r == room && !still {
			over = append(over, id)
			delete(g.usageSaid, id)
		}
	}
	g.mu.Unlock()
	for _, id := range fresh {
		raised, err := rs.Raise(room, GrowlRow{ID: id, Reason: ReasonAutoPark, Title: "agents paused on " + room,
			Body: Clip(now[id]) + ". Working agents park at the end of their turn and resume when it clears."})
		if err != nil {
			log.Printf("[hub] growlers could not raise %s: %v", id, err)
			continue
		}
		g.mu.Lock()
		g.usageSaid[id] = room
		g.mu.Unlock()
		if !raised {
			continue
		}
		changed = true
		if g.phone != nil {
			g.phone(Notice{Name: room, Reason: ReasonUsage, Room: room})
		}
	}
	for _, id := range over {
		if ended, err := rs.End(id); err == nil && ended {
			changed = true
		}
	}
	return changed
}
