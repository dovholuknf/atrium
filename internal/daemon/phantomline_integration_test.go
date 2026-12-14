//go:build integration

package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Eleven characters tracked on the line while the prompt on screen is empty held a say for forty minutes. The screen
// wins once the terminal has settled.
func TestATrackedLineOverAnEmptyPromptOnScreenOpensTheGate(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	_, r := runningCard(t, d, idleFrame, time.Minute)
	r.typeMu.Lock()
	for _, c := range "hello world" {
		r.line.add(c)
	}
	r.typeMu.Unlock()
	if r.peerGateOpen() {
		t.Fatal("the gate was open before the screen was read")
	}

	if err := d.watchLooksIdle(time.Now()); err != nil {
		t.Fatal(err)
	}
	if !r.peerGateOpen() {
		t.Fatalf("the gate stayed shut over an empty prompt: %+v", r.typing())
	}
	if n := r.typing().Count; n != 0 {
		t.Fatalf("the tracked line kept %d chars", n)
	}
}

func TestATrackedLineBesideTextOnScreenStaysHeld(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	frame := "\x1b[H\x1b[2J✻ Crunched for 1m 0s\r\n\r\n" + frameRule + "\r\n❯ hello world\r\n" + frameRule +
		"\r\n  ⏵⏵ auto mode on (shift+tab to cycle) · ← for agents\r\n"
	_, r := runningCard(t, d, frame, time.Minute)
	r.typeMu.Lock()
	for _, c := range "hello world" {
		r.line.add(c)
	}
	r.typeMu.Unlock()

	if err := d.watchLooksIdle(time.Now()); err != nil {
		t.Fatal(err)
	}
	if r.peerGateOpen() {
		t.Fatal("the gate opened over text that is on the screen")
	}
}

// Claude's empty prompt as it draws it: a no-break space after the mark and the dim suggestion in the input.
const emptyPromptWithSuggestion = "\x1b[H\x1b[2J✻ Crunched for 1m 0s\r\n\r\n" + frameRule + "\r\n❯ \x1b[7mT\x1b[27m\x1b[2mry " +
	"\"fix lint errors\"\x1b[22m\r\n" + frameRule + "\r\n  ⏵⏵ auto mode on (shift+tab to cycle) · ← for agents\r\n"

// A say held behind 44 tracked characters over a prompt that is visibly empty went in only on the reaper's tick, about
// a minute later. The retry reads the screen itself, so the first retry after the line went quiet delivers it.
func TestAHeldSayOverAnEmptyLookingPromptGoesInOnTheRetry(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, r := runningCard(t, d, emptyPromptWithSuggestion, time.Minute)
	d.act.set(task.ID, ActivityIdle, "")
	t.Cleanup(func() { d.pending.stopAll() })
	r.typeMu.Lock()
	for _, c := range "please look at the approval queue page again" {
		r.line.add(c)
	}
	r.lastTyped = time.Now().Add(-time.Minute)
	r.typeMu.Unlock()
	r.lastOut.Store(time.Now().Add(-30 * time.Second).UnixNano())
	if n := r.typing().Count; n != 37 {
		t.Fatalf("count = %d, want the 37 marks of the 44 characters", n)
	}

	m, err := d.st.QueueFromPeer(task.ID, "the queue is ready", "orchestrator")
	if err != nil {
		t.Fatal(err)
	}
	d.deferPeerInjection(task.ID, m.ID, "orchestrator", "the queue is ready", "", false)
	d.pending.attempt(task.ID)

	if got := r.pty.(*fakePTY).written(); !strings.Contains(got, "the queue is ready") {
		t.Fatalf("the say stayed held over an empty prompt: %q, %+v", got, r.typing())
	}
}

// The board's readout reads the screen too, so it never shows a count over a prompt that is visibly empty.
func TestTheReadoutOverAnEmptyLookingPromptCountsNothing(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, r := runningCard(t, d, emptyPromptWithSuggestion, time.Minute)
	r.typeMu.Lock()
	for _, c := range "a part written line" {
		r.line.add(c)
	}
	r.lastTyped = time.Now().Add(-time.Minute)
	r.typeMu.Unlock()
	r.lastOut.Store(time.Now().Add(-30 * time.Second).UnixNano())

	req := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+task.ID+"/typing", nil)
	req.SetPathValue("id", task.ID)
	w := httptest.NewRecorder()
	d.handleTypingState(w, req)
	var s typingState
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Count != 0 || !s.Open {
		t.Fatalf("the readout counts a line the screen shows empty: %+v", s)
	}
}

// A line typed a moment ago is not read off the screen yet: its echo may still be on the way.
func TestALineTypedJustNowOverAnEmptyPromptStaysHeld(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, r := runningCard(t, d, emptyPromptWithSuggestion, time.Minute)
	r.noteOperatorTyped([]byte("half a command"))

	req := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+task.ID+"/typing", nil)
	req.SetPathValue("id", task.ID)
	w := httptest.NewRecorder()
	d.handleTypingState(w, req)
	var s typingState
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Count != 12 || s.Open {
		t.Fatalf("a line typed just now was read off the screen: %+v", s)
	}
}

// A runner that lags draws a typed draft long after the keys landed. Quiet and an empty looking screen in that gap is
// not proof the line is empty: the draft was taken as empty and a say was typed into it.
func TestADraftTheLaggingRunnerHasNotDrawnYetStaysHeld(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	_, r := runningCard(t, d, emptyPromptWithSuggestion, time.Minute)
	r.typeMu.Lock()
	for _, c := range "yes of course.\n2 not enough information\n3 " {
		r.line.add(c)
	}
	r.lastTyped = time.Now().Add(-10 * time.Second)
	r.typeMu.Unlock()

	if err := d.watchLooksIdle(time.Now()); err != nil {
		t.Fatal(err)
	}
	if r.peerGateOpen() {
		t.Fatal("the gate opened over a draft the screen has not drawn yet")
	}
}
