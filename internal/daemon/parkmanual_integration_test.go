//go:build integration

package daemon

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

func postPark(d *Daemon, id string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.ap.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/tasks/"+id+"/park", nil))
	return w
}

func TestParkByHandKeepsStatusAndRefusesBusy(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d := testDaemon(t)
	quickPark(t, d)

	// A card the operator started, not an agent's: the idle clock would never park it, a hand does.
	idle := idleAgent(t, d, "handcard", store.StatusDone)
	if err := d.st.SetTags(idle.ID, nil); err != nil {
		t.Fatal(err)
	}
	if w := postPark(d, idle.ID); w.Code != http.StatusOK {
		t.Fatalf("park: %d %s", w.Code, w.Body.String())
	}
	if !settles(t, d, idle.ID) {
		t.Fatal("not parked")
	}
	if got, _ := d.st.Get(idle.ID); got.Status != store.StatusDone {
		t.Fatalf("status %q, want it kept as done", got.Status)
	}
	if w := postPark(d, idle.ID); w.Code != http.StatusOK {
		t.Fatalf("a second park: %d, want ok", w.Code)
	}

	busy := idleAgent(t, d, "busycard", store.StatusRunning)
	if w := postPark(d, busy.ID); w.Code != http.StatusConflict {
		t.Fatalf("working card: %d, want 409", w.Code)
	}
	if settlesTo(t, d, busy.ID, false) {
		t.Fatal("a working card was parked")
	}
	if w := postPark(d, "no-such-card"); w.Code != http.StatusNotFound {
		t.Fatalf("missing card: %d, want 404", w.Code)
	}
}

func TestParkByHandKeepsLastActivity(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d := testDaemon(t)
	quickPark(t, d)
	card := idleAgent(t, d, "oldcard", store.StatusDone)
	if err := d.st.SetTags(card.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.st.BackdateActivity(card.ID, 48*time.Hour); err != nil {
		t.Fatal(err)
	}
	before, _ := d.st.Get(card.ID)
	if w := postPark(d, card.ID); w.Code != http.StatusOK {
		t.Fatalf("park: %d %s", w.Code, w.Body.String())
	}
	if !settles(t, d, card.ID) {
		t.Fatal("not parked")
	}
	after, _ := d.st.Get(card.ID)
	if !after.LastActivityAt.Equal(before.LastActivityAt) {
		t.Fatalf("parking moved last activity from %v to %v", before.LastActivityAt, after.LastActivityAt)
	}
}

func TestPausedAndParkedMoveToEachOther(t *testing.T) {
	d := testDaemon(t)
	card := peerCard(t, d, "sleeper")
	if err := d.st.SetStatus(card.ID, store.StatusPaused); err != nil {
		t.Fatal(err)
	}
	if w := postPark(d, card.ID); w.Code != http.StatusOK {
		t.Fatalf("park a paused card: %d %s", w.Code, w.Body.String())
	}
	if got, _ := d.st.Get(card.ID); got.ParkedAt == nil || got.Status != store.StatusPaused {
		t.Fatalf("parked_at %v status %s, want parked and still paused", got.ParkedAt, got.Status)
	}
	w := httptest.NewRecorder()
	d.ap.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPatch, "/v1/tasks/"+card.ID,
		strings.NewReader(`{"status":"paused"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("pause a parked card: %d %s", w.Code, w.Body.String())
	}
	if got, _ := d.st.Get(card.ID); got.ParkedAt != nil || got.Status != store.StatusPaused {
		t.Fatalf("parked_at %v status %s, want paused and not parked", got.ParkedAt, got.Status)
	}
}

// A card that exited, done with no runner, is parked by the same call and shows dormant.
func TestParkACardThatAlreadyExited(t *testing.T) {
	d := testDaemon(t)
	card := peerCard(t, d, "exited")
	if err := d.st.SetStatus(card.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	if w := postPark(d, card.ID); w.Code != http.StatusOK {
		t.Fatalf("park a done card: %d %s", w.Code, w.Body.String())
	}
	if got, _ := d.st.Get(card.ID); got.ParkedAt == nil || got.Status != store.StatusDone {
		t.Fatalf("parked_at %v status %s, want parked and still done", got.ParkedAt, got.Status)
	}
	if w := postPark(d, card.ID); w.Code != http.StatusOK {
		t.Fatalf("a second park: %d", w.Code)
	}
}
