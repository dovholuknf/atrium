//go:build integration

package daemon

import (
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/store"
)

const outsideConv = "34f5e0ba-1af5-4164-9ec4-1bddb509d827"

func outsideCard(t *testing.T, d *Daemon, cwd, runner string, pid int) *store.Task {
	t.Helper()
	if err := d.onSession(SessionEvent{Agent: "test-agent", NameSource: store.NameFromDir, Event: "start", Cwd: cwd,
		PID: pid, Resume: outsideConv, Runner: runner}); err != nil {
		t.Fatal(err)
	}
	card, err := d.st.GetByResumeID(outsideConv)
	if err != nil {
		t.Fatal(err)
	}
	return card
}

func postResume(d *Daemon, id, query string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.ap.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/tasks/"+id+"/resume"+query, nil))
	return w
}

// Point 20: adopting a session its own hooks already gave a card starts onto that card.
func TestAdoptTakesTheCardItsHooksMade(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	h, cwd := "stays", t.TempDir()
	cmd, args := "sh", []string{"-s", "{resume}"}
	if runtime.GOOS == "windows" {
		cmd, args = "cmd.exe", []string{"/k", "rem", "{resume}"}
	}
	if _, err := d.st.SaveHarness(store.Harness{ID: h, Label: h, Enabled: true, Cmd: cmd, LaunchMode: store.LaunchPTY,
		ResumeArgs: args}); err != nil {
		t.Fatal(err)
	}
	card := outsideCard(t, d, cwd, h, deadPID(t))
	got, err := d.Launch(shared.LaunchRequest{Harness: h, Cwd: cwd, Resume: outsideConv, Title: "say hi"})
	if err != nil {
		t.Fatalf("adopt was refused: %v", err)
	}
	t.Cleanup(func() { _ = d.StopRunner(got.ID) })
	if got.ID != card.ID {
		t.Fatalf("adopt made card %s, want the hooks' own card %s", got.ID, card.ID)
	}
}

// Point 20: a session that still runs outside is never ended by an adopt, however its folder is spelled.
func TestAdoptOfALiveOutsideSessionSaysToQuitItFirst(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	card := outsideCard(t, d, "D:/atrium/home/agents/test-agent", "claude", os.Getpid())
	for _, cwd := range []string{"D:/atrium/home/agents/test-agent", `d:\Atrium\Home\agents\test-agent`} {
		_, err := d.Launch(shared.LaunchRequest{Harness: "claude", Cwd: cwd, Resume: outsideConv})
		if err == nil || !strings.Contains(err.Error(), "quit it there first") {
			t.Fatalf("adopt from %s answered %v", cwd, err)
		}
	}
	if w := postResume(d, card.ID, "?quit=1"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "quit it there first") {
		t.Fatalf("resume here answered %d %s", w.Code, w.Body)
	}
}

// Point 23: a card whose outside session is gone does not hold its folder.
func TestAGoneOutsideSessionDoesNotHoldItsFolder(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	h, cwd := slowHarness(t, d), t.TempDir()
	old := outsideCard(t, d, cwd, h, deadPID(t))
	got, err := d.Launch(shared.LaunchRequest{Harness: h, Cwd: cwd})
	if err != nil {
		t.Fatalf("the folder is still held: %v", err)
	}
	t.Cleanup(func() { _ = d.StopRunner(got.ID) })
	if got.ID == old.ID {
		t.Fatal("a fresh launch took the old session's card")
	}
}

// Point 23: a claude opened and quit with nothing said leaves no card. One with a conversation keeps its card.
func TestAnOutsideSessionWithNothingSaidLeavesNoCard(t *testing.T) {
	t.Parallel()
	for name, written := range map[string]bool{"nothing said": false, "a conversation": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := testDaemon(t)
			cwd := t.TempDir()
			pid := deadPID(t)
			card := outsideCard(t, d, cwd, "claude", pid)
			if err := d.onSession(SessionEvent{Agent: "test-agent", NameSource: store.NameFromDir, Event: "end", Cwd: cwd,
				PID: pid, Resume: outsideConv, Resumable: &written, Reason: "prompt_input_exit"}); err != nil {
				t.Fatal(err)
			}
			got, err := d.st.Get(card.ID)
			if err != nil {
				t.Fatal(err)
			}
			if (got.ArchivedAt == nil) != written {
				t.Fatalf("written %v, archived at %v", written, got.ArchivedAt)
			}
			w := httptest.NewRecorder()
			d.ap.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/tasks", nil))
			if strings.Contains(w.Body.String(), `"outside":true`) != written {
				t.Fatalf("written %v, the list answered %s", written, w.Body)
			}
		})
	}
}

// Point 23: the same when the terminal was closed and no end was reported.
func TestTheReaperDropsAnOutsideSessionWithNothingSaid(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	card := outsideCard(t, d, t.TempDir(), "claude", deadPID(t))
	if err := d.reapOnce(); err != nil {
		t.Fatal(err)
	}
	if got, err := d.st.Get(card.ID); err != nil || got.ArchivedAt == nil {
		t.Fatalf("the empty session kept its card: %+v, %v", got, err)
	}
}

// Point 24: a resume asked for by name never becomes a new conversation.
func TestResumeOfAMissingConversationIsRefused(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	card := outsideCard(t, d, t.TempDir(), "claude", deadPID(t))
	w := postResume(d, card.ID, "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "nothing is saved") {
		t.Fatalf("resume answered %d %s", w.Code, w.Body)
	}
	if got, _ := d.st.Get(card.ID); got.ResumeID != outsideConv {
		t.Fatalf("the refusal changed the conversation to %q", got.ResumeID)
	}
}
