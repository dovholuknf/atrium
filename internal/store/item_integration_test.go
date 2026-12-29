//go:build integration

package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func newItem(id string) ItemRow {
	return ItemRow{ID: id, TaskID: "t1", Generation: 1, OwnerKind: ItemOwnerSession, Owner: "orch", CreatedBy: "orch"}
}

// A new item is running at revision 1 and owes the hub one push, keyed (item_id, revision, state).
func TestItemCreateMirrorsAndOwesTheHubOnePush(t *testing.T) {
	s := open(t)
	it, err := s.ItemCreate(newItem("it-1"))
	if err != nil || it.State != ItemRunning || it.Revision != 1 {
		t.Fatalf("create: %+v %v", it, err)
	}
	owed, _ := s.ItemsOwed(10)
	if len(owed) != 1 || owed[0].ID != "it-1" || owed[0].Revision != 1 || owed[0].State != ItemRunning {
		t.Fatalf("owed: %+v", owed)
	}
	// creating the same id again is the same item, not a second push
	if _, err := s.ItemCreate(newItem("it-1")); err != nil {
		t.Fatal(err)
	}
	if owed, _ := s.ItemsOwed(10); len(owed) != 1 {
		t.Fatalf("a second create owes %d pushes", len(owed))
	}
}

// Every change is a new revision, and a change that changes nothing is not one.
func TestItemTransitionBumpsTheRevisionOnlyOnAChange(t *testing.T) {
	s := open(t)
	if _, err := s.ItemCreate(newItem("it-1")); err != nil {
		t.Fatal(err)
	}
	it, changed, err := s.ItemTransition("it-1", ItemBlocked, "need a key")
	if err != nil || !changed || it.Revision != 2 || it.State != ItemBlocked || it.Note != "need a key" {
		t.Fatalf("blocked: %+v %v %v", it, changed, err)
	}
	again, changed, err := s.ItemTransition("it-1", ItemBlocked, "need a key")
	if err != nil || changed || again.Revision != 2 {
		t.Fatalf("same again: %+v %v %v", again, changed, err)
	}
	it, changed, _ = s.ItemTransition("it-1", ItemRunning, "")
	if !changed || it.Revision != 3 {
		t.Fatalf("running: %+v", it)
	}
	if owed, _ := s.ItemsOwed(10); len(owed) != 3 {
		t.Fatalf("owed %d pushes, want 3 (one per revision)", len(owed))
	}
	if _, _, err := s.ItemTransition("it-9", ItemRunning, ""); err != ErrNoItem {
		t.Fatalf("missing: %v", err)
	}
	if _, _, err := s.ItemTransition("it-1", "delivered", ""); err == nil {
		t.Fatal("a state that is not one was taken")
	}
}

// The outbox holds while the hub is down, across a restart, and a row leaves only when the hub took it.
func TestItemOutboxSurvivesARestartAndDrainsRowByRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "atrium.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ItemCreate(newItem("it-1")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ItemTransition("it-1", ItemBlocked, "stuck"); err != nil {
		t.Fatal(err)
	}
	if err := s.ItemPushFailed("it-1", 1, ItemRunning, "the hub is not answering"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	owed, _ := s.ItemsOwed(10)
	if len(owed) != 2 || owed[0].Revision != 1 || owed[1].Revision != 2 || owed[0].Attempts != 1 {
		t.Fatalf("after a restart: %+v", owed)
	}
	if err := s.ItemPushed("it-1", 1, ItemRunning); err != nil {
		t.Fatal(err)
	}
	owed, _ = s.ItemsOwed(10)
	if len(owed) != 1 || owed[0].Revision != 2 {
		t.Fatalf("after one push: %+v", owed)
	}
	// a replayed ack is not an error
	if err := s.ItemPushed("it-1", 1, ItemRunning); err != nil {
		t.Fatal(err)
	}
}

// The unblock is waiting until the worker's turn starts from it: delivery alone marks it seen, and neither touches the
// state.
func TestItemUnblockIsAwaitedNotApplied(t *testing.T) {
	s := open(t)
	if _, err := s.ItemCreate(newItem("it-1")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ItemTransition("it-1", ItemBlocked, "stuck"); err != nil {
		t.Fatal(err)
	}
	if err := s.ItemAwaitUnblock("it-1", "msg-1", "the answer"); err != nil {
		t.Fatal(err)
	}
	it, _ := s.ItemGet("it-1")
	if it.State != ItemBlocked || it.UnblockMsg != "msg-1" || it.UnblockDelivered {
		t.Fatalf("awaiting: %+v", it)
	}
	if id, err := s.ItemUnblockDelivered("other-msg"); err != nil || id != "" {
		t.Fatalf("another message: %q %v", id, err)
	}
	if id, err := s.ItemUnblockDelivered("msg-1"); err != nil || id != "it-1" {
		t.Fatalf("the unblock: %q %v", id, err)
	}
	it, _ = s.ItemGet("it-1")
	if it.State != ItemBlocked || !it.UnblockDelivered {
		t.Fatalf("delivered but not running: %+v", it)
	}
	// running clears the wait
	it, _, _ = s.ItemTransition("it-1", ItemRunning, "")
	if it.UnblockMsg != "" || it.UnblockDelivered {
		t.Fatalf("running kept the wait: %+v", it)
	}
}

func TestItemOfTaskIsTheLatest(t *testing.T) {
	s := open(t)
	if got, _ := s.ItemOfTask("t1"); got != nil {
		t.Fatalf("an item from nowhere: %+v", got)
	}
	if _, err := s.ItemCreate(newItem("it-1")); err != nil {
		t.Fatal(err)
	}
	got, err := s.ItemOfTask("t1")
	if err != nil || got == nil || got.ID != "it-1" {
		t.Fatalf("of task: %+v %v", got, err)
	}
}

func TestItemStuckMigrationIsLast(t *testing.T) {
	if last := migrations[len(migrations)-1].name; last != "0130_page_verdict" {
		t.Fatalf("the last migration is %q", last)
	}
}

// The stuck marks are once per revision, and a new revision clears them.
func TestItemStuckMarksAreOncePerRevision(t *testing.T) {
	s := open(t)
	it, _ := s.ItemCreate(newItem("it-1"))
	if first, _ := s.ItemStuck(it.ID, it.Revision, "owner-silent"); first {
		t.Fatal("a running item was alerted for")
	}
	blocked, _, _ := s.ItemTransition(it.ID, ItemBlocked, "")
	if first, _ := s.ItemStuck(it.ID, blocked.Revision, "owner-silent"); !first {
		t.Fatal("the first alert was not recorded")
	}
	if first, _ := s.ItemStuck(it.ID, blocked.Revision, "owner-gone"); first {
		t.Fatal("alerted twice for one stall")
	}
	if first, _ := s.ItemMissed(it.ID, blocked.Revision, true); !first {
		t.Fatal("the first hand back was not recorded")
	}
	if first, _ := s.ItemMissed(it.ID, blocked.Revision, true); first {
		t.Fatal("handed back twice")
	}
	if first, _ := s.ItemMissed(it.ID, blocked.Revision, false); !first {
		t.Fatal("the owner side is its own")
	}
	if left, _ := s.ItemsBlocked(); len(left) != 0 {
		t.Fatalf("an alerted item is still read: %d", len(left))
	}
	again, _, _ := s.ItemTransition(it.ID, ItemRunning, "")
	blockedAgain, _, _ := s.ItemTransition(again.ID, ItemBlocked, "")
	if blockedAgain.StuckAlerted != "" || blockedAgain.MissedWorker {
		t.Fatalf("a new stall kept the old marks: %+v", blockedAgain)
	}
}

// A finishing push carries the done text, which the hub files on the backlog item. No other push does.
func TestAFinishingTransitionCarriesItsResultOnThePush(t *testing.T) {
	s := open(t)
	if _, err := s.ItemCreate(newItem("it-1")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ItemTransitionResult("it-1", ItemFinished, "abc1234", "done abc1234: the fix"); err != nil {
		t.Fatal(err)
	}
	owed, _ := s.ItemsOwed(10)
	if len(owed) != 2 || !strings.Contains(owed[0].Body, `"result":""`) ||
		!strings.Contains(owed[1].Body, `"result":"done abc1234: the fix"`) {
		t.Fatalf("owed: %+v", owed)
	}
}
