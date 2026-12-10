//go:build integration

package api

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

// manyCards is a room like claude-room-e: n cards, each in its own directory with a file two folders down.
func manyCards(t *testing.T, n int) (*Server, []*store.Task) {
	st := openMigrated(t)
	base := t.TempDir()
	var tasks []*store.Task
	for i := 0; i < n; i++ {
		dir := filepath.Join(base, "cards", "c"+strconv.Itoa(i), "work")
		if err := os.MkdirAll(filepath.Join(dir, "internal", "api"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "internal", "api", "x.go"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		task, _, err := st.Register(store.Observed{
			WireName: "c" + strconv.Itoa(i), Worktree: filepath.ToSlash(dir), Runner: "claude",
		})
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, task)
	}
	return New(st), tasks
}

// A row holding one absolute path sends the path and one token per folder above its file. It took 250 ms on a room
// with 35 cards, where every token resolved every open root again. The work is counted rather than timed, so a loaded
// merge room cannot fail it: one ask for the open roots a probe, each root resolved once, none again while fresh.
func TestAProbeIsFastOnARoomWithManyCards(t *testing.T) {
	s, tasks := manyCards(t, 40)
	p := tasks[5].Worktree + "/internal/api/x.go"
	toks := []string{p}
	for i := 3; i < len(p); i++ {
		if p[i] == '/' && p[i-1] != '/' {
			toks = append(toks, p[:i])
		}
	}
	// Every card's folder in open_paths, so the probe has as many roots to resolve as a room has cards.
	var open []string
	for _, task := range tasks {
		open = append(open, task.Worktree)
	}
	if err := s.st.SetSetting(SettingOpenPaths, strings.Join(open, ";")); err != nil {
		t.Fatal(err)
	}
	want := len(probed(t, s, tasks[5].ID, toks))
	if want < 2 {
		t.Fatalf("only %d of %d tokens came back", want, len(toks))
	}
	roots := len(open)
	if s.rootMemo.calls != 1 || s.rootMemo.resolved > roots {
		t.Fatalf("a probe of %d tokens asked for the open roots %d times and resolved %d roots of %d",
			len(toks), s.rootMemo.calls, s.rootMemo.resolved, roots)
	}
	first := s.rootMemo.resolved
	if got := probed(t, s, tasks[5].ID, toks); len(got) != want {
		t.Fatalf("%d tokens came back, then %d", want, len(got))
	}
	if s.rootMemo.calls != 2 || s.rootMemo.resolved != first {
		t.Fatalf("a second probe asked %d times in all and resolved %d roots again", s.rootMemo.calls, s.rootMemo.resolved-first)
	}
}
