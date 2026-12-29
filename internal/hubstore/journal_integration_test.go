//go:build integration

package hubstore

import (
	"encoding/json"
	"testing"
	"time"
)

func jcard(id, status, extra string) Card {
	return Card{ID: id, Status: status, Payload: json.RawMessage(
		`{"title":"t-` + id + `","origin":"git@github.com:openziti/ziti.git"` + extra + `}`)}
}

// THE FIRST ANNOUNCEMENT ONLY SEEDS: a room's existing cards are not today's news, and only later changes are entries.
func TestJournalSeedsOnFirstAnnouncementThenRecordsChanges(t *testing.T) {
	s := open(t)
	if err := s.JournalObserve("r", []Card{jcard("a", "running", "")}); err != nil {
		t.Fatal(err)
	}
	if err := s.JournalObserve("r", []Card{jcard("a", "done", `,"recap":"shipped"`), jcard("b", "running", "")}); err != nil {
		t.Fatal(err)
	}
	if err := s.JournalObserve("r", []Card{jcard("a", "done", `,"recap":"shipped"`), jcard("b", "running", "")}); err != nil {
		t.Fatal(err)
	}
	es, err := s.JournalEntries(time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 || es[0].Kind != JournalFinished || es[0].Text != "shipped" || es[0].Org != "openziti" ||
		es[1].Kind != JournalMade {
		t.Fatalf("entries %+v", es)
	}
}

// AN ASK OPENED OR ANSWERED, AND AN ITEM FILED, ARE ENTRIES TOO.
func TestJournalNotesAsksAndItems(t *testing.T) {
	s := open(t)
	q := func(n string) Card { return jcard("a", "running", `,"seen":{"open_questions":`+n+`}`) }
	for _, c := range []Card{q(`[]`), q(`["1. x"]`), q(`[]`)} {
		if err := s.JournalObserve("r", []Card{c}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ItemFile(ItemNew{ID: "g-x", Dept: "g", Title: "an idea", FiledBy: "me"}); err != nil {
		t.Fatal(err)
	}
	es, _ := s.JournalEntries(time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	got := map[string]bool{}
	for _, e := range es {
		got[e.Kind] = true
	}
	if !got[JournalAsked] || !got[JournalAnswered] || !got[JournalItemNew] {
		t.Fatalf("entries %+v", es)
	}
}
