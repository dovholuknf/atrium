//go:build integration

package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

// `rooms away` marks a room, `--undo` takes the mark off, and a name the hub does not know is refused with the names it has.
func TestRoomsAwayMarksUndoesAndRefusesAnUnknownRoom(t *testing.T) {
	db := filepath.Join(t.TempDir(), "hub.db")
	st, err := hubstore.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.Add("sgg", hubstore.TransportDirect)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	marked := func() bool {
		s, err := hubstore.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		got, err := s.Get(r.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.ExpectedOfflineAt != nil
	}

	out, err := runRooms(t, "away", "sgg", "--note", "laptop shut", "--atrium-db", db)
	if err != nil || !strings.Contains(out, "sgg is away") || !marked() {
		t.Fatalf("away: %v %s marked=%v", err, out, marked())
	}
	s, _ := hubstore.Open(db)
	got, _ := s.Get(r.ID)
	_ = s.Close()
	if got.ExpectedOfflineBy == "" || got.ExpectedOfflineNote != "laptop shut" {
		t.Fatalf("who and why were not kept: %+v", got)
	}
	out, err = runRooms(t, "away", "sgg", "--undo", "--atrium-db", db)
	if err != nil || !strings.Contains(out, "no longer away") || marked() {
		t.Fatalf("undo: %v %s marked=%v", err, out, marked())
	}
	_, err = runRooms(t, "away", "nope", "--atrium-db", db)
	if err == nil || !strings.Contains(err.Error(), `no room called "nope"`) || !strings.Contains(err.Error(), "sgg") {
		t.Fatalf("unknown room: %v", err)
	}
}
