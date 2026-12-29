//go:build integration

package store

import (
	"os"
	"testing"
)

func pinned(t *testing.T, s *Store, wire string) string {
	t.Helper()
	task, _, err := s.Register(Observed{WireName: wire, Worktree: "/w/" + wire, Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPinned(task.ID, true); err != nil {
		t.Fatal(err)
	}
	return task.ID
}

func order(t *testing.T, s *Store, ids ...string) []int {
	t.Helper()
	out := []int{}
	for _, id := range ids {
		got, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, got.PinOrder)
	}
	return out
}

// A new card starts at zero, which reads as a tie and not as a position.
func TestAPinnedCardStartsWithNoOrderOfItsOwn(t *testing.T) {
	t.Parallel()
	s := open(t)
	a := pinned(t, s, "first")
	b := pinned(t, s, "second")
	if got := order(t, s, a, b); got[0] != 0 || got[1] != 0 {
		t.Fatalf("new cards came with an order already: %v", got)
	}
}

func TestTheOrderWrittenIsTheOrderReadBack(t *testing.T) {
	t.Parallel()
	s := open(t)
	a := pinned(t, s, "alpha")
	b := pinned(t, s, "bravo")
	c := pinned(t, s, "charlie")

	if err := s.SetPinOrder([]string{c, a, b}); err != nil {
		t.Fatal(err)
	}
	// Read in the order they were written, so the positions should count up.
	if got := order(t, s, c, a, b); got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Fatalf("wrote c,a,b and read back %v", got)
	}

	// Dragging one row moves it and nothing else. Written as the whole list
	// again, because that is the only way the board ever says it.
	if err := s.SetPinOrder([]string{a, b, c}); err != nil {
		t.Fatal(err)
	}
	if got := order(t, s, a, b, c); got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Fatalf("reordering to a,b,c left %v", got)
	}
}

// An id that is not there does not sink the reorder: a card can be unpinned in another tab or deleted between the drag
// and the drop. The cards that are there still get their positions.
func TestAnUnknownIDDoesNotSinkTheReorder(t *testing.T) {
	t.Parallel()
	s := open(t)
	a := pinned(t, s, "here")
	b := pinned(t, s, "also-here")

	if err := s.SetPinOrder([]string{a, "01GONE", b}); err != nil {
		t.Fatalf("a stale id in the list refused the whole reorder: %v", err)
	}
	// The gone id still consumed its position, which is deliberate: the
	// numbers are compared and never counted, so a hole in them costs nothing
	// and closing it would mean the store deciding which ids are real.
	if got := order(t, s, a, b); got[0] != 0 || got[1] != 2 {
		t.Fatalf("wanted 0 and 2 around the missing row, got %v", got)
	}
}

// A card unpinned before the order lands keeps the rank it had. The order writes rank, which every view sorts by.
func TestAnUnpinnedCardKeepsItsRankWhenTheOrderLands(t *testing.T) {
	t.Parallel()
	s := open(t)
	a := pinned(t, s, "still-pinned")
	b := pinned(t, s, "unpinned-meanwhile")
	if err := s.SetPinned(b, false); err != nil {
		t.Fatal(err)
	}
	before, err := s.Get(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPinOrder([]string{b, a}); err != nil {
		t.Fatal(err)
	}
	gotA, _ := s.Get(a)
	gotB, err := s.Get(b)
	if err != nil {
		t.Fatal(err)
	}
	if gotA.Rank != 1 || gotA.PinOrder != 1 {
		t.Errorf("the pinned card took rank %v, order %d, wanted 1 and 1", gotA.Rank, gotA.PinOrder)
	}
	if gotB.Rank != before.Rank || gotB.PinOrder != before.PinOrder {
		t.Errorf("the unpinned card went from rank %v/%d to %v/%d", before.Rank, before.PinOrder, gotB.Rank, gotB.PinOrder)
	}
}

// Order and pinning are separate facts, and unpinning must not quietly erase
// where the card sat. Somebody who unpins by accident and pins straight back
// gets the row where it was rather than at the end of the bucket.
func TestUnpinningKeepsThePlace(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real sqlite database on disk")
	}
	t.Parallel()
	s := open(t)
	a := pinned(t, s, "one")
	b := pinned(t, s, "two")
	if err := s.SetPinOrder([]string{b, a}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPinned(a, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPinned(a, true); err != nil {
		t.Fatal(err)
	}
	if got := order(t, s, b, a); got[0] != 0 || got[1] != 1 {
		t.Fatalf("a round trip through unpinned lost the place: %v", got)
	}
}

// The column arrives on a database that already has cards in it, and every pinned card keeps its pin. Skipped unless
// ATRIUM_LIVE_COPY names a copy, as in `livecopy_check_integration_test.go`.
func TestPinOrderLandsOnALiveDatabase(t *testing.T) {
	t.Parallel()
	path := os.Getenv("ATRIUM_LIVE_COPY")
	if path == "" {
		t.Skip("set ATRIUM_LIVE_COPY to a COPY of a real atrium.db")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("0051 halted a real database: %v", err)
	}
	defer func() { _ = s.Close() }()

	tasks, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	pins := 0
	for _, task := range tasks {
		if task.Pinned {
			pins++
		}
		// Every card reads a position, and on a database nobody has dragged on
		// yet every one of them is zero. A non-zero here would mean the column
		// came up holding somebody else's data.
		if task.PinOrder != 0 {
			t.Errorf("%s came out of the migration already ordered at %d", task.ID, task.PinOrder)
		}
	}
	t.Logf("%d cards, %d of them pinned, all reading order 0", len(tasks), pins)
	if pins == 0 {
		t.Log("nothing pinned in this copy, so the pins-survive half proved nothing")
	}
}
