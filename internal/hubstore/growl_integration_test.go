//go:build integration

package hubstore

import (
	"errors"
	"testing"
	"time"
)

func growlFor(room, card, reason, since string) Growl {
	return Growl{ID: room + "|" + card + "|" + reason + "|" + since, CardID: card, Reason: reason,
		Title: card + " wants you"}
}

var cardReasons = []string{GrowlPermission, GrowlQuestion}

func liveIDs(t *testing.T, s *Store) map[string]string {
	t.Helper()
	rows, err := s.GrowlLive()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		out[r.ID] = r.State
	}
	return out
}

// THE IDENTITY IS THE KEY. The same waiting spell republished is one row, and a
// second spell on the same card replaces the first rather than stacking.
func TestGrowlSameIdentityIsOneRowAndANewSpellReplaces(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	if _, err := s.Announce(r.ID, []Card{{ID: "a", Payload: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	a1 := growlFor("sparta", "a", GrowlQuestion, "1")
	present := map[string]bool{"a": true}
	raised, changed, err := s.GrowlSync(r.ID, cardReasons, []Growl{a1}, present)
	if err != nil || len(raised) != 1 || !changed {
		t.Fatalf("a first growler: raised %v changed %v (%v)", raised, changed, err)
	}
	raised, changed, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a1}, present)
	if len(raised) != 0 || changed {
		t.Fatalf("the same identity again raised %v, changed %v", raised, changed)
	}
	a2 := growlFor("sparta", "a", GrowlQuestion, "2")
	raised, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a2}, present)
	if len(raised) != 1 || raised[0] != a2.ID {
		t.Fatalf("a second spell raised %v", raised)
	}
	live := liveIDs(t, s)
	if len(live) != 1 || live[a2.ID] != GrowlOpen {
		t.Fatalf("after a second spell the live set is %v, want only the new one", live)
	}
	old, _ := s.GrowlGet(a1.ID)
	if old.State != GrowlResolved || old.EndedAt == nil {
		t.Fatalf("the first spell is %q ended %v, want resolved", old.State, old.EndedAt)
	}
}

// A CARD MISSING FROM AN ANNOUNCEMENT IS NOT A REASON ENDED. A room offline, a
// restart or a shelf all take a card out and put it back.
func TestGrowlAbsentCardKeepsItsGrowler(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	if _, err := s.Announce(r.ID, []Card{{ID: "a", Payload: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	a := growlFor("sparta", "a", GrowlPermission, "1")
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a}, map[string]bool{"a": true})
	_, changed, _ := s.GrowlSync(r.ID, cardReasons, nil, map[string]bool{})
	if changed || liveIDs(t, s)[a.ID] != GrowlOpen {
		t.Fatalf("a card left out of an announcement lost its growler")
	}
	// Present with no reason is the reason ending.
	_, changed, _ = s.GrowlSync(r.ID, cardReasons, nil, map[string]bool{"a": true})
	if !changed || len(liveIDs(t, s)) != 0 {
		t.Fatalf("a card announced with no reason kept its growler")
	}
}

// A SYNC TOUCHES ONLY THE REASONS IT WAS GIVEN, so a card sync cannot end a
// halt, and a filled-in subject survives an announcement that does not know it.
func TestGrowlSyncKeepsOtherReasonsAndFilledSubjects(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	h := Growl{ID: "sparta|halt|1", Reason: GrowlHalt, Title: "sparta has halted"}
	if raised, _, err := s.GrowlRoom(r.ID, GrowlHalt, true, h); err != nil || !raised {
		t.Fatalf("a halt was not raised (%v)", err)
	}
	a := growlFor("sparta", "a", GrowlPermission, "1")
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a}, map[string]bool{"a": true})
	if ch, err := s.GrowlFill(a.ID, "perm-1", "rm -rf build"); err != nil || !ch {
		t.Fatalf("fill: %v %v", ch, err)
	}
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a}, map[string]bool{"a": true})
	got, _ := s.GrowlGet(a.ID)
	if got.Subject != "perm-1" || got.Body != "rm -rf build" {
		t.Fatalf("an announcement wiped the filled subject: %+v", got)
	}
	_, _, _ = s.GrowlSync(r.ID, cardReasons, nil, map[string]bool{})
	if liveIDs(t, s)[h.ID] != GrowlOpen {
		t.Fatalf("a card sync ended the room's halt")
	}
}

// ONE HALT PER ROOM AT A TIME. Still halted keeps the id, healthy ends it, and
// halting again is a new growler.
func TestGrowlHaltKeepsItsIDUntilHealthy(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	_, _, _ = s.GrowlRoom(r.ID, GrowlHalt, true, Growl{ID: "sparta|halt|1", Title: "halted", Body: "disk"})
	raised, changed, _ := s.GrowlRoom(r.ID, GrowlHalt, true, Growl{ID: "sparta|halt|2", Title: "halted", Body: "disk"})
	if raised || changed {
		t.Fatalf("a halt still going raised a second growler")
	}
	if live := liveIDs(t, s); len(live) != 1 || live["sparta|halt|1"] == "" {
		t.Fatalf("live %v, want the first halt", live)
	}
	_, changed, _ = s.GrowlRoom(r.ID, GrowlHalt, false, Growl{})
	if !changed || len(liveIDs(t, s)) != 0 {
		t.Fatalf("a healthy room kept its halt")
	}
	raised, _, _ = s.GrowlRoom(r.ID, GrowlHalt, true, Growl{ID: "sparta|halt|3", Title: "halted"})
	if !raised {
		t.Fatalf("halting again did not raise a new growler")
	}
}

// A STALE ACTION ANSWERS THE ROW. A click on an old screen says "already
// handled" rather than nothing, and an unknown id is not found.
func TestGrowlActOnAHandledGrowlerIsStale(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	a := growlFor("sparta", "a", GrowlQuestion, "1")
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a}, map[string]bool{"a": true})
	got, err := s.GrowlAct(a.ID, GrowlDismissed, time.Time{}, "board", "tab1")
	if err != nil || got.State != GrowlDismissed || got.ChangedVia != "board" || got.ChangedTab != "tab1" {
		t.Fatalf("dismiss: %+v (%v)", got, err)
	}
	got, err = s.GrowlAct(a.ID, GrowlDismissed, time.Time{}, "phone", "")
	if !errors.Is(err, ErrGrowlStale) || got.State != GrowlDismissed || got.ChangedVia != "board" {
		t.Fatalf("a second dismiss: %+v (%v), want stale with the first one's row", got, err)
	}
	if _, err := s.GrowlAct("nope", GrowlDismissed, time.Time{}, "board", ""); !errors.Is(err, ErrGrowlNotFound) {
		t.Fatalf("an unknown id answered %v", err)
	}
	// A dismissed growler stays dismissed while its reason stands.
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a}, map[string]bool{"a": true})
	if len(liveIDs(t, s)) != 0 {
		t.Fatalf("an announcement brought a dismissed growler back")
	}
}

// UNDISMISS BRINGS THE SAME GROWLER BACK, only while its reason stands. A
// reason that ended while dismissed makes it resolved, and undismiss is stale.
func TestGrowlUndismissOnlyWhileTheReasonStands(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	a := growlFor("sparta", "a", GrowlPermission, "1")
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a}, map[string]bool{"a": true})
	before, _ := s.GrowlGet(a.ID)
	_ = s.GrowlReminded(a.ID, 2)
	_, _ = s.GrowlAct(a.ID, GrowlDismissed, time.Time{}, "board", "")
	got, err := s.GrowlAct(a.ID, GrowlOpen, time.Time{}, "board", "")
	if err != nil || got.State != GrowlOpen || !got.RaisedAt.Equal(before.RaisedAt) || got.Reminders != 2 {
		t.Fatalf("undismiss: %+v (%v), want open with its raise and reminders kept", got, err)
	}
	if _, err := s.GrowlAct(a.ID, GrowlOpen, time.Time{}, "board", ""); !errors.Is(err, ErrGrowlStale) {
		t.Fatalf("undismissing an open growler answered %v", err)
	}
	_, _ = s.GrowlAct(a.ID, GrowlDismissed, time.Time{}, "board", "")
	_, _, _ = s.GrowlSync(r.ID, cardReasons, nil, map[string]bool{"a": true})
	got, err = s.GrowlAct(a.ID, GrowlOpen, time.Time{}, "board", "")
	if !errors.Is(err, ErrGrowlStale) || got.State != GrowlResolved {
		t.Fatalf("undismiss after the reason ended: %+v (%v), want stale and resolved", got, err)
	}
}

// A SNOOZE COMES BACK AS IF NEW, and does not survive its reason ending.
func TestGrowlSnoozeWakesAndEndsWithItsReason(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return base }

	a := growlFor("sparta", "a", GrowlQuestion, "1")
	b := growlFor("sparta", "b", GrowlQuestion, "1")
	both := map[string]bool{"a": true, "b": true}
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a, b}, both)
	_ = s.GrowlReminded(a.ID, 3)
	for _, g := range []Growl{a, b} {
		if _, err := s.GrowlAct(g.ID, GrowlSnoozed, base.Add(15*time.Minute), "board", ""); err != nil {
			t.Fatal(err)
		}
	}
	if woke, _ := s.GrowlWake(); len(woke) != 0 {
		t.Fatalf("woke %v before the snooze ended", woke)
	}
	// b's reason ends while it sleeps.
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a}, both)
	if got, _ := s.GrowlGet(b.ID); got.State != GrowlResolved {
		t.Fatalf("a snoozed growler whose reason ended is %q", got.State)
	}
	s.clock = func() time.Time { return base.Add(16 * time.Minute) }
	woke, _ := s.GrowlWake()
	if len(woke) != 1 || woke[0] != a.ID {
		t.Fatalf("woke %v, want only a", woke)
	}
	got, _ := s.GrowlGet(a.ID)
	if got.State != GrowlOpen || got.Until != nil || got.Reminders != 0 || !got.RaisedAt.Equal(s.now()) {
		t.Fatalf("a woken growler is %+v, want open, raised now, no reminders", got)
	}
}

// THE PRUNE TAKES WHAT NOBODY WILL LOOK AT AGAIN, and never a dismissal whose
// reason still stands, which would bring it back on the next announcement.
func TestGrowlPrune(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	base := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return base }

	if _, err := s.Announce(r.ID, []Card{{ID: "live", Status: "needs-input", Payload: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	ended := growlFor("sparta", "ended", GrowlQuestion, "1")
	dismissed := growlFor("sparta", "live", GrowlQuestion, "1")
	vanished := growlFor("sparta", "vanished", GrowlPermission, "1")
	all := map[string]bool{"ended": true, "live": true, "vanished": true}
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{ended, dismissed, vanished}, all)
	_, _ = s.GrowlAct(dismissed.ID, GrowlDismissed, time.Time{}, "board", "")
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{dismissed, vanished}, all)

	s.clock = func() time.Time { return base.Add(6 * 24 * time.Hour) }
	if n, _ := s.GrowlPrune(); n != 0 {
		t.Fatalf("pruned %d rows at six days", n)
	}
	s.clock = func() time.Time { return base.Add(8 * 24 * time.Hour) }
	if n, _ := s.GrowlPrune(); n != 2 {
		t.Fatalf("pruned %d rows at eight days, want the ended one and the vanished card", n)
	}
	if _, err := s.GrowlGet(dismissed.ID); err != nil {
		t.Fatalf("a dismissal whose card is still cached was pruned: %v", err)
	}
}

// A QUESTION WITH NO CARD is raised once under its own id, is left alone by a room's card sync, and ends when its
// reason does, which is not undone by a second raise.
func TestGrowlRaiseIsOnceUntouchedByCardSyncAndEndsByID(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	q := Growl{ID: "cr|cr_1", Reason: GrowlQuestion, Title: "a change request", Body: "into main", Subject: "cr_1"}
	if raised, err := s.GrowlRaise(r.ID, q); err != nil || !raised {
		t.Fatalf("first raise: %v %v", raised, err)
	}
	if raised, err := s.GrowlRaise(r.ID, q); err != nil || raised {
		t.Fatalf("a second raise of the same id: %v %v", raised, err)
	}
	// The room announces every card it has and wants nothing: a card growler would end here, this one is not a card's.
	if _, changed, err := s.GrowlSync(r.ID, cardReasons, nil, map[string]bool{"a": true}); err != nil || changed {
		t.Fatalf("a card sync touched it: changed %v (%v)", changed, err)
	}
	live, err := s.GrowlLive()
	if err != nil || len(live) != 1 || live[0].ID != q.ID || live[0].Reason != GrowlQuestion || live[0].CardID != "" ||
		live[0].Subject != "cr_1" || live[0].RoomName != "sparta" {
		t.Fatalf("live: %+v %v", live, err)
	}
	if changed, err := s.GrowlEnd(q.ID); err != nil || !changed {
		t.Fatalf("end: %v %v", changed, err)
	}
	if changed, err := s.GrowlEnd(q.ID); err != nil || changed {
		t.Fatalf("a second end: %v %v", changed, err)
	}
	if changed, err := s.GrowlEnd("cr|never"); err != nil || changed {
		t.Fatalf("an id never held: %v %v", changed, err)
	}
	if raised, _ := s.GrowlRaise(r.ID, q); raised {
		t.Fatal("an ended question was raised again")
	}
	if got, _ := s.GrowlLive(); len(got) != 0 {
		t.Fatalf("live after end: %+v", got)
	}
	// An action on an ended one is stale, the same as for any growler.
	if _, err := s.GrowlAct(q.ID, GrowlDismissed, time.Time{}, "board", ""); !errors.Is(err, ErrGrowlStale) {
		t.Fatalf("act on an ended question: %v", err)
	}
}

// AN ENDED ROW STAYS WHILE ITS CARD IS CACHED (2026-10-13). A question growler ended, its card kept the same question,
// and seven days on the prune deleted the row, so the next sync inserted the same identity as a new raise: a week-old
// question rang a minute after a hub start, whose first tick prunes. The row is what says that spell was already told.
func TestGrowlPruneKeepsAnEndedRowWhileItsCardIsCached(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	base := time.Date(2026, 10, 6, 9, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return base }
	if _, err := s.Announce(r.ID, []Card{{ID: "q", Status: "needs-input", Payload: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	q := growlFor("sparta", "q", GrowlQuestion, "1")
	present := map[string]bool{"q": true}
	if raised, _, err := s.GrowlSync(r.ID, cardReasons, []Growl{q}, present); err != nil || len(raised) != 1 {
		t.Fatalf("first raise: %v %v", raised, err)
	}
	// Its reason ends, and the card wants the same spell again: that is not a raise.
	_, _, _ = s.GrowlSync(r.ID, cardReasons, nil, present)
	if raised, _, _ := s.GrowlSync(r.ID, cardReasons, []Growl{q}, present); len(raised) != 0 {
		t.Fatalf("the same spell was raised again: %v", raised)
	}
	s.clock = func() time.Time { return base.Add(8 * 24 * time.Hour) }
	if n, err := s.GrowlPrune(); err != nil || n != 0 {
		t.Fatalf("pruned %d rows (%v) whose card is still cached", n, err)
	}
	if raised, _, _ := s.GrowlSync(r.ID, cardReasons, []Growl{q}, present); len(raised) != 0 {
		t.Fatalf("a week-old spell was raised as new after the prune: %v", raised)
	}
	if live := liveIDs(t, s); len(live) != 0 {
		t.Fatalf("a growler is live again: %v", live)
	}
}

// A GROWLER WHOSE CARD THE ROOM NO LONGER HOLDS IS NOT SHOWN (u-056). An archived card leaves the announcement, so its
// growler never ended and stood open: 1061 of them on the live hub. It is left out of the live set, not ended, so a
// card that comes back brings its growler with it. A reminder is the human's own and stays.
func TestGrowlLiveLeavesOutACardNoLongerCached(t *testing.T) {
	s := open(t)
	r := added(t, s, "sparta")
	card := []Card{{ID: "a", Status: "needs-input", Payload: []byte(`{}`)}}
	if _, err := s.Announce(r.ID, card); err != nil {
		t.Fatal(err)
	}
	a := growlFor("sparta", "a", GrowlQuestion, "1")
	_, _, _ = s.GrowlSync(r.ID, cardReasons, []Growl{a}, map[string]bool{"a": true})
	q := Growl{ID: "cr|cr_1", Reason: GrowlQuestion, Title: "a change request"}
	if _, err := s.GrowlRaise(r.ID, q); err != nil {
		t.Fatal(err)
	}
	rem := Growl{ID: "reminder|a|1", CardID: "a", Reason: GrowlReminder, Title: "a reminder"}
	if _, err := s.GrowlRaise(r.ID, rem); err != nil {
		t.Fatal(err)
	}
	if live := liveIDs(t, s); len(live) != 3 {
		t.Fatalf("live %v, want the card's, the change request's and the reminder", live)
	}
	if _, err := s.Announce(r.ID, []Card{}); err != nil {
		t.Fatal(err)
	}
	_, _, _ = s.GrowlSync(r.ID, cardReasons, nil, map[string]bool{})
	if live := liveIDs(t, s); len(live) != 2 || live[q.ID] != GrowlOpen || live[rem.ID] != GrowlOpen {
		t.Fatalf("live %v after the card was archived, want the change request and the reminder", live)
	}
	if got, _ := s.GrowlGet(a.ID); got.State != GrowlOpen || got.EndedAt != nil {
		t.Fatalf("the archived card's growler is %q ended %v, want open and not ended", got.State, got.EndedAt)
	}
	if _, err := s.Announce(r.ID, card); err != nil {
		t.Fatal(err)
	}
	if live := liveIDs(t, s); live[a.ID] != GrowlOpen {
		t.Fatalf("live %v, the card came back without its growler", live)
	}
}
