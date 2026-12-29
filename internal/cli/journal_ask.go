package cli

import (
	"context"
	"log"
	"sort"
	"time"

	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link"
)

// journalAskLoop raises one growler a day, from 07:30, asking whether to generate today's report. It is silent while the
// board's journal flag is off. The id names the day, so a restart after 07:30 never asks twice.
func journalAskLoop(ctx context.Context, store *hubstore.Store, g *link.Growler) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			journalAskOnce(store, g, now)
		}
	}
}

func journalAskOnce(store *hubstore.Store, g *link.Growler, now time.Time) {
	if now.Hour()*60+now.Minute() < 7*60+30 {
		return
	}
	raw, err := store.HubSetting(boardflags.Setting)
	if err != nil || !boardflags.Read(raw).Flags["journal"] {
		return
	}
	rs, ok := g.Raiser()
	rooms, rerr := store.Rooms()
	if !ok || rerr != nil || len(rooms) == 0 {
		return
	}
	names := make([]string, 0, len(rooms))
	for _, r := range rooms {
		names = append(names, r.Name)
	}
	sort.Strings(names)
	raised, err := rs.Raise(names[0], link.GrowlRow{ID: "ci|journal|" + now.Format("2006-01-02"), Reason: link.ReasonCI,
		Title: "Generate today's report?", Body: "Open the notifications tray and its journal tab."})
	if err != nil {
		log.Printf("[hub] the journal could not ask: %v", err)
		return
	}
	if raised {
		g.Publish()
	}
}
