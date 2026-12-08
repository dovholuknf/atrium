//go:build integration

package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// taskRoom is a room with an orchestrator holding two notices, a worker, and on other rooms the cards tagged
// atrium:everywhere it lists.
type taskRoom struct {
	mu    sync.Mutex
	asked []string
	read  map[string]string
	every []map[string]any
}

func (b *taskRoom) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, r.Method+" "+r.URL.Path)
	orch := map[string]any{"id": "c1", "wire_name": "orch", "status": "needs-input",
		"seen": map[string]any{"unseen": true, "open_questions": []string{"land sa21 first?"}, "answered": false}}
	worker := map[string]any{"id": "c2", "wire_name": "sa25", "status": "running"}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/tasks":
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []any{orch, worker}})
	case "/v1/tasks/c1":
		_ = json.NewEncoder(w).Encode(orch)
	case "/v1/tasks/c2":
		_ = json.NewEncoder(w).Encode(worker)
	case "/v1/tasks/c1/events", "/v1/tasks/c2/events":
		_ = json.NewEncoder(w).Encode(map[string]any{"events": []any{
			map[string]any{"at": "t1", "kind": "notified", "payload": map[string]any{"held": true, "source": "silent-stop", "about": "sa25", "text": "sa25 stopped"}},
			map[string]any{"at": "t2", "kind": "status"},
			map[string]any{"at": "t2a", "kind": "notified", "payload": map[string]any{"by": "auto-context", "done": true}},
			map[string]any{"at": "t2b", "kind": "notified", "payload": "not an object"},
			map[string]any{"at": "t3", "kind": "notified", "payload": map[string]any{"held": true, "source": "fyi", "about": "sa25", "text": "halfway"}},
		}})
	case "/v1/tasks/c1/notices-read":
		_ = json.NewDecoder(r.Body).Decode(&b.read)
		_, _ = w.Write([]byte(`{}`))
	case "/v1/peers/rooms":
		_ = json.NewEncoder(w).Encode(map[string]any{"peers": b.every})
	case "/v1/peers/card":
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"card": "room-e~e1",
			"handle": r.URL.Query().Get("to"), "status": "running", "seen": map[string]any{"unseen": false}}})
	default:
		http.NotFound(w, r)
	}
}

func taskRoomUp(t *testing.T, b *taskRoom) {
	t.Helper()
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	loc := filepath.Join(t.TempDir(), "daemon.json")
	raw, _ := json.Marshal(map[string]any{"board": srv.URL, "pid": os.Getpid()})
	if err := os.WriteFile(loc, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATRIUM_LOCATION", loc)
	t.Setenv("ATRIUM_SHARED_LOCATION", "-")
	t.Setenv("ATRIUM_BOARD_URL", "")
	t.Setenv("ATRIUM_TASK_ID", "c1")
	t.Setenv("ATRIUM_AGENT_NAME", "orch")
	t.Setenv("ATRIUM_ROOM", "room-a")
}

// No card is this session's own: its seen block, its held notices, and reading them marks them read through the
// newest one handed back.
func TestTaskCommandReadsYourOwnCardAndItsNotices(t *testing.T) {
	b := &taskRoom{}
	taskRoomUp(t, b)
	out, err := runCmd(t, "task", "--notices")
	if err != nil {
		t.Fatalf("task: %v\n%s", err, out)
	}
	for _, want := range []string{"card    c1", "unseen  true", "open    land sa21 first?",
		"notice  t1 sa25 stopped", "notice  t3 fyi from sa25: halfway"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
	if strings.Contains(out, "t2a") || strings.Contains(out, "t2b") {
		t.Errorf("printed %q, want only the held notices", out)
	}
	if b.read["through"] != "t3" {
		t.Fatalf("notices-read got %v, want through t3", b.read)
	}
}

// Another card's notices are read and left unread.
func TestTaskCommandLeavesAnotherCardsNoticesUnread(t *testing.T) {
	b := &taskRoom{}
	taskRoomUp(t, b)
	out, err := runCmd(t, "task", "sa25", "--notices", "--json")
	if err != nil || !strings.Contains(out, `"card": "c2"`) || !strings.Contains(out, `"notices"`) {
		t.Fatalf("task sa25 printed %q (%v)", out, err)
	}
	if b.read != nil {
		t.Fatalf("another card's notices were marked read: %v", b.read)
	}
}

// No card and no identity is a sentence, and --url refuses what only this session's room can answer.
func TestTaskCommandRefusals(t *testing.T) {
	b := &taskRoom{}
	taskRoomUp(t, b)
	t.Setenv("ATRIUM_TASK_ID", "")
	t.Setenv("ATRIUM_AGENT_NAME", "")
	if _, err := runCmd(t, "task"); err == nil || !strings.Contains(err.Error(), "say which card") {
		t.Fatalf("no card and no identity answered %v", err)
	}
	if _, err := runCmd(t, "task", "sa25", "--notices", "--url", "http://127.0.0.1:1"); err == nil ||
		!strings.Contains(err.Error(), "leave out --events") {
		t.Fatalf("--url with --notices answered %v", err)
	}
}

// A bare name this room does not hold falls through to the one everywhere card on another room it names, and two
// holders are both named.
func TestTaskCommandFallsThroughToAnEverywhereCard(t *testing.T) {
	b := &taskRoom{every: []map[string]any{{"handle": "atrium-1@room-e", "alias": "help", "everywhere": true}}}
	taskRoomUp(t, b)
	out, err := runCmd(t, "task", "@help")
	if err != nil || !strings.Contains(out, "handle  atrium-1@room-e") || !strings.Contains(out, "unseen  false") {
		t.Fatalf("task @help printed %q (%v)", out, err)
	}
	b.every = append(b.every, map[string]any{"handle": "atrium-2@room-f", "alias": "help", "everywhere": true})
	if _, err := runCmd(t, "task", "help"); err == nil || !strings.Contains(err.Error(), "atrium-2@room-f") {
		t.Fatalf("two holders answered %v", err)
	}
	b.every = nil
	if _, err := runCmd(t, "task", "nobody"); err == nil || strings.Contains(err.Error(), "more than one") {
		t.Fatalf("a miss answered %v", err)
	}
}
