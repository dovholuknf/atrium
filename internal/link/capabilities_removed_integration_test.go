//go:build integration

package link

import (
	"testing"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

type fakeCapResults []hubstore.CapabilityRow

func (f fakeCapResults) CapabilityPut([]hubstore.CapabilityRow) error { return nil }

func (f fakeCapResults) CapabilityLatest() ([]hubstore.CapabilityRow, error) { return f, nil }

func TestCapabilitiesListsOnlyRoomsTheHubKnows(t *testing.T) {
	p := NewProxy(NewHub(Timings{}), nil, "", nil)
	p.SetInventory(&remembering{rooms: []Known{{Name: "Away"}}})
	p.SetCapabilities(fakeCapResults{{Room: "away", Cap: "go", State: "pass"}, {Room: "removed", Cap: "go", State: "pass"}})
	// a room removed while the hub runs is still in the watch's memory
	p.cap.rooms = map[string]*capRoom{"removed": {}}

	v, err := p.capabilityView()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Rooms) != 1 || v.Rooms[0].Name != "away" || v.Rooms[0].Online {
		t.Errorf("rooms: %+v", v.Rooms)
	}
	if len(v.Results) != 1 || v.Results[0].Room != "away" {
		t.Errorf("results: %+v", v.Results)
	}
}
