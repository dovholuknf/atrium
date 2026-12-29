//go:build integration

package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dovholuknf/atrium/internal/link/conn"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// testGrowlStore is internal/cli's growlStore, again, because link cannot
// import cli. It maps and nothing else.
type testGrowlStore struct{ s *hubstore.Store }

func (g testGrowlStore) id(room string) (string, error) {
	r, err := g.s.ByName(room)
	if err != nil {
		return "", err
	}
	return r.ID, nil
}

func toHub(r GrowlRow) hubstore.Growl {
	return hubstore.Growl{ID: r.ID, CardID: r.CardID, Reason: r.Reason, Title: r.Title, Body: r.Body, Subject: r.Subject, MustAck: r.MustAck}
}

func fromHub(g hubstore.Growl) GrowlRow {
	r := GrowlRow{ID: g.ID, Room: g.RoomName, CardID: g.CardID, Reason: g.Reason, Title: g.Title, Body: g.Body,
		Subject: g.Subject, RaisedAt: g.RaisedAt, State: g.State, Reminders: g.Reminders, ChangedAt: g.ChangedAt,
		ChangedVia: g.ChangedVia, ChangedTab: g.ChangedTab, MustAck: g.MustAck}
	if g.Until != nil {
		r.Until = g.Until.Format(time.RFC3339Nano)
	}
	return r
}

func (g testGrowlStore) Sync(room string, reasons []string, want []GrowlRow, present map[string]bool) ([]string, bool, error) {
	id, err := g.id(room)
	if err != nil {
		return nil, false, err
	}
	var out []hubstore.Growl
	for _, w := range want {
		out = append(out, toHub(w))
	}
	return g.s.GrowlSync(id, reasons, out, present)
}

func (g testGrowlStore) Room(room, reason string, on bool, row GrowlRow) (bool, bool, error) {
	id, err := g.id(room)
	if err != nil {
		return false, false, err
	}
	return g.s.GrowlRoom(id, reason, on, toHub(row))
}

func (g testGrowlStore) Raise(room string, row GrowlRow) (bool, error) {
	id, err := g.id(room)
	if err != nil {
		return false, err
	}
	return g.s.GrowlRaise(id, toHub(row))
}

func (g testGrowlStore) End(id string) (bool, error) { return g.s.GrowlEnd(id) }

func (g testGrowlStore) Fill(id, subject, body string) (bool, error) {
	return g.s.GrowlFill(id, subject, body)
}

func (g testGrowlStore) Live() ([]GrowlRow, error) {
	rows, err := g.s.GrowlLive()
	var out []GrowlRow
	for _, r := range rows {
		out = append(out, fromHub(r))
	}
	return out, err
}

func (g testGrowlStore) Act(id, state string, until time.Time, via, tab string) (GrowlRow, error) {
	row, err := g.s.GrowlAct(id, state, until, via, tab)
	switch {
	case errors.Is(err, hubstore.ErrGrowlNotFound):
		return GrowlRow{}, ErrGrowlNotFound
	case errors.Is(err, hubstore.ErrGrowlStale):
		return fromHub(row), ErrGrowlStale
	}
	return fromHub(row), err
}

func (g testGrowlStore) Wake() ([]string, error) { return g.s.GrowlWake() }

func (g testGrowlStore) Reminded(id string, n int) error { return g.s.GrowlReminded(id, n) }

func (g testGrowlStore) Prune() error { _, err := g.s.GrowlPrune(); return err }

func (g testGrowlStore) Setting(n string) (string, error) { return g.s.Setting(n) }

func (g testGrowlStore) SetSetting(n, v string) error { return g.s.SetSetting(n, v) }

func (g testGrowlStore) Rooms() ([]string, error) {
	rooms, err := g.s.Rooms()
	var out []string
	for _, r := range rooms {
		out = append(out, r.Name)
	}
	return out, err
}

func (g testGrowlStore) Cards(room string) ([]conn.CardState, error) {
	id, err := g.id(room)
	if err != nil {
		return nil, err
	}
	cards, err := g.s.Cards(id)
	var out []conn.CardState
	for _, c := range cards {
		out = append(out, conn.CardState{ID: c.ID, Status: c.Status, Payload: json.RawMessage(c.Payload)})
	}
	return out, err
}

// growlRig is a growler over a real hub store, with a room called sparta, a
// clock the test moves, and every event it says kept.
type growlRig struct {
	g      *Growler
	st     *hubstore.Store
	clock  time.Time
	online bool
	mu     sync.Mutex
	events []map[string]any
	phoned []Notice
	health roomHealth
	hold   roomHold
	alert  roomAlert
	perms  []pendingPerm
}

func newGrowlRig(t *testing.T) *growlRig {
	t.Helper()
	st, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Add("sparta", hubstore.TransportDirect); err != nil {
		t.Fatal(err)
	}
	// Growlers began long ago, so every question in these tests is news.
	if err := st.SetSetting(settingGrowlSince, "2000-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	rig := &growlRig{st: st, clock: time.Now().UTC(), online: true}
	g := NewGrowler(testGrowlStore{st})
	g.now = func() time.Time {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.clock
	}
	g.attached = func(string) bool {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.online
	}
	g.say = func(e wire.Event) {
		var m map[string]any
		_ = json.Unmarshal(e.Data, &m)
		rig.mu.Lock()
		rig.events = append(rig.events, m)
		rig.mu.Unlock()
	}
	g.phone = func(n Notice) {
		rig.mu.Lock()
		rig.phoned = append(rig.phoned, n)
		rig.mu.Unlock()
	}
	g.health = func(context.Context, string) roomHealth {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.health
	}
	g.hold = func(context.Context, string) roomHold {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.hold
	}
	g.alert = func(context.Context, string) roomAlert {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.alert
	}
	g.pending = func(context.Context, string) []pendingPerm {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.perms
	}
	rig.g = g
	return rig
}

// announce is what the hub does: the cache first, then the growler.
func (r *growlRig) announce(t *testing.T, cards ...conn.CardState) {
	t.Helper()
	out := make([]hubstore.Card, 0, len(cards))
	for _, c := range cards {
		out = append(out, hubstore.Card{ID: c.ID, Status: c.Status, Payload: c.Payload})
	}
	if _, err := r.st.Announce(mustRoomID(t, r.st), out); err != nil {
		t.Fatal(err)
	}
	r.g.Announced("sparta", cards)
}

func (r *growlRig) advance(d time.Duration) {
	r.mu.Lock()
	r.clock = r.clock.Add(d)
	r.mu.Unlock()
}

func (r *growlRig) lastEvent(t *testing.T) map[string]any {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		t.Fatal("no growls event was said")
	}
	return r.events[len(r.events)-1]
}

func (r *growlRig) live(t *testing.T) []GrowlRow {
	t.Helper()
	rows, err := r.g.view()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func growlCard(id, body string) conn.CardState {
	return conn.CardState{ID: id, Payload: json.RawMessage(body)}
}

func growlPermCard(id string, since time.Time, tags ...string) conn.CardState {
	b, _ := json.Marshal(map[string]any{"title": "worker " + id, "status": "needs-permission",
		"waiting_since": since.Format(time.RFC3339Nano), "tags": tags, "seen": map[string]any{}})
	return growlCard(id, string(b))
}

func growlQuestionCard(id string, tags ...string) conn.CardState {
	b, _ := json.Marshal(map[string]any{"title": "worker " + id, "status": "needs-input", "tags": tags,
		"seen": map[string]any{"questions_at": "2026-09-30T10:00:00Z", "open_questions": []string{"Which?\nmore"},
			"turn_ended_at": "2026-09-30T10:00:00Z"}})
	return growlCard(id, string(b))
}

// WHAT EARNS ONE. A permission after two minutes, an agent's permission too, a
// question at once but never an agent's, and a plain waiting card never.
func TestGrowlDerivation(t *testing.T) {
	rig := newGrowlRig(t)
	now := rig.g.now()
	rig.announce(t,
		growlPermCard("young", now.Add(-time.Minute)),
		growlPermCard("old", now.Add(-3*time.Minute)),
		growlPermCard("agent", now.Add(-3*time.Minute), "origin:agent"),
		growlQuestionCard("q"),
		growlQuestionCard("aq", "origin:agent"),
		growlCard("idle", `{"status":"needs-input","seen":{"turn_ended_at":"2026-09-30T10:00:00Z"}}`),
	)
	got := map[string]GrowlRow{}
	for _, r := range rig.live(t) {
		got[r.CardID] = r
	}
	if len(got) != 3 || got["old"].ID == "" || got["agent"].ID == "" || got["q"].ID == "" {
		t.Fatalf("growlers for %v, want old, agent and q", got)
	}
	if !strings.HasPrefix(got["old"].ID, "sparta|old|permission|") {
		t.Fatalf("the id is %q, want the room in front of the notify identity", got["old"].ID)
	}
	if q := got["q"]; q.Body != "Which?" || q.Card != "sparta~q" || q.Urgency != 4 {
		t.Fatalf("the question growler is %+v", q)
	}
	// The ordering: permissions first, then the question.
	rows := rig.live(t)
	if rows[len(rows)-1].Reason != ReasonQuestion {
		t.Fatalf("a question sorted above a permission: %+v", rows)
	}
	// Two minutes on, the young permission is promoted by the ticker alone, with
	// no announcement at all.
	rig.advance(90 * time.Second)
	if _, err := rig.st.Announce(mustRoomID(t, rig.st), []hubstore.Card{
		{ID: "young", Status: "needs-permission", Payload: growlPermCard("young", now.Add(-time.Minute)).Payload},
	}); err != nil {
		t.Fatal(err)
	}
	rig.g.tick(context.Background())
	found := false
	for _, r := range rig.live(t) {
		found = found || r.CardID == "young"
	}
	if !found {
		t.Fatalf("the ticker did not promote a permission past two minutes")
	}
}

func mustRoomID(t *testing.T, st *hubstore.Store) string {
	t.Helper()
	r, err := st.ByName("sparta")
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

// A PERMISSION LEARNS ITS REQUEST from the room, so the board can approve it.
func TestGrowlPermissionIsFilledFromTheRoom(t *testing.T) {
	rig := newGrowlRig(t)
	now := rig.g.now()
	rig.perms = []pendingPerm{
		{ID: "p2", TaskID: "a", Command: "later", RequestedAt: now.Add(-time.Minute)},
		{ID: "p1", TaskID: "a", Command: "go test ./...\nsecond line", RequestedAt: now.Add(-5 * time.Minute)},
	}
	rig.announce(t, growlPermCard("a", now.Add(-5*time.Minute)))
	// The fill runs off the announcement's goroutine.
	var rows []GrowlRow
	testwait.Eventually(t, 5*time.Second, "the permission growler to fill", func() bool {
		rows = rig.live(t)
		return len(rows) == 1 && rows[0].Subject != ""
	})
	if len(rows) != 1 || rows[0].Subject != "p1" || rows[0].Body != "go test ./..." {
		t.Fatalf("the permission growler is %+v, want the oldest request's id and first line", rows)
	}
}

// REMINDERS FOLLOW THE BACKOFF, reach the phone, and stop after two hours.
func TestGrowlReminders(t *testing.T) {
	rig := newGrowlRig(t)
	rig.announce(t, growlPermCard("q", rig.g.now().Add(-3*time.Minute)))
	rig.advance(70 * time.Second)
	rig.g.tick(context.Background())
	ev := rig.lastEvent(t)
	remind, _ := ev["remind"].([]any)
	if len(remind) != 1 {
		t.Fatalf("a minute on, the event was %v, want one reminder", ev)
	}
	if len(rig.phoned) != 1 || rig.phoned[0].Reason != ReasonPermission || rig.phoned[0].Name != "worker q" {
		t.Fatalf("the phone was told %+v", rig.phoned)
	}
	// Nothing new due: no event.
	n := len(rig.events)
	rig.g.tick(context.Background())
	if len(rig.events) != n {
		t.Fatalf("a tick with nothing due said %v", rig.events[len(rig.events)-1])
	}
	// Far past the last step: the count catches up once and then stops.
	rig.advance(5 * time.Hour)
	rig.g.tick(context.Background())
	if r := rig.live(t)[0]; r.Reminders != len(growlBackoff) {
		t.Fatalf("reminders %d, want %d", r.Reminders, len(growlBackoff))
	}
	n = len(rig.events)
	rig.advance(5 * time.Hour)
	rig.g.tick(context.Background())
	if len(rig.events) != n {
		t.Fatalf("a growler past the two hour step rang again")
	}
}

// A ROOM GOING OFFLINE DOES NOT RESOLVE. The growler stays open and says so.
func TestGrowlRoomOfflineKeepsItOpen(t *testing.T) {
	rig := newGrowlRig(t)
	rig.announce(t, growlQuestionCard("q"))
	rig.mu.Lock()
	rig.online = false
	rig.mu.Unlock()
	rig.g.tick(context.Background())
	rows := rig.live(t)
	if len(rows) != 1 || rows[0].State != "open" || !rows[0].RoomOffline {
		t.Fatalf("an offline room's growler is %+v, want open and marked offline", rows)
	}
}

// A HALT COMES FROM THE ROOM'S OWN HEALTH, and a room that does not answer is
// neither halted nor healthy.
func TestGrowlHaltFromHealth(t *testing.T) {
	rig := newGrowlRig(t)
	rig.health = roomHealth{ok: true, halted: true, cause: "disk I/O error"}
	rig.g.tick(context.Background())
	rows := rig.live(t)
	if len(rows) != 1 || rows[0].Reason != "halt" || rows[0].Body != "disk I/O error" || rows[0].Urgency != 2 {
		t.Fatalf("a halted room's growlers are %+v", rows)
	}
	rig.health = roomHealth{}
	rig.g.tick(context.Background())
	if len(rig.live(t)) != 1 {
		t.Fatalf("a room that did not answer ended its halt")
	}
	rig.health = roomHealth{ok: true}
	rig.g.tick(context.Background())
	if len(rig.live(t)) != 0 {
		t.Fatalf("a healthy room kept its halt")
	}
}

// THE ENDPOINTS. The live set on GET, an action on POST, a stale one 409 with
// the row, an unknown one 404, a bad one 400, and every change said as an event.
func TestGrowlEndpoints(t *testing.T) {
	rig := newGrowlRig(t)
	p := &Service{growl: rig.g}
	rig.announce(t, growlQuestionCard("q"))
	id := rig.live(t)[0].ID

	do := func(method, path, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		p.ServeGrowls(w, req, strings.TrimPrefix(req.URL.Path, "/_hub/"))
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	path := "/_hub/growls/" + url.PathEscape(id)

	code, body := do(http.MethodGet, "/_hub/growls", "")
	if rows, _ := body["growls"].([]any); code != 200 || len(rows) != 1 || body["perm_after_seconds"] != float64(120) {
		t.Fatalf("GET answered %d %v", code, body)
	}
	if code, _ := do(http.MethodPost, path, `{"do":"shout","via":"board"}`); code != 400 {
		t.Fatalf("a bad do answered %d", code)
	}
	if code, _ := do(http.MethodPost, path, `{"do":"snooze","minutes":0,"via":"board"}`); code != 400 {
		t.Fatalf("a zero minute snooze answered %d", code)
	}
	if code, _ := do(http.MethodPost, "/_hub/growls/nope", `{"do":"dismiss","via":"board"}`); code != 404 {
		t.Fatalf("an unknown id answered %d", code)
	}
	n := len(rig.events)
	code, body = do(http.MethodPost, path, `{"do":"dismiss","via":"phone","tab":"t-1"}`)
	row, _ := body["growl"].(map[string]any)
	if code != 200 || row["state"] != "dismissed" || row["changed_via"] != "phone" {
		t.Fatalf("dismiss answered %d %v", code, body)
	}
	if len(rig.events) != n+1 {
		t.Fatalf("a dismiss said no event")
	}
	if rows, _ := rig.lastEvent(t)["growls"].([]any); len(rows) != 0 {
		t.Fatalf("after a dismiss the event carried %v", rows)
	}
	code, body = do(http.MethodPost, path, `{"do":"snooze","minutes":15,"via":"board"}`)
	if row, _ := body["growl"].(map[string]any); code != 409 || row["state"] != "dismissed" {
		t.Fatalf("an action on a dismissed growler answered %d %v", code, body)
	}
	code, body = do(http.MethodPost, path, `{"do":"undismiss","via":"board"}`)
	if row, _ := body["growl"].(map[string]any); code != 200 || row["state"] != "open" {
		t.Fatalf("undismiss answered %d %v", code, body)
	}
	if rows, _ := rig.lastEvent(t)["growls"].([]any); len(rows) != 1 {
		t.Fatalf("after an undismiss the event carried %v", rows)
	}
	// reopen is the design doc's name for the same action.
	_, _ = do(http.MethodPost, path, `{"do":"dismiss","via":"board"}`)
	if code, _ := do(http.MethodPost, path, `{"do":"reopen","via":"board"}`); code != 200 {
		t.Fatalf("reopen answered %d", code)
	}
}

func growlReportCard(id, report, since string, tags ...string) conn.CardState {
	b, _ := json.Marshal(map[string]any{"title": "worker " + id, "status": "needs-input", "tags": tags,
		"waiting_since": since, "waiting_reason": report, "recap": "did a thing\n\nneeds: the prod token",
		"seen": map[string]any{}})
	return growlCard(id, string(b))
}

// A REPORT GROWLS. blocked and a report's question at once, never an agent's,
// and the growler ends when the card stops waiting.
func TestGrowlFromAReport(t *testing.T) {
	rig := newGrowlRig(t)
	since := "2026-09-30T10:00:00.000Z"
	rig.announce(t, growlReportCard("b", "blocked", since), growlReportCard("q", "question", since),
		growlReportCard("ab", "blocked", since, "origin:agent"))
	got := map[string]GrowlRow{}
	for _, r := range rig.live(t) {
		got[r.CardID] = r
	}
	if len(got) != 2 {
		t.Fatalf("growlers for %v, want b and q", got)
	}
	if b := got["b"]; b.Reason != "blocked" || b.Urgency != 3 || b.Body != "the prod token" ||
		b.ID != "sparta|b|blocked|"+since || b.Title != "worker b is blocked" {
		t.Fatalf("the blocked growler is %+v", b)
	}
	if q := got["q"]; q.Reason != ReasonQuestion || q.Title != "worker q has a question" {
		t.Fatalf("the report question growler is %+v", q)
	}
	// Replied to: the card runs again, and both end.
	running := growlCard("b", `{"status":"running","seen":{}}`)
	rig.announce(t, running, growlCard("q", `{"status":"running","seen":{}}`))
	if rows := rig.live(t); len(rows) != 0 {
		t.Fatalf("a card that stopped waiting kept %+v", rows)
	}
	// And the notifier still says input for a reported card, even one whose first
	// turn has not ended.
	nc, ok := NotifyIdentity("b", growlReportCard("b", "blocked", since).Payload)
	if !ok || nc.Reason != ReasonInput {
		t.Fatalf("a reported card notifies %+v %v, want input", nc, ok)
	}
}

// A DEPLOY HOLD GROWLS ONCE IT OUTLIVES ITS WINDOW, and ends when the room says
// it lifted. A room that does not answer changes nothing.
func TestGrowlDeployHold(t *testing.T) {
	rig := newGrowlRig(t)
	now := rig.g.now()
	rig.hold = roomHold{ok: true, on: true, id: "h1", by: "merge", whys: []string{"r-growler"},
		startedAt: now.Add(-5 * time.Minute)}
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 0 {
		t.Fatalf("a five minute hold growled: %+v", rows)
	}
	rig.advance(11 * time.Minute)
	rig.g.tick(context.Background())
	rows := rig.live(t)
	if len(rows) != 1 || rows[0].Reason != "deploy-hold" || rows[0].Subject != "h1" || rows[0].Urgency != 5 ||
		rows[0].Body != "held by merge: r-growler" || rows[0].CardID != "" {
		t.Fatalf("a sixteen minute hold's growlers are %+v", rows)
	}
	rig.hold = roomHold{}
	rig.g.tick(context.Background())
	if len(rig.live(t)) != 1 {
		t.Fatalf("a room that did not answer ended its hold")
	}
	rig.hold = roomHold{ok: true}
	rig.g.tick(context.Background())
	if len(rig.live(t)) != 0 {
		t.Fatalf("a lifted hold kept its growler")
	}
}

// A QUESTION OLDER THAN THE GROWLERS IS HISTORY. It raises nothing, one already
// raised ends, and a permission that old still growls.
func TestGrowlSinceSkipsOldQuestions(t *testing.T) {
	rig := newGrowlRig(t)
	rig.announce(t, growlQuestionCard("q"))
	if len(rig.live(t)) != 1 {
		t.Fatal("the question did not growl before the seed moved")
	}
	if err := rig.st.SetSetting(settingGrowlSince, "2026-09-30T12:00:00Z"); err != nil {
		t.Fatal(err)
	}
	rig.g.mu.Lock()
	rig.g.since = time.Time{}
	rig.g.mu.Unlock()
	now := rig.g.now()
	rig.announce(t, growlQuestionCard("q"), growlPermCard("p", now.Add(-72*time.Hour)))
	rows := rig.live(t)
	if len(rows) != 1 || rows[0].CardID != "p" {
		t.Fatalf("after the seed the growlers are %+v, want only the permission", rows)
	}
}

// THE SEED IS WRITTEN THE FIRST TIME, and read back after.
func TestGrowlSinceIsWrittenOnce(t *testing.T) {
	rig := newGrowlRig(t)
	_ = rig.st.SetSetting(settingGrowlSince, "")
	rig.g.mu.Lock()
	rig.g.since = time.Time{}
	rig.g.mu.Unlock()
	first := rig.g.growlSince()
	v, _ := rig.st.Setting(settingGrowlSince)
	if v == "" || first.IsZero() {
		t.Fatalf("the seed was not written: %q", v)
	}
	rig.advance(time.Hour)
	rig.g.mu.Lock()
	rig.g.since = time.Time{}
	rig.g.mu.Unlock()
	if again := rig.g.growlSince(); !again.Equal(first) {
		t.Fatalf("the seed moved from %v to %v", first, again)
	}
}

// A REQUEST THE ROOM NEVER LISTS IS GIVEN UP ON after a few asks, rather than
// asked about every tick for as long as the growler lasts.
func TestGrowlFillGivesUp(t *testing.T) {
	rig := newGrowlRig(t)
	var asks atomic.Int32
	rig.g.pending = func(context.Context, string) []pendingPerm { asks.Add(1); return nil }
	now := rig.g.now()
	rig.announce(t, growlPermCard("p", now.Add(-5*time.Minute)))
	for i := 0; i < 8; i++ {
		rig.g.fill(context.Background(), "sparta")
	}
	if n := asks.Load(); n > growlFillTries+1 {
		t.Fatalf("the room was asked %d times for a request it never lists", n)
	}
}

// A QUESTION ALREADY TOLD IS NOT RAISED AGAIN A WEEK LATER (2026-10-13). Its growler ended while the card kept the
// question, seven days passed, and the first tick after a hub start pruned the row, so the next sync raised the same
// spell as new and the board rang "asked 2 questions" for a turn that ended a week before.
func TestGrowlEndedQuestionIsNotReraisedAfterThePrune(t *testing.T) {
	rig := newGrowlRig(t)
	rig.st.SetClock(rig.g.now)
	t.Cleanup(func() { rig.st.SetClock(nil) })
	q := growlQuestionCard("q")
	rig.announce(t, q)
	if live := rig.live(t); len(live) != 1 {
		t.Fatalf("the question raised %d growlers", len(live))
	}
	rig.announce(t, growlCard("q", `{"title":"worker q","status":"done"}`))
	rig.announce(t, q)
	if live := rig.live(t); len(live) != 0 {
		t.Fatalf("the same spell came back live: %+v", live)
	}
	rig.advance(8 * 24 * time.Hour)
	rig.mu.Lock()
	before := len(rig.events)
	rig.mu.Unlock()
	rig.g.tick(context.Background())
	rig.g.tick(context.Background())
	if live := rig.live(t); len(live) != 0 {
		t.Fatalf("a week-old question was raised again after the prune: %+v", live)
	}
	rig.mu.Lock()
	after := len(rig.events)
	rig.mu.Unlock()
	if after != before {
		t.Fatalf("the ticks said %d growls events for nothing new", after-before)
	}
}

// A ROOM'S ALERT GROWLS AS ITS ROOM SAYS, once per spell: a hot room names its
// processes and offers only the closed card's orphan, a missing runner growls
// on its own, a dismissed one stays dismissed while the spell lasts, and a room
// that cooled ends it so the next spell raises again.
func TestGrowlRoomAlert(t *testing.T) {
	rig := newGrowlRig(t)
	hot := roomAlert{ok: true, HotSince: "2026-10-26T12:00:00Z", CPUPct: 93, Procs: []alertProc{
		{PID: 42, PPID: 1, Etime: "02:01:00", CPUPct: 99.4, Command: "node server.js", Cwd: "/homes/old", Kind: "card-closed", Card: "c-old"},
		{PID: 7, PPID: 1, Etime: "5-00:00:00", CPUPct: 40, Command: "audiomxd", Kind: "foreign"},
	}, RunnersMissing: []string{"codex"}}
	rig.alert = hot
	rig.g.tick(context.Background())
	rows := rig.live(t)
	if len(rows) != 2 {
		t.Fatalf("growlers %+v", rows)
	}
	cpu, run := rows[0], rows[1]
	if cpu.Reason != "room-cpu" || cpu.Subject != "42" || cpu.Urgency != 7 || cpu.Title != "sparta is at high cpu with no agents running" ||
		!strings.Contains(cpu.Body, "- 99% pid 42 ppid 1 up 02:01:00, orphan of closed card c-old: node server.js (in /homes/old)") ||
		!strings.Contains(cpu.Body, "foreign: audiomxd") {
		t.Fatalf("room-cpu growler %+v", cpu)
	}
	if run.Reason != "runner-missing" || run.Body != "codex" || run.Title != "sparta: enabled runner not found" {
		t.Fatalf("runner-missing growler %+v", run)
	}
	if _, _, err := rig.g.act(cpu.ID, "dismiss", 0, "board", ""); err != nil {
		t.Fatal(err)
	}
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 1 || rows[0].Reason != "runner-missing" {
		t.Fatalf("a dismissed spell came back: %+v", rows)
	}
	rig.alert = roomAlert{}
	rig.g.tick(context.Background())
	if len(rig.live(t)) != 1 {
		t.Fatal("a room that did not answer ended its alert")
	}
	rig.alert = roomAlert{ok: true}
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 0 {
		t.Fatalf("a cooled room kept %+v", rows)
	}
	rig.advance(time.Hour)
	hot.HotSince = "2026-10-26T13:00:00Z"
	rig.alert = hot
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 2 {
		t.Fatalf("the next spell did not raise again: %+v", rows)
	}
}

// A RUNNER LOGIN DUE GROWLS IN PLAIN WORDS WITH WHAT TO DO, and ends when the room stops saying it.
func TestGrowlRunnerLoginDue(t *testing.T) {
	rig := newGrowlRig(t)
	rig.alert = roomAlert{ok: true, LoginsDue: []loginDue{
		{Kind: "claude", State: "expiring", ExpiresAt: "2026-11-11T09:30:00Z", Fix: "claude auth login"},
		{Kind: "codex", State: "out"}}}
	rig.g.tick(context.Background())
	rows := rig.live(t)
	if len(rows) != 1 {
		t.Fatalf("growlers %+v", rows)
	}
	g := rows[0]
	if g.Reason != "runner-login" || g.Title != "sparta: a runner needs a login" ||
		g.Body != "claude login expires 2026-11-11 09:30 UTC. On sparta run: claude auth login; codex is not logged in" ||
		g.Subject != "claude auth login" {
		t.Fatalf("growler %+v", g)
	}
	rig.alert = roomAlert{ok: true}
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 0 {
		t.Fatalf("a renewed login kept %+v", rows)
	}
}

// A NOTICE THAT NOTHING ENDS GOES AFTER A DAY (u-056). A CI post and an atrium_need grant each raised a new growler with
// no card that only a human could close, and the live hub held hundreds. A question something ends is kept.
func TestGrowlNoticesEndAfterADay(t *testing.T) {
	rig := newGrowlRig(t)
	rig.g.Ask("sparta", GrowlRow{ID: "ci|1|1", Reason: ReasonCI, Title: "CI passed"})
	rig.g.Ask("sparta", GrowlRow{ID: "need|sparta|c1|1", Reason: ReasonQuestion, Subject: "c1", Title: "c1 was given gh"})
	rig.g.Ask("sparta", GrowlRow{ID: "cr|cr_1", Reason: ReasonQuestion, Subject: "cr_1", Title: "a change request"})
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 3 {
		t.Fatalf("a fresh notice went: %+v", rows)
	}
	rig.advance(growlNoticeKeep + time.Minute)
	rig.g.tick(context.Background())
	rows := rig.live(t)
	if len(rows) != 1 || rows[0].ID != "cr|cr_1" {
		t.Fatalf("after a day the live set is %+v, want only the change request", rows)
	}
	if n := len(rig.lastEvent(t)["growls"].([]any)); n != 1 {
		t.Fatalf("the event after the notices ended carries %d growlers, want 1", n)
	}
}

// THE EVENT IS BOUNDED (u-056). The live hub said 1061 growlers in one 540 KB event on every change, and every open
// board parsed and drew all of it. The event carries the most urgent growlEventMax and says how many there are.
func TestGrowlEventIsBounded(t *testing.T) {
	rig := newGrowlRig(t)
	body := strings.Repeat("a question about something that waits on the operator ", 6)
	rs, _ := rig.g.Raiser()
	for i := 0; i < 1061; i++ {
		if _, err := rs.Raise("sparta", GrowlRow{ID: "cr|" + strconv.Itoa(i), Reason: ReasonQuestion,
			Subject: strconv.Itoa(i), Title: "a change request into main", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	rig.advance(3 * time.Minute)
	rig.announce(t, growlPermCard("p", rig.clock.Add(-3*time.Minute)))
	data, _, err := rig.g.payload(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the growls event with 1062 live growlers is %d bytes", len(data))
	var ev struct {
		Growls []GrowlRow `json:"growls"`
		Total  int        `json:"total"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatal(err)
	}
	if len(ev.Growls) != growlEventMax || ev.Total != 1062 {
		t.Fatalf("the event carries %d growlers of %d, want %d of 1062", len(ev.Growls), ev.Total, growlEventMax)
	}
	if ev.Growls[0].Reason != ReasonPermission {
		t.Fatalf("the most urgent growler is not first: %+v", ev.Growls[0])
	}
	if len(data) > 64<<10 {
		t.Fatalf("the event is %d bytes, want at most 64 KiB", len(data))
	}
}

// THE EVENT SAYS THE HUB'S TIME, so a board tells a row the cap left out from one raised since. It stays out of the
// fingerprint: a set that did not change is still not sent again because the clock moved.
func TestGrowlEventSaysTheHubTime(t *testing.T) {
	rig := newGrowlRig(t)
	rs, _ := rig.g.Raiser()
	if _, err := rs.Raise("sparta", GrowlRow{ID: "remind|1", CardID: "a", Reason: ReasonReminder, Title: "Reminder: x"}); err != nil {
		t.Fatal(err)
	}
	rig.g.publish(nil)
	rig.advance(time.Minute)
	rig.g.publish(nil)
	if len(rig.events) != 1 {
		t.Fatalf("an unchanged set was sent %d times", len(rig.events))
	}
	at, err := time.Parse(time.RFC3339Nano, fmt.Sprint(rig.events[0]["at"]))
	if err != nil || !at.Equal(rig.clock.Add(-time.Minute)) {
		t.Fatalf("the event's at is %v (%v), want the hub's time %v", rig.events[0]["at"], err, rig.clock.Add(-time.Minute))
	}
}

// A FIRED REMINDER GOES AFTER A DAY like a notice. Its row stayed open until dismissed, the live hub held 29 from the
// week before, and the capped event rang them again on a deploy.
func TestGrowlReminderEndsAfterADay(t *testing.T) {
	rig := newGrowlRig(t)
	rig.st.SetClock(rig.g.now)
	t.Cleanup(func() { rig.st.SetClock(nil) })
	rs, _ := rig.g.Raiser()
	if _, err := rs.Raise("sparta", GrowlRow{ID: "remind|old", CardID: "a", Reason: ReasonReminder, Title: "Reminder: old"}); err != nil {
		t.Fatal(err)
	}
	rig.advance(growlNoticeKeep - time.Hour)
	if _, err := rs.Raise("sparta", GrowlRow{ID: "remind|new", CardID: "a", Reason: ReasonReminder, Title: "Reminder: new"}); err != nil {
		t.Fatal(err)
	}
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 2 {
		t.Fatalf("a reminder under a day old went: %+v", rows)
	}
	rig.advance(2 * time.Hour)
	rig.g.tick(context.Background())
	if rows := rig.live(t); len(rows) != 1 || rows[0].ID != "remind|new" {
		t.Fatalf("after a day the live set is %+v, want only the newer reminder", rows)
	}
}
