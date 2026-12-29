package roommove

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRunRefusesBeforeItAsksAnyRoom(t *testing.T) {
	for _, o := range []Opts{{From: "a"}, {To: "a"}, {From: "a", To: "a"}} {
		if err := Run(io.Discard, "c1", o); err == nil {
			t.Errorf("%+v moved", o)
		}
	}
}

func TestARecordComesBackAtTheStepItWasSavedAt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	r := &Record{ID: NewID(), Card: "c1", From: "a", To: "b"}
	if err := r.save(stepParked); err != nil {
		t.Fatal(err)
	}
	got, err := Load(r.ID)
	if err != nil || got.Step != stepParked || got.Card != "c1" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := Load("mv-none"); err == nil {
		t.Fatal("loaded a move that was never saved")
	}
}

// A move that follows a written handoff starts a fresh conversation and prompts it to read the handoff back, as the
// new context does, and a move with no handoff still resumes the old one.
func TestAMoveAfterAWrittenHandoffLaunchesFreshWithThePrompt(t *testing.T) {
	for _, c := range []struct {
		name      string
		capture   map[string]any
		wantFresh bool
	}{
		{"written", map[string]any{"ok": true, "file": "HANDOFF.c1.md"}, true},
		{"no runner and none on disk", map[string]any{"ok": true, "file": "HANDOFF.c1.md", "skipped": "no runner"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("USERPROFILE", t.TempDir())
			var mu sync.Mutex
			var bundleFresh bool
			var launch map[string]any
			reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
			a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in map[string]any
				_ = json.NewDecoder(r.Body).Decode(&in)
				switch r.URL.Path {
				case "/v1/tasks/c1":
					reply(w, map[string]any{"id": "c1", "runner": "claude", "worktree": "/old"})
				case "/v1/move/check":
					reply(w, map[string]any{"ok": true})
				case "/v1/move/capture":
					reply(w, c.capture)
				case "/v1/move/gitpack":
					reply(w, map[string]any{"branch": "b", "tip": "abc", "origin": "https://github.com/o/r.git"})
				case "/v1/move/bundle":
					mu.Lock()
					bundleFresh, _ = in["fresh"].(bool)
					mu.Unlock()
					reply(w, map[string]any{"conversation": "old-conv"})
				default:
					reply(w, map[string]any{})
				}
			}))
			defer a.Close()
			b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/harnesses":
					reply(w, map[string]any{"harnesses": []map[string]any{{"id": "claude", "enabled": true}}})
				case "/v1/move/worktree":
					reply(w, map[string]any{"cwd": "/new", "created": true})
				case "/v1/launch":
					mu.Lock()
					_ = json.NewDecoder(r.Body).Decode(&launch)
					mu.Unlock()
					reply(w, map[string]any{"id": "n1"})
				case "/v1/tasks/n1":
					reply(w, map[string]any{"status": "running", "pid": 7})
				case "/v1/move/queue":
					reply(w, map[string]any{"queue": []any{}})
				default:
					reply(w, map[string]any{})
				}
			}))
			defer b.Close()
			err := Run(io.Discard, "c1", Opts{From: "a", To: "b", FromURL: a.URL, ToURL: b.URL,
				Repo: "github.com/o/r", Wait: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			resume, _ := launch["resume"].(string)
			prompt, _ := launch["prompt"].(string)
			if c.wantFresh {
				if !bundleFresh || resume != "" || !strings.Contains(prompt, "Read HANDOFF.*.md") {
					t.Fatalf("fresh %v resume %q prompt %q", bundleFresh, resume, prompt)
				}
			} else if bundleFresh || resume != "old-conv" || prompt != "" {
				t.Fatalf("fresh %v resume %q prompt %q", bundleFresh, resume, prompt)
			}
		})
	}
}

func TestACheckRefusesWhatTheMoveWouldAndFreezesNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		pre  map[string]any
		repo string
		want string
	}{
		{"dirty", map[string]any{"failures": []string{"dirty: 2 files. pass --wip to commit them"}, "origin": "https://github.com/o/r.git"}, "", "--wip"},
		{"no origin", map[string]any{"origin": ""}, "", "--repo"},
		{"no origin with a repo", map[string]any{"origin": ""}, "github.com/o/r", ""},
		{"no worktree", map[string]any{"skipped": "not a git worktree"}, "github.com/o/r", "has to be in a git worktree"},
		{"a room with no precheck", nil, "", "cannot check"},
		{"clean", map[string]any{"origin": "https://github.com/o/r.git"}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/v1/tasks/c1":
					reply(w, map[string]any{"id": "c1", "runner": "claude"})
				case r.URL.Path == "/v1/harnesses":
					reply(w, map[string]any{"harnesses": []map[string]any{{"id": "claude", "enabled": true}}})
				case r.URL.Path == "/v1/move/precheck" && c.pre != nil:
					reply(w, c.pre)
				case r.URL.Path == "/v1/move/precheck":
					http.NotFound(w, r)
				default:
					t.Errorf("a check asked for %s", r.URL.Path)
				}
			}))
			defer s.Close()
			err := Run(io.Discard, "c1", Opts{From: "a", To: "b", FromURL: s.URL, ToURL: s.URL, Repo: c.repo, Check: true})
			if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}
