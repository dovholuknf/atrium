//go:build integration

package link

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func drainingRoom() *remembering {
	seen := time.Now()
	return &remembering{
		rooms: []Known{{Name: "testroom", Attached: true, Draining: true, FirstSeen: &seen, LastSeen: &seen}},
		cards: map[string][]CardState{},
	}
}

func postLaunch(t *testing.T, base, body, approval string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/launch", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if approval != "" {
		req.Header.Set(DrainApprovedHeader, approval)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

// A new launch on a draining room is refused with the room's name, the human's approval lets one through, and a launch
// onto a card the room already holds is never stopped.
func TestADrainingRoomRefusesANewLaunchUnlessApproved(t *testing.T) {
	var reached int
	front, _, done := pair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			reached++
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer done()
	front.Config.Handler.(*Proxy).SetInventory(drainingRoom())

	code, raw := postLaunch(t, front.URL, `{"harness":"claude"}`, "")
	if code != http.StatusConflict || !strings.Contains(raw, "testroom is draining") || reached != 0 {
		t.Fatalf("a new launch got %d %s, reached %d", code, raw, reached)
	}
	if code, raw = postLaunch(t, front.URL, `{"harness":"claude"}`, "yes"); code != http.StatusOK || reached != 1 {
		t.Fatalf("an approved launch got %d %s, reached %d", code, raw, reached)
	}
	if code, raw = postLaunch(t, front.URL, `{"task_id":"abc"}`, ""); code != http.StatusOK || reached != 2 {
		t.Fatalf("a resume of a card got %d %s, reached %d", code, raw, reached)
	}
	res, err := http.Post(front.URL+"/v1/tasks/abc/restart", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || reached != 3 {
		t.Fatalf("a restart got %d, reached %d", res.StatusCode, reached)
	}
}

// Room auto-picking never lands on a draining room.
func TestADrainingRoomIsNotPicked(t *testing.T) {
	a := &fakeRoom{name: "claude-room-e", host: "room-e", dirs: []string{dotagents}}
	b := &fakeRoom{name: "room-e-control", host: "room-e", dirs: []string{dotagents}}
	front, done := rooms(t, "room-e", a, b)
	defer done()
	seen := time.Now()
	px := front.Config.Handler.(*Proxy)
	px.SetInventory(&remembering{
		rooms: []Known{
			{Name: "claude-room-e", Attached: true, Draining: true, FirstSeen: &seen, LastSeen: &seen},
			{Name: "room-e-control", Attached: true, FirstSeen: &seen, LastSeen: &seen},
		},
		cards: map[string][]CardState{},
	})
	got := launch(t, front, inDir(dotagents))
	if got.Code != http.StatusOK || got.By != "room-e-control" || a.probes.Load() != 0 {
		t.Fatalf("the launch landed on %q (%d %s), a probed %d", got.By, got.Code, got.Error, a.probes.Load())
	}
	if !px.markedRooms()["claude-room-e"] {
		t.Fatal("the least-busy pickers would still take a draining room")
	}
}

// An agent's launch on a draining room is refused with a sentence that names the room.
func TestAnAgentLaunchOnADrainingRoomIsRefused(t *testing.T) {
	front, _, done := pair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer done()
	px := front.Config.Handler.(*Proxy)
	px.SetInventory(drainingRoom())
	c := &controlMCP{drained: px.drainWords}
	_, err := c.LaunchOnRoom(t.Context(), launchInput{}, "claude", "testroom", "testroom", "", "", "")
	if err == nil || !strings.Contains(err.Error(), "testroom is draining") {
		t.Fatalf("the launch was not refused: %v", err)
	}
}
