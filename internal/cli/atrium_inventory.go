package cli

import (
	"time"

	"github.com/dovholuknf/atrium/internal/base/cardcolors"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link"
	"github.com/dovholuknf/atrium/internal/link/conn"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// Every room this hub knows about, whether or not it is answering: the durable record joined to the live connections.
type inventory struct {
	store *hubstore.Store
	hub   *conn.Hub
}

func (i inventory) Known() ([]link.Known, error) {
	rooms, err := i.store.Rooms()
	if err != nil {
		return nil, err
	}
	// Indexed by the same folded name the hub routes on, so a room typed with
	// different capitals in two places is still one room.
	live := map[string]wire.Attached{}
	for _, a := range i.hub.Rooms() {
		live[fold(a.Name)] = a
	}

	out := make([]link.Known, 0, len(rooms))
	for _, r := range rooms {
		k := link.Known{
			Name: r.Name, SelfName: r.SelfName, Transport: r.Transport,
			State: r.State, FirstSeen: r.FirstSeen, LastSeen: r.LastSeen,
			Version: r.Version, ClearedAt: r.ClearedAt,
			ExpectedOffline: r.ExpectedOfflineAt != nil, ExpectedOfflineNote: r.ExpectedOfflineNote,
			ExpectedOfflineBy: r.ExpectedOfflineBy, ExpectedOfflineAt: r.ExpectedOfflineAt,
			Draining: r.DrainingAt != nil, DrainingBy: r.DrainingBy, DrainingAt: r.DrainingAt,
		}
		if r.DrainingAt != nil {
			if n, err := i.store.CardCountLeft(r.ID); err == nil {
				k.CardsLeft = n
			}
		}
		if a, ok := live[fold(r.Name)]; ok {
			k.Attached = true
			since := a.Since
			k.Since = &since
			k.Via, k.Fallback, k.Starved = a.Via, a.Fallback, a.Starved
			k.RemoteAccess = a.RemoteAccess
			k.LoginNeeded = a.LoginNeeded
			k.DiskLow = a.DiskLow
			k.HostRunaway = a.HostRunaway
			k.Paths = conn.MergePaths(a.Paths, i.hub.Listeners())
			// A live connection is fresher than the record. The hub's own name for the room never changes this way.
			if a.Host != "" {
				k.SelfName, k.Host = a.Host, a.Host
			}
			if a.Version != "" {
				k.Version = a.Version
			}
		}
		// A remembered count is only for a room that is not attached.
		if !k.Attached {
			if t, ok := i.hub.RestartingSince(r.Name); ok {
				k.RestartingAt = &t
			}
			if n, err := i.store.CardCount(r.ID); err == nil {
				k.Cards = n
			}
			if ok, _, err := i.store.Outstanding(r.ID); err == nil {
				k.Waiting = ok
			}
		}
		out = append(out, k)
	}
	return out, nil
}

// MarkRoom puts a room on its way out, or takes the mark off. Nothing running stops.
func (i inventory) MarkRoom(name string, marked bool) error {
	r, err := i.store.ByName(name)
	if err != nil {
		return knownRooms(i.store, name, err)
	}
	return i.store.Mark(r.ID, marked)
}

// ExpectOffline marks a room as away, connected or not: the mark is put on before the machine is shut down, and it
// clears itself on the next attach.
func (i inventory) ExpectOffline(name string, on bool, note string) error {
	r, err := i.store.ByName(name)
	if err != nil {
		return knownRooms(i.store, name, err)
	}
	return i.store.SetExpectedOfflineBy(r.ID, on, note, "the board")
}

// DrainRoom puts a room into drain, or takes it out. Nothing on it stops.
func (i inventory) DrainRoom(name string, on bool) error {
	r, err := i.store.ByName(name)
	if err != nil {
		return knownRooms(i.store, name, err)
	}
	return i.store.SetDraining(r.ID, on, "the board")
}

// ForgetRoom drops a room's durable record, cached cards and secret. Not a ban. Force, because Remove insists on the
// mark and confirm steps.
func (i inventory) ForgetRoom(name string) error {
	r, err := i.store.ByName(name)
	if err != nil {
		return knownRooms(i.store, name, err)
	}
	i.hub.ForgetRestarting(name)
	return i.store.Force(r.ID, "forgotten from the board")
}

// Remembered is what a room last said it was holding. Only ask about a room that is not answering.
func (i inventory) Remembered(name string) ([]conn.CardState, error) {
	r, err := i.store.ByName(name)
	if err != nil {
		return nil, err
	}
	cards, err := i.store.Cards(r.ID)
	if err != nil {
		return nil, err
	}
	out := make([]conn.CardState, 0, len(cards))
	for _, c := range cards {
		out = append(out, conn.CardState{ID: c.ID, Status: c.Status, Payload: c.Payload})
	}
	return out, nil
}

// Holding names the rooms with cards remembered for them.
func (i inventory) Holding() ([]string, error) { return i.store.Holding() }

// HubSkin and SetHubSkin are the board skin the ALL view wears, which is the
// hub's own rather than a room's. See `internal/link` and `internal/hubstore`.
func (i inventory) HubSkin() (string, error)     { return i.store.HubSkin() }
func (i inventory) SetHubSkin(name string) error { return i.store.SetHubSkin(name) }

// HubCardColors and SetHubCardColors are the board's card colours, the hub's own like the skin.
func (i inventory) HubCardColors() (cardcolors.Colors, error)  { return i.store.HubCardColors() }
func (i inventory) SetHubCardColors(c cardcolors.Colors) error { return i.store.SetHubCardColors(c) }

// BoardAuto and SetBoardAuto are the board-wide auto-approve flag, enforced on the permission relay. See
// internal/link/autoapprove.go.
func (i inventory) BoardAuto() (bool, *time.Time, error) { return i.store.BoardAuto() }
func (i inventory) SetBoardAuto(on bool, until *time.Time) error {
	return i.store.SetBoardAuto(on, until)
}

// HubSetting and SetHubSetting are the hub's settings table by name, for the
// ones internal/link keeps itself, such as the input-lag switch.
func (i inventory) HubSetting(name string) (string, error) { return i.store.HubSetting(name) }
func (i inventory) SetHubSetting(name, value string) error { return i.store.SetHubSetting(name, value) }

// fold matches how a room name is compared everywhere else: ASCII only, so a
// name folds the same on every machine regardless of locale.
func fold(s string) string {
	out := []byte(s)
	for i, c := range out {
		if c >= 'A' && c <= 'Z' {
			out[i] = c + 32
		}
	}
	return string(out)
}
