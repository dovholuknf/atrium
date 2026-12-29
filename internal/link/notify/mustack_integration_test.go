//go:build integration

package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/link/conn"
)

func parkedCard(id string, at time.Time, idle time.Duration) conn.CardState {
	b, _ := json.Marshal(map[string]any{"title": "worker " + id, "status": "paused",
		"parked_at": at.Format(time.RFC3339Nano), "parked_idle_seconds": int64(idle / time.Second)})
	return growlCard(id, string(b))
}

func ackFlag(t *testing.T, rig *growlRig, on bool) {
	t.Helper()
	raw, err := boardflags.Encode(map[string]bool{flagMustAck: on})
	if err != nil {
		t.Fatal(err)
	}
	if err := rig.st.SetSetting(boardflags.Setting, raw); err != nil {
		t.Fatal(err)
	}
}

// Every auto-park says so once, on the screens and to the phone, and a park by hand says nothing.
func TestAutoParkRaisesOnce(t *testing.T) {
	rig := newGrowlRig(t)
	at := rig.g.now()
	card := parkedCard("a", at, 14*24*time.Hour+time.Hour)
	rig.announce(t, card, parkedCard("byhand", at, 0))
	rig.announce(t, card)
	// A hub that restarted has forgotten what it said, and the store has not.
	rig.g.parkSaid = map[string]bool{}
	rig.announce(t, card)
	rows := rig.live(t)
	if len(rows) != 1 || rows[0].Title != "worker a was parked after 14 days idle" || rows[0].MustAck {
		t.Fatalf("the live set is %+v, want one ordinary growler for a", rows)
	}
	if len(rig.phoned) != 1 || rig.phoned[0].Idle != "14 days" || rig.phoned[0].Card != "sparta~a" {
		t.Fatalf("the phone heard %+v, want one notice", rig.phoned)
	}
	if _, code, err := rig.g.act(rows[0].ID, "dismiss", 0, "board", ""); code != http.StatusOK {
		t.Fatalf("with the switch off it could not be dismissed: %d %v", code, err)
	}
	// Parked again later is news again.
	rig.announce(t, parkedCard("a", at.Add(time.Hour), 14*24*time.Hour))
	if rows := rig.live(t); len(rows) != 1 || len(rig.phoned) != 2 {
		t.Fatalf("a second park raised %+v and phoned %d times", rows, len(rig.phoned))
	}
}

// With the switch on nothing but an acknowledgement ends one: not a dismissal, a snooze, a day or its card going.
func TestMustAckStaysUntilAcknowledged(t *testing.T) {
	rig := newGrowlRig(t)
	rig.st.SetClock(rig.g.now)
	t.Cleanup(func() { rig.st.SetClock(nil) })
	ackFlag(t, rig, true)
	rig.announce(t, parkedCard("a", rig.g.now(), 14*24*time.Hour))
	id := rig.live(t)[0].ID
	for _, do := range []string{"dismiss", "snooze", "acted", "undismiss"} {
		if _, code, _ := rig.g.act(id, do, 15, "phone", ""); code != http.StatusForbidden {
			t.Fatalf("%s answered %d, want 403", do, code)
		}
	}
	rig.announce(t)
	rig.advance(30 * 24 * time.Hour)
	rig.g.tick(context.Background())
	if err := rig.g.st.Prune(); err != nil {
		t.Fatal(err)
	}
	if rows := rig.live(t); len(rows) != 1 || !rows[0].MustAck {
		t.Fatalf("a month on, with its card gone, the live set is %+v", rows)
	}
	if row, code, err := rig.g.act(id, "ack", 0, "phone", ""); code != http.StatusOK || row.State != "acted" {
		t.Fatalf("ack answered %d %v with %+v", code, err, row)
	}
	if rows := rig.live(t); len(rows) != 0 {
		t.Fatalf("acknowledged, and still live: %+v", rows)
	}
}

// The switch going off makes an open one ordinary, told to the screens on the next tick, and a day old one ends.
func TestMustAckSwitchedOff(t *testing.T) {
	rig := newGrowlRig(t)
	rig.st.SetClock(rig.g.now)
	t.Cleanup(func() { rig.st.SetClock(nil) })
	ackFlag(t, rig, true)
	rig.g.tick(context.Background())
	rig.announce(t, parkedCard("a", rig.g.now(), 14*24*time.Hour))
	ackFlag(t, rig, false)
	rig.g.tick(context.Background())
	row := rig.lastEvent(t)["growls"].([]any)[0].(map[string]any)
	if row["must_ack"] != nil {
		t.Fatalf("the screens still hold %v", row)
	}
	rig.advance(growlNoticeKeep + time.Minute)
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 0 {
		t.Fatalf("a day on it is still live: %+v", rows)
	}
}

// A paused account says so once however many cards carry it, and the growler ends with the pause.
func TestUsagePauseRaisesOnceAndEnds(t *testing.T) {
	rig := newGrowlRig(t)
	held := func(id string) conn.CardState {
		b, _ := json.Marshal(map[string]any{"title": id, "status": "needs-input", "usage_hold": map[string]any{
			"runner": "claude", "since": rig.g.now().Format(time.RFC3339), "text": "claude weekly usage 92% >= limit 90%",
			"resets_at": rig.g.now().Add(time.Hour).Format(time.RFC3339)}})
		return growlCard(id, string(b))
	}
	a, b := held("a"), held("b")
	rig.announce(t, a, b)
	rig.announce(t, a, b)
	if rows := rig.live(t); len(rows) != 1 || rows[0].CardID != "" || rows[0].Title != "agents paused on sparta" {
		t.Fatalf("the live set is %+v, want one row about no card", rows)
	}
	if len(rig.phoned) != 1 || rig.phoned[0].Reason != ReasonUsage {
		t.Fatalf("the phone heard %+v, want one notice", rig.phoned)
	}
	rig.announce(t, growlCard("a", `{"title":"a","status":"needs-input"}`))
	if rows := rig.live(t); len(rows) != 0 {
		t.Fatalf("the pause ended and the live set is %+v", rows)
	}
}
