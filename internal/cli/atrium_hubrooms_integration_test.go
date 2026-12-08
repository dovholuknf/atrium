//go:build integration

package cli

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

// A HALTED HUB STILL KNOWS ITS ROOMS. f-001: the store halted, and the heartbeat's re-check of every attached room
// read the halt as "this hub has no room called X", so every room was let go and none could come back. A room the
// hub knew before the halt stays attached and may reattach. One it never knew is still refused.
func TestAHaltedHubKeepsTheRoomsItKnew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	store, err := hubstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if _, err := store.Add("sparta", hubstore.TransportDirect); err != nil {
		t.Fatal(err)
	}
	rooms := newHubRooms(store)
	if err := rooms.attaching("sparta", "h", "v"); err != nil {
		t.Fatalf("a known room was refused on a healthy hub: %v", err)
	}
	if err := rooms.attaching("athens", "h", "v"); err == nil {
		t.Fatal("a room the hub never made attached")
	}

	// The database going away under a running hub. The next call halts the store.
	breakRoomTable(t, path)
	if _, err := store.Rooms(); err == nil {
		t.Fatal("a broken store still answered")
	}
	if halted, _ := store.Halted(); !halted {
		t.Fatal("the store did not halt")
	}

	// The heartbeat, and a room coming back, both ask this.
	if err := rooms.attaching("sparta", "h", "v"); err != nil {
		t.Fatalf("a room the hub knew was let go because the store halted: %v", err)
	}
	if err := rooms.attaching("athens", "h", "v"); err == nil {
		t.Fatal("a halted hub let in a room it never knew")
	}
}

// AN AWAY MARK SURVIVES THE HEARTBEAT and clears on the next attach. The heartbeat asks `attaching` again every few
// seconds, so a room marked away while still connected would lose the mark before it was ever shut down.
func TestAnAwayMarkClearsOnTheNextAttachAndNotOnAHeartbeat(t *testing.T) {
	store, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	r, err := store.Add("sgg", hubstore.TransportDirect)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetExpectedOffline(r.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	rooms := newHubRooms(store)
	told := 0
	rooms.changed = func() { told++ }

	if err := rooms.attaching("sgg", "h", "v"); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get(r.ID); got.ExpectedOfflineAt == nil {
		t.Fatal("a heartbeat cleared the away mark")
	}

	rooms.attached("sgg")
	if got, _ := store.Get(r.ID); got.ExpectedOfflineAt != nil {
		t.Fatal("the next attach left the room away")
	}
	if told != 1 {
		t.Fatalf("the boards were told %d times, want once", told)
	}
}

func breakRoomTable(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("ALTER TABLE room RENAME TO room_gone"); err != nil {
		t.Fatal(err)
	}
}

// A hub that lost its store gets each room's row back from the room proving itself, and then lets it attach.
func TestAReadoptedRoomAttachesToAWipedHub(t *testing.T) {
	store, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	rooms := newHubRooms(store)
	if err := rooms.attaching("sparta", "h", "v"); err == nil {
		t.Fatal("a wiped hub let in a room before it was readopted")
	}
	if err := rooms.readopt("sparta"); err != nil {
		t.Fatal(err)
	}
	if err := rooms.readopt("sparta"); err != nil {
		t.Fatalf("a second readopt: %v", err)
	}
	if err := rooms.attaching("sparta", "h", "v"); err != nil {
		t.Fatalf("a readopted room was refused: %v", err)
	}
	if ok, _ := store.Enrolled("sparta"); !ok {
		t.Fatal("a readopted room is not enrolled")
	}
}

// A room forced out keeps a certificate this hub signed, and readopt does not let it back.
func TestAForcedOutRoomIsNotReadopted(t *testing.T) {
	store, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	r, err := store.Add("sparta", hubstore.TransportDirect)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Force(r.ID, "test"); err != nil {
		t.Fatal(err)
	}
	rooms := newHubRooms(store)
	if err := rooms.readopt("sparta"); err == nil {
		t.Fatal("a forced-out room was readopted")
	}
	if err := rooms.attaching("sparta", "h", "v"); err == nil {
		t.Fatal("a forced-out room attached")
	}
}
