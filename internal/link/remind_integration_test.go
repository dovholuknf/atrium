//go:build integration

package link

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/store"
)

type remindRig struct {
	t    *testing.T
	path string
	st   *hubstore.Store
	now  time.Time
	h    *Reminders
	sent []string
	// answer is what the fake say path answers a wake with.
	answer string
}

type remindDeliverer struct{ x *remindRig }

func (d remindDeliverer) Resolve(context.Context, string) (CITarget, CIAnswer) {
	return CITarget{}, CIAnswer{}
}

func (d remindDeliverer) Send(_ context.Context, t CITarget, _, text, _ string, wake bool) CIAnswer {
	if d.x.answer == hubstore.CIPending {
		return CIAnswer{State: hubstore.CIPending}
	}
	d.x.sent = append(d.x.sent, t.Card+"|"+text)
	return CIAnswer{State: hubstore.CIDelivered}
}

func newRemindRig(t *testing.T) *remindRig {
	t.Helper()
	x := &remindRig{t: t, path: filepath.Join(t.TempDir(), "hub.db"), now: time.Now().UTC().Truncate(time.Second),
		answer: hubstore.CIDelivered}
	x.open()
	if _, err := x.st.Add("alpha", hubstore.TransportDirect); err != nil {
		t.Fatal(err)
	}
	return x
}

// open is the hub starting: a new store on the same file and a new loop.
func (x *remindRig) open() {
	st, err := hubstore.Open(x.path)
	if err != nil {
		x.t.Fatal(err)
	}
	st.SetClock(func() time.Time { return x.now })
	x.t.Cleanup(func() { _ = st.Close() })
	x.st = st
	g := NewGrowler(testGrowlStore{st})
	x.h = &Reminders{Store: st, Growler: func() *Growler { return g }, Deliver: remindDeliverer{x}, Now: func() time.Time { return x.now }}
}

func (x *remindRig) post(body map[string]any) (int, map[string]any) {
	x.t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/_hub/remind", bytes.NewReader(raw))
	req.RemoteAddr, req.Host = "127.0.0.1:5000", "127.0.0.1:7778"
	rec := httptest.NewRecorder()
	x.h.Serve(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (x *remindRig) live() []hubstore.Growl {
	x.t.Helper()
	rows, err := x.st.GrowlLive()
	if err != nil {
		x.t.Fatal(err)
	}
	return rows
}

func TestAReminderComesDueAsAGrowlerOnItsCard(t *testing.T) {
	x := newRemindRig(t)
	code, out := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "3d", "text": "delete the 21 GB folder"})
	if code != http.StatusOK {
		t.Fatalf("set: %d %v", code, out)
	}
	x.h.Pass(context.Background())
	if len(x.live()) != 0 {
		t.Fatalf("a growler before the time: %+v", x.live())
	}
	x.now = x.now.Add(3*24*time.Hour + time.Minute)
	x.h.Pass(context.Background())
	x.h.Pass(context.Background())
	rows := x.live()
	if len(rows) != 1 {
		t.Fatalf("live %+v, want one", rows)
	}
	g := rows[0]
	if g.Reason != hubstore.GrowlReminder || g.CardID != "c1" || g.RoomName != "alpha" || g.State != hubstore.GrowlOpen ||
		!strings.Contains(g.Title, "delete the 21 GB folder") || g.Body != "delete the 21 GB folder" {
		t.Fatalf("bell row %+v", g)
	}
	if len(x.sent) != 0 {
		t.Fatalf("a reminder without wake typed into the card: %v", x.sent)
	}
	if pending, _ := x.st.ReminderPendingOf("alpha~c1"); len(pending) != 0 {
		t.Fatalf("still pending after it fired: %+v", pending)
	}
	if _, err := x.st.GrowlAct(g.ID, hubstore.GrowlSnoozed, x.now.Add(time.Hour), "board", ""); err != nil {
		t.Fatalf("remind me on the bell row: %v", err)
	}
}

func TestAReminderSurvivesAHubRestart(t *testing.T) {
	x := newRemindRig(t)
	if code, out := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "4h", "text": "check the deploy"}); code != 200 {
		t.Fatalf("set: %d %v", code, out)
	}
	_ = x.st.Close()
	x.now = x.now.Add(5 * time.Hour)
	x.open()
	x.h.Pass(context.Background())
	if rows := x.live(); len(rows) != 1 || rows[0].Body != "check the deploy" {
		t.Fatalf("after a restart: %+v", rows)
	}
}

func TestACancelledReminderNeverRings(t *testing.T) {
	x := newRemindRig(t)
	_, a := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "1h", "text": "one"})
	x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "1h", "text": "two"})
	_, list := x.post(map[string]any{"action": "list", "room": "alpha", "card": "c1"})
	if rs, _ := list["reminders"].([]any); len(rs) != 2 {
		t.Fatalf("list %v", list)
	}
	id, _ := a["reminder"].(map[string]any)["id"].(string)
	if _, out := x.post(map[string]any{"action": "cancel", "room": "alpha", "card": "c1", "id": id}); out["removed"] != float64(1) {
		t.Fatalf("cancel one: %v", out)
	}
	// another room's card cannot cancel it, and a room cannot name another room's card
	if code, _ := x.post(map[string]any{"action": "cancel", "room": "alpha", "card": "beta~c1"}); code != http.StatusForbidden {
		t.Fatalf("a room named another room's card: %d", code)
	}
	if _, out := x.post(map[string]any{"action": "cancel", "room": "alpha", "card": "c1"}); out["removed"] != float64(1) {
		t.Fatalf("cancel the rest: %v", out)
	}
	x.now = x.now.Add(2 * time.Hour)
	x.h.Pass(context.Background())
	if rows := x.live(); len(rows) != 0 {
		t.Fatalf("a cancelled reminder rang: %+v", rows)
	}
}

func TestAReminderIsRefusedPastNinetyDaysInThePastOrBare(t *testing.T) {
	x := newRemindRig(t)
	for name, body := range map[string]map[string]any{
		"91 days":  {"action": "set", "room": "alpha", "card": "c1", "in": "91d", "text": "x"},
		"the past": {"action": "set", "room": "alpha", "card": "c1", "at": x.now.Add(-time.Hour).Format(time.RFC3339), "text": "x"},
		"no time":  {"action": "set", "room": "alpha", "card": "c1", "text": "x"},
		"both":     {"action": "set", "room": "alpha", "card": "c1", "in": "1h", "at": x.now.Add(time.Hour).Format(time.RFC3339), "text": "x"},
		"no text":  {"action": "set", "room": "alpha", "card": "c1", "in": "1h"},
		"nonsense": {"action": "set", "room": "alpha", "card": "c1", "in": "soon", "text": "x"},
	} {
		if code, out := x.post(body); code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	if code, out := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "90d", "text": "x"}); code != 200 {
		t.Fatalf("90 days: %d %v", code, out)
	}
	if code, out := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "1d12h", "text": "x"}); code != 200 {
		t.Fatalf("1d12h: %d %v", code, out)
	}
}

func TestAWakeReminderTypesIntoTheCardAndRetriesWhileItCannotBeReached(t *testing.T) {
	x := newRemindRig(t)
	x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "1h", "text": "run the cleanup", "wake": true})
	x.now = x.now.Add(2 * time.Hour)
	x.answer = hubstore.CIPending
	x.h.Pass(context.Background())
	if len(x.live()) != 1 || len(x.sent) != 0 {
		t.Fatalf("growler %d, sent %v", len(x.live()), x.sent)
	}
	if pending, _ := x.st.ReminderPendingOf("alpha~c1"); len(pending) != 1 {
		t.Fatal("a wake that could not be said was dropped")
	}
	x.answer = hubstore.CIDelivered
	x.h.Pass(context.Background())
	if len(x.sent) != 1 || !strings.Contains(x.sent[0], "alpha~c1|") || !strings.Contains(x.sent[0], "run the cleanup") {
		t.Fatalf("sent %v", x.sent)
	}
	if len(x.live()) != 1 {
		t.Fatalf("the retry raised the growler again: %+v", x.live())
	}
	if pending, _ := x.st.ReminderPendingOf("alpha~c1"); len(pending) != 0 {
		t.Fatal("still pending after the wake was said")
	}
}

func TestALongReminderFiresWholeAndAnOversizeOneIsRefused(t *testing.T) {
	x := newRemindRig(t)
	long := strings.Repeat("x", 2000)
	if code, out := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "1d", "text": long}); code != http.StatusOK {
		t.Fatalf("set: %d %v", code, out)
	}
	x.now = x.now.Add(25 * time.Hour)
	x.h.Pass(context.Background())
	x.h.Pass(context.Background())
	if rows := x.live(); len(rows) != 1 || rows[0].Body != long {
		t.Fatalf("body not whole: %+v", rows)
	}
	code, out := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "in": "1d", "text": strings.Repeat("x", remindTextMax+1)})
	if code != http.StatusUnprocessableEntity || !strings.Contains(fmt.Sprint(out), "8000") {
		t.Fatalf("oversize: %d %v", code, out)
	}
}

func TestAnIntervalReminderFiresEachTimeAndListsItsNextTime(t *testing.T) {
	x := newRemindRig(t)
	code, out := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "every": "30m", "text": "watch it"})
	if code != http.StatusOK {
		t.Fatalf("set: %d %v", code, out)
	}
	for i := 1; i <= 3; i++ {
		x.now = x.now.Add(31 * time.Minute)
		x.h.Pass(context.Background())
		if rows := x.live(); len(rows) != i {
			t.Fatalf("run %d: live %d, want %d", i, len(rows), i)
		}
	}
	_, list := x.post(map[string]any{"action": "list", "room": "alpha", "card": "c1"})
	rs, _ := list["reminders"].([]any)
	if len(rs) != 1 || rs[0].(map[string]any)["every_seconds"] != float64(1800) {
		t.Fatalf("list %v", list)
	}
	due, _ := time.Parse(time.RFC3339, rs[0].(map[string]any)["due_at"].(string))
	if !due.After(x.now) || due.Sub(x.now) > 30*time.Minute {
		t.Fatalf("next %v, now %v", due, x.now)
	}
	id := rs[0].(map[string]any)["id"].(string)
	if _, out := x.post(map[string]any{"action": "cancel", "room": "alpha", "card": "c1", "id": id}); out["removed"] != float64(1) {
		t.Fatalf("cancel: %v", out)
	}
	x.now = x.now.Add(2 * time.Hour)
	x.h.Pass(context.Background())
	if rows := x.live(); len(rows) != 3 {
		t.Fatalf("a cancelled repeat rang: %d", len(rows))
	}
}

func TestACronReminderFiresDailyInTheZoneAndOnceAfterAMissedStretch(t *testing.T) {
	x := newRemindRig(t)
	zone := time.FixedZone("est", -5*3600)
	x.h.Zone = zone
	x.now = time.Date(2026, 12, 25, 12, 0, 0, 0, zone).UTC()
	if code, out := x.post(map[string]any{"action": "set", "room": "alpha", "card": "c1", "cron": "30 7 * * *", "text": "count"}); code != 200 {
		t.Fatalf("set: %d %v", code, out)
	}
	rs, _ := x.st.ReminderPendingOf("alpha~c1")
	if want := time.Date(2026, 12, 26, 7, 30, 0, 0, zone); len(rs) != 1 || !rs[0].DueAt.Equal(want) {
		t.Fatalf("first due %+v, want %v", rs, want)
	}
	x.now = time.Date(2026, 12, 26, 7, 31, 0, 0, zone).UTC()
	x.h.Pass(context.Background())
	if len(x.live()) != 1 {
		t.Fatalf("live %d", len(x.live()))
	}
	// the hub is down for three days: one run on return, then the next day's slot
	_ = x.st.Close()
	x.now = time.Date(2026, 12, 29, 9, 0, 0, 0, zone).UTC()
	x.open()
	x.h.Zone = zone
	x.h.Pass(context.Background())
	x.h.Pass(context.Background())
	if len(x.live()) != 2 {
		t.Fatalf("a missed stretch fired %d times", len(x.live())-1)
	}
	rs, _ = x.st.ReminderPendingOf("alpha~c1")
	if want := time.Date(2026, 12, 30, 7, 30, 0, 0, zone); len(rs) != 1 || !rs[0].DueAt.Equal(want) {
		t.Fatalf("next due %+v, want %v", rs, want)
	}
}

func TestARepeatIsRefusedWhenMalformedOrMixed(t *testing.T) {
	x := newRemindRig(t)
	for name, body := range map[string]map[string]any{
		"every too short": {"every": "30s"},
		"every nonsense":  {"every": "often"},
		"cron 4 fields":   {"cron": "30 7 * *"},
		"cron range":      {"cron": "61 7 * * *"},
		"every and in":    {"every": "1h", "in": "1h"},
		"cron and every":  {"every": "1h", "cron": "* * * * *"},
	} {
		body["action"], body["room"], body["card"], body["text"] = "set", "alpha", "c1", "x"
		if code, out := x.post(body); code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
}

func TestCronNextReadsStepsRangesListsAndEitherDayField(t *testing.T) {
	utc := time.UTC
	at := func(s string) time.Time { v, _ := time.Parse("2006-01-02 15:04", s); return v }
	for _, tc := range []struct{ expr, from, want string }{
		{"*/15 * * * *", "2026-12-25 07:14", "2026-12-25 07:15"},
		{"0 9-17/4 * * 1-5", "2026-12-25 10:00", "2026-12-25 13:00"},
		{"0 0 1,15 * *", "2026-12-25 00:00", "2027-01-01 00:00"},
		{"0 12 13 * 5", "2026-12-25 12:00", "2027-01-01 12:00"},
		{"30 7 * * 7", "2026-12-25 08:00", "2026-12-27 07:30"},
	} {
		c, err := parseRemindCron(tc.expr)
		if err != nil {
			t.Fatalf("%s: %v", tc.expr, err)
		}
		if got := c.next(at(tc.from), utc); !got.Equal(at(tc.want)) {
			t.Fatalf("%s from %s: %v, want %s", tc.expr, tc.from, got, tc.want)
		}
	}
}

func TestARepeatSetThroughTheRoomAPIComesBackInListWithItsScheduleAndNextTime(t *testing.T) {
	x := newRemindRig(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "atrium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	task, _, err := st.Register(store.Observed{WireName: "alpha", Worktree: filepath.ToSlash(t.TempDir()), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	srv := api.New(st)
	srv.HubCall = func(_ context.Context, _, _, _ string, body json.RawMessage) (int, json.RawMessage, string) {
		in := map[string]any{}
		_ = json.Unmarshal(body, &in)
		in["room"] = "alpha"
		code, out := x.post(in)
		raw, _ := json.Marshal(out)
		return code, raw, ""
	}
	h := srv.Handler()
	ask := func(body map[string]any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/tasks/"+task.ID+"/remind", bytes.NewReader(raw)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%v: %d %s", body, rec.Code, rec.Body.String())
		}
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	ask(map[string]any{"action": "set", "every": "30m", "text": "watch"})
	ask(map[string]any{"action": "set", "cron": "30 7 * * *", "text": "count"})
	rs, _ := ask(map[string]any{"action": "list"})["reminders"].([]any)
	if len(rs) != 2 {
		t.Fatalf("list %v", rs)
	}
	seen := map[string]bool{}
	for _, r := range rs {
		m := r.(map[string]any)
		due, _ := time.Parse(time.RFC3339, fmt.Sprint(m["due_at"]))
		if !due.After(x.now) {
			t.Fatalf("no next time: %v", m)
		}
		switch {
		case m["every_seconds"] == float64(1800):
			seen["every"] = due.Equal(x.now.Add(30 * time.Minute))
		case m["cron"] == "30 7 * * *":
			seen["cron"] = true
		}
	}
	if !seen["every"] || !seen["cron"] {
		t.Fatalf("schedules lost on the way: %v", rs)
	}
}
