//go:build integration

package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloseAnswersMatchTheFlagsToTheAskedWorktrees(t *testing.T) {
	asks := []closeAskOut{{Seq: 1, Path: "D:/wt/o/r/a"}, {Seq: 5, Path: "D:/wt/o/r/b"}}

	got, missing, err := closeAnswers(asks, []string{"1"}, []string{`D:\wt\o\r\b\`}, nil)
	if err != nil || got["1"] != "keep" || got["5"] != "stash" || len(missing) != 0 {
		t.Fatalf("%v %v %v", got, missing, err)
	}
	got, missing, err = closeAnswers(asks, nil, nil, []string{"all"})
	if err != nil || got["1"] != "delete" || got["5"] != "delete" || len(missing) != 0 {
		t.Fatalf("all: %v %v %v", got, missing, err)
	}
	_, missing, err = closeAnswers(asks, []string{"5"}, nil, nil)
	if err != nil || strings.Join(missing, ",") != "D:/wt/o/r/a" {
		t.Fatalf("missing: %v %v", missing, err)
	}
	if _, _, err := closeAnswers(asks, []string{"9"}, nil, nil); err == nil {
		t.Error("a flag naming no asked worktree was taken")
	}
	if _, _, err := closeAnswers(asks, []string{"1"}, nil, []string{"all"}); err == nil {
		t.Error("a worktree told keep and delete was taken")
	}
}

func TestCloseWithNoAnswerStashesWhenTheRoomCanAndKeepsWhenItCannot(t *testing.T) {
	if got := defaultCloseAnswer(true); got != "stash" {
		t.Errorf("a room that can stash defaulted to %q", got)
	}
	if got := defaultCloseAnswer(false); got != "keep" {
		t.Errorf("a room that cannot stash defaulted to %q", got)
	}
	for _, can := range []bool{true, false} {
		if defaultCloseAnswer(can) == "delete" {
			t.Error("delete was a default")
		}
	}
}

func TestCloseYesKeepsTheHubBranchAndStashesTheWorktree(t *testing.T) {
	var sent map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"card":"c1","can_stash":true,"asks":[
				{"seq":2,"path":"/wt/a","branch":"claude/x","dirty":1},
				{"seq":3,"path":"github/o/r","branch":"claude/x","hub":true}]}`))
			return
		}
		var in struct {
			Answers map[string]string `json:"answers"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		sent = in.Answers
		if sent["3"] == "stash" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"a branch on the hub is kept or deleted, not stashed"}`))
			return
		}
		_, _ = w.Write([]byte(`{"card":"c1","closed":true}`))
	}))
	defer srv.Close()
	if _, err := stdoutOf(t, func() error { return closeCardCmd("c1", closeOpts{boardURL: srv.URL, yes: true}) }); err != nil {
		t.Fatal(err)
	}
	if sent["2"] != "stash" || sent["3"] != "keep" {
		t.Fatalf("answers %v, want the worktree stashed and the hub branch kept", sent)
	}
}
