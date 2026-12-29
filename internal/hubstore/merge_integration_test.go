//go:build integration

package hubstore

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const mqRepo = "github.com/dovholuknf/atrium"

func mqAsk(t *testing.T, s *Store, branch, sha string) MergeRequest {
	t.Helper()
	m, existing, err := s.MergeAsked(MergeAsk{Repo: mqRepo, Branch: branch, SHA: sha, Requester: "w1", RequesterRoom: "ROOM-E"})
	if err != nil || existing {
		t.Fatalf("ask %s: %+v %v %v", branch, m, existing, err)
	}
	return m
}

func TestMergeAskedQueuesInOrderAndAnswersTheOpenRequestAgain(t *testing.T) {
	s := open(t)
	a := mqAsk(t, s, "claude/a", "aaaaaaa1")
	b := mqAsk(t, s, "claude/b", "bbbbbbb1")
	if a.N != 1 || b.N != 2 || a.State != MergeQueued || a.RequesterRoom != "room-e" || a.AskedAt == "" {
		t.Fatalf("rows: %+v %+v", a, b)
	}
	again, existing, err := s.MergeAsked(MergeAsk{Repo: mqRepo, Branch: "claude/a", SHA: "aaaaaaa1"})
	if err != nil || !existing || again.N != 1 {
		t.Fatalf("again: %+v %v %v", again, existing, err)
	}
	if _, _, err := s.MergeAsked(MergeAsk{Repo: mqRepo, Branch: "claude/a", SHA: "ccccccc1"}); !IsRefusal(err) ||
		!strings.Contains(err.Error(), "cancel it first") {
		t.Fatalf("another sha while open: %v", err)
	}
	next, ok, err := s.MergeNext(mqRepo)
	if err != nil || !ok || next.N != 1 {
		t.Fatalf("next: %+v %v %v", next, ok, err)
	}
}

func TestMergeAskedRefusesWhatTheQueueDoesNotMerge(t *testing.T) {
	s := open(t)
	for name, a := range map[string]MergeAsk{
		"claude/main": {Repo: mqRepo, Branch: "claude/main", SHA: "aaaaaaa"},
		"main":        {Repo: mqRepo, Branch: "main", SHA: "aaaaaaa"},
		"repo":        {Repo: "atrium", Branch: "claude/a", SHA: "aaaaaaa"},
		"sha":         {Repo: mqRepo, Branch: "claude/a", SHA: "xyz"},
		"spaces":      {Repo: mqRepo, Branch: "claude/a b", SHA: "aaaaaaa"},
		"continues":   {Repo: mqRepo, Branch: "claude/a", SHA: "aaaaaaa", Continues: 9},
	} {
		if _, _, err := s.MergeAsked(a); !IsRefusal(err) {
			t.Errorf("%s: want a refusal, got %v", name, err)
		}
	}
}

func TestMergeNextRunsOneAtATimeAndAMergersRequestFirst(t *testing.T) {
	s := open(t)
	a := mqAsk(t, s, "claude/a", "aaaaaaa1")
	mqAsk(t, s, "claude/b", "bbbbbbb1")
	if _, err := s.MergeMove(MergeStep{N: a.N, From: MergeQueued, To: MergeMerging, Base: "0000000"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.MergeNext(mqRepo); err != nil || ok {
		t.Fatalf("a merge is running and next answered one: %v %v", ok, err)
	}
	if repos, _ := s.MergeRepos(); len(repos) != 1 || repos[0] != MergeRepoName(mqRepo) {
		t.Fatalf("repos: %v", repos)
	}
	c, err := s.MergeMove(MergeStep{N: a.N, To: MergeConflict, Reason: "conflict in a.go", Merger: "room-e~m1"})
	if err != nil || c.State != MergeConflict || c.Merger != "room-e~m1" || c.EndedAt != "" {
		t.Fatalf("conflict: %+v %v", c, err)
	}
	fix, _, err := s.MergeAsked(MergeAsk{Repo: mqRepo, Branch: "claude/merge-1", SHA: "ddddddd1", Continues: a.N})
	if err != nil || !fix.Head || fix.Continues != a.N {
		t.Fatalf("merger's request: %+v %v", fix, err)
	}
	next, ok, err := s.MergeNext(mqRepo)
	if err != nil || !ok || next.N != fix.N {
		t.Fatalf("the merger's request goes first: %+v %v %v", next, ok, err)
	}
}

func TestMergeMoveFollowsTheTableAndNeverLeavesAnEnd(t *testing.T) {
	s := open(t)
	a := mqAsk(t, s, "claude/a", "aaaaaaa1")
	if _, err := s.MergeMove(MergeStep{N: a.N, To: MergeLanded}); !errors.Is(err, ErrMergeMove) || !IsRefusal(err) {
		t.Fatalf("queued to landed: %v", err)
	}
	if _, err := s.MergeMove(MergeStep{N: 99, To: MergeMerging}); !errors.Is(err, ErrMergeNotFound) {
		t.Fatalf("missing: %v", err)
	}
	_, _ = s.MergeMove(MergeStep{N: a.N, To: MergeMerging, Base: "0000000"})
	m, err := s.MergeMove(MergeStep{N: a.N, To: MergeTesting, Candidate: "1111111", Room: "ROOM-E"})
	if err != nil || m.Candidate != "1111111" || m.Room != "room-e" || m.StartedAt == "" {
		t.Fatalf("testing: %+v %v", m, err)
	}
	if _, err := s.MergeMove(MergeStep{N: a.N, From: MergeMerging, To: MergeLanded}); !errors.Is(err, ErrMergeMove) {
		t.Fatalf("a stale from: %v", err)
	}
	r, err := s.MergeMove(MergeStep{N: a.N, To: MergeQueued, Reason: "claude/main moved"})
	if err != nil || r.Retries != 1 || r.Candidate != "" || r.StartedAt != "" || r.EndedAt != "" {
		t.Fatalf("requeue: %+v %v", r, err)
	}
	_, _ = s.MergeMove(MergeStep{N: a.N, To: MergeMerging, Base: "2222222"})
	_, _ = s.MergeMove(MergeStep{N: a.N, To: MergeTesting, Candidate: "3333333"})
	red, err := s.MergeMove(MergeStep{N: a.N, To: MergeRed, Failing: []string{"TestA", "TestB"}, Output: "--- FAIL: TestA\n"})
	if err != nil || red.TestedAt == "" || red.EndedAt == "" || len(red.Failing) != 2 {
		t.Fatalf("red: %+v %v", red, err)
	}
	for _, to := range []string{MergeQueued, MergeMerging, MergeLanded, MergeCancelled} {
		if _, err := s.MergeMove(MergeStep{N: a.N, To: to}); !errors.Is(err, ErrMergeMove) {
			t.Errorf("red to %s: %v", to, err)
		}
	}
	if _, existing, err := s.MergeAsked(MergeAsk{Repo: mqRepo, Branch: "claude/a", SHA: "eeeeeee1"}); err != nil || existing {
		t.Fatalf("a branch whose request ended can ask again: %v %v", existing, err)
	}
}

func TestMergeListKeepsTheOutputOutUnlessAskedAndPutsOpenFirst(t *testing.T) {
	s := open(t)
	a := mqAsk(t, s, "claude/a", "aaaaaaa1")
	mqAsk(t, s, "claude/b", "bbbbbbb1")
	_, _ = s.MergeMove(MergeStep{N: a.N, To: MergeMerging, Base: "0000000"})
	_, _ = s.MergeMove(MergeStep{N: a.N, To: MergeTesting, Candidate: "1111111"})
	_, _ = s.MergeMove(MergeStep{N: a.N, To: MergeLanded, Landed: "1111111", Output: "ok\n"})
	mqAsk(t, s, "claude/c", "ccccccc1")
	got, err := s.MergeList(MergeFilter{Repo: mqRepo})
	if err != nil || len(got) != 3 || got[0].Branch != "claude/c" || got[1].Branch != "claude/b" || got[2].Output != "" {
		t.Fatalf("list: %+v %v", got, err)
	}
	open, _ := s.MergeList(MergeFilter{Open: true})
	if len(open) != 2 {
		t.Fatalf("open: %+v", open)
	}
	full, _ := s.MergeList(MergeFilter{Branch: "claude/a", Output: true})
	if len(full) != 1 || full[0].Output != "ok\n" {
		t.Fatalf("with output: %+v", full)
	}
}

func TestSetMergeRoomTakesOnlyARoomTheHubHas(t *testing.T) {
	s := open(t)
	if err := s.SetMergeRoom("nowhere"); !IsRefusal(err) {
		t.Fatalf("unknown room: %v", err)
	}
	added(t, s, "ROOM-E")
	if err := s.SetMergeRoom("ROOM-E"); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.MergeRoom(); r != "room-e" {
		t.Fatalf("room: %q", r)
	}
	if err := s.SetMergeRoom(""); err != nil {
		t.Fatal(err)
	}
}

func TestMergeSetMergerOnlyOnAConflict(t *testing.T) {
	s := open(t)
	a := mqAsk(t, s, "claude/a", "aaaaaaa1")
	if _, err := s.MergeSetMerger(a.N, "m1@room-e"); !errors.Is(err, ErrMergeMove) {
		t.Fatalf("queued: %v", err)
	}
	_, _ = s.MergeMove(MergeStep{N: a.N, To: MergeMerging})
	_, _ = s.MergeMove(MergeStep{N: a.N, To: MergeConflict, Reason: "conflicts in x"})
	m, err := s.MergeSetMerger(a.N, "m1@room-e")
	if err != nil || m.Merger != "m1@room-e" || m.State != MergeConflict {
		t.Fatalf("set: %+v %v", m, err)
	}
}

func TestMergeLandAddCarriesEachLandedRequestOnce(t *testing.T) {
	s := open(t)
	land := func(m MergeRequest, candidate string) {
		t.Helper()
		_, _ = s.MergeMove(MergeStep{N: m.N, To: MergeMerging})
		if _, err := s.MergeMove(MergeStep{N: m.N, To: MergeLanded, Candidate: candidate, Landed: "abcdef1"}); err != nil {
			t.Fatal(err)
		}
	}
	a, b, c := mqAsk(t, s, "claude/a", "aaaaaaa1"), mqAsk(t, s, "claude/b", "bbbbbbb1"), mqAsk(t, s, "claude/c", "ccccccc1")
	land(a, "abcdef1")
	land(b, "abcdef1")
	land(mqAsk(t, s, "claude/in", "ddddddd1"), "")
	got, err := s.MergeUnlanded(mqRepo)
	if err != nil || len(got) != 2 || got[0].N != a.N || got[1].N != b.N {
		t.Fatalf("unlanded: %+v %v", got, err)
	}
	if counts, err := s.MergeUnlandedCounts(); err != nil || counts[MergeRepoName(mqRepo)] != 2 || len(counts) != 1 {
		t.Fatalf("counts: %v %v", counts, err)
	}
	n, err := s.MergeLandNext()
	if err != nil || n != 1 {
		t.Fatalf("next: %d %v", n, err)
	}
	l := MergeLand{N: n, Repo: mqRepo, Commit: "1234567", MainBefore: "2345678", ClaudeBefore: "3456789", By: "operator"}
	if _, err := s.MergeLandAdd(MergeLand{N: n, Repo: mqRepo, Commit: "1234567", MainBefore: "2345678", ClaudeBefore: "3456789",
		Requests: []int64{a.N, c.N}}); !IsRefusal(err) {
		t.Fatalf("a queued request in a land: %v", err)
	}
	if got, _ := s.MergeUnlanded(mqRepo); len(got) != 2 {
		t.Fatalf("a refused land marked requests: %+v", got)
	}
	l.Requests = []int64{a.N, b.N}
	if _, err := s.MergeLandAdd(l); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.MergeUnlanded(mqRepo); len(got) != 0 {
		t.Fatalf("still unlanded: %+v", got)
	}
	if m, _ := s.MergeGet(a.N); m.LandN != n {
		t.Fatalf("land_n: %+v", m)
	}
	lands, err := s.MergeLands(mqRepo, 0)
	if err != nil || len(lands) != 1 || len(lands[0].Requests) != 2 || lands[0].Commit != "1234567" || lands[0].At == "" {
		t.Fatalf("lands: %+v %v", lands, err)
	}
	l.N = 2
	if _, err := s.MergeLandAdd(l); !IsRefusal(err) {
		t.Fatalf("a request carried twice: %v", err)
	}
}

func TestLandingsAtOneClockReadingEndInOrder(t *testing.T) {
	s := open(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return now }
	last := ""
	for i, branch := range []string{"claude/a", "claude/b", "claude/c"} {
		if i == 2 {
			now = now.Add(-time.Second)
		}
		m := mqAsk(t, s, branch, "aaaaaaa1")
		if _, err := s.MergeMove(MergeStep{N: m.N, To: MergeMerging}); err != nil {
			t.Fatal(err)
		}
		m, err := s.MergeMove(MergeStep{N: m.N, To: MergeLanded})
		if err != nil || m.EndedAt <= last {
			t.Fatalf("%s ended %q after %q: %v", branch, m.EndedAt, last, err)
		}
		last = m.EndedAt
	}
}
