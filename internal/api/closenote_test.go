package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

func TestRemoveNoteSaysNothingForAFileInUse(t *testing.T) {
	err := errors.New("git worktree: error: failed to delete 'C:/cards/x/work': unlinkat C:/cards/x/work: " +
		"The process cannot access the file because it is being used by another process.")
	if got := removeNote("C:/cards/x/work", err); got != "" {
		t.Fatalf("a lock the retry handles raised %q", got)
	}
}

func TestRemoveNoteIsOneShortLineOtherwise(t *testing.T) {
	got := removeNote("C:/cards/x/work", errors.New("C:/cards/x/work is still a worktree of its repository"))
	if got == "" || strings.Count(got, "C:/cards") != 0 || strings.Contains(got, "\n") {
		t.Fatalf("not one short line without the path: %q", got)
	}
}

// An older room or script sends an agent launch with no end-of-life choice, and it launches as it did before.
func TestAnOldCallersLaunchWithNoEndOfLifeChoiceIsNotRefused(t *testing.T) {
	for _, b := range []string{`{"tags":["origin:agent","atrium:subagent"]}`, `{"tags":["origin:agent"],"lifetime":""}`} {
		called := false
		s := &Server{}
		rec := httptest.NewRecorder()
		s.launchWith(rec, httptest.NewRequest(http.MethodPost, "/v1/launch", strings.NewReader(b)),
			func([]byte) (*store.Task, error) { called = true; return nil, errors.New("reached the launcher") })
		if !called || strings.Contains(rec.Body.String(), "close_when_done") {
			t.Errorf("%s: called=%v code=%d body=%s", b, called, rec.Code, rec.Body)
		}
	}
}
