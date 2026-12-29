//go:build integration

package hubstore

import (
	"errors"
	"testing"
)

func TestRoleSetReplacesTheHolderButNotTesters(t *testing.T) {
	s := open(t)
	if _, rep, err := s.RoleSet(RoleOrchestrator, "ROOM-E", "c1", "operator"); err != nil || len(rep) != 0 {
		t.Fatalf("first: %v %v", rep, err)
	}
	h, rep, err := s.RoleSet(RoleOrchestrator, "room-e", "c2", "operator")
	if err != nil || len(rep) != 1 || rep[0].Card != "c1" || h.Card != "c2" || h.Room != "room-e" {
		t.Fatalf("replace: %+v %+v %v", h, rep, err)
	}
	if ok, _ := s.IsHolder(RoleOrchestrator, "room-e", "c1"); ok {
		t.Fatal("the replaced holder still holds it")
	}
	if ok, _ := s.IsHolder(RoleOrchestrator, "ROOM-E", "c2"); !ok {
		t.Fatal("the new holder does not hold it")
	}
	_, _, _ = s.RoleSet(RoleTester, "room-d", "t1", "orch")
	_, _, _ = s.RoleSet(RoleTester, "room-a", "t2", "orch")
	if got, _ := s.Roles(RoleTester); len(got) != 2 {
		t.Fatalf("testers: %+v", got)
	}
	if err := s.RoleClear(RoleOrchestrator, "room-e", "c2"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Roles(""); len(got) != 2 {
		t.Fatalf("all roles: %+v", got)
	}
}

func TestRoleSetRefusesWhatIsNotARole(t *testing.T) {
	s := open(t)
	if _, _, err := s.RoleSet("boss", "room-e", "c1", ""); !IsRefusal(err) {
		t.Fatalf("role: %v", err)
	}
	if _, _, err := s.RoleSet(RoleOrchestrator, "", "c1", ""); !IsRefusal(err) {
		t.Fatalf("room: %v", err)
	}
	if _, _, err := s.RoleSet(RoleMerger, "room-e", "c1", "operator"); !errors.Is(err, ErrMergerRetired) {
		t.Fatalf("merger: %v", err)
	}
}

func TestStageMovesForwardOnlyAndKeepsWhatItWasGiven(t *testing.T) {
	s := open(t)
	if _, err := s.FlowSetStage(FlowSet{ItemID: "nope", Stage: "idea"}); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("no item: %v", err)
	}
	_, _ = s.ItemFile(newItem("f-x", "fabric"))
	f, err := s.FlowSetStage(FlowSet{ItemID: "f-x", Stage: "implementing", By: "orch"})
	if err != nil || f.Stage != "implementing" {
		t.Fatalf("set: %+v %v", f, err)
	}
	f, err = s.FlowSetStage(FlowSet{ItemID: "f-x", Stage: "implemented", Branch: "claude/x", SHA: "abc1234", By: "w"})
	if err != nil || f.Branch != "claude/x" || f.SHA != "abc1234" {
		t.Fatalf("implemented: %+v %v", f, err)
	}
	f, err = s.FlowSetStage(FlowSet{ItemID: "f-x", Stage: "implemented", Note: "again"})
	if err != nil || f.Branch != "claude/x" || f.Note != "again" {
		t.Fatalf("same stage keeps the branch: %+v %v", f, err)
	}
	if _, err := s.FlowSetStage(FlowSet{ItemID: "f-x", Stage: "designed"}); !errors.Is(err, ErrStageBackwards) || !IsRefusal(err) {
		t.Fatalf("backwards: %v", err)
	}
	if _, err := s.FlowSetStage(FlowSet{ItemID: "f-x", Stage: "nonsense"}); !IsRefusal(err) {
		t.Fatalf("stage: %v", err)
	}
	if _, err := s.FlowSetStage(FlowSet{ItemID: "f-x", Stage: "merged", SHA: "XYZ"}); !IsRefusal(err) {
		t.Fatalf("sha: %v", err)
	}
	if list, _ := s.FlowList("implemented"); len(list) != 1 {
		t.Fatalf("list: %+v", list)
	}
	if _, err := s.FlowGet("f-y"); !errors.Is(err, ErrFlowItemNotFound) {
		t.Fatalf("get: %v", err)
	}
}

func TestChecksAndDeploysAreKeyedBySha(t *testing.T) {
	s := open(t)
	if _, err := s.CheckAdd("abc1234", "sanity", "pass", "merger"); err != nil {
		t.Fatal(err)
	}
	_, _ = s.CheckAdd("abc1234", "go-tests", "fail", "tester")
	_, _ = s.CheckAdd("def5678", "sanity", "timeout", "merger")
	if got, _ := s.Checks("abc1234", 0); len(got) != 2 || got[0].Name != "go-tests" {
		t.Fatalf("checks: %+v", got)
	}
	if _, err := s.CheckAdd("abc1234", "Sanity!", "pass", ""); !IsRefusal(err) {
		t.Fatalf("name: %v", err)
	}
	if _, err := s.CheckAdd("abc1234", "sanity", "maybe", ""); !IsRefusal(err) {
		t.Fatalf("result: %v", err)
	}
	_, _ = s.DeploySet("ROOM-E", "abc1234", "merger")
	d, err := s.DeploySet("room-e", "def5678", "merger")
	if err != nil || d.SHA != "def5678" {
		t.Fatalf("deploy: %+v %v", d, err)
	}
	if got, _ := s.Deploys(); len(got) != 1 {
		t.Fatalf("deploys: %+v", got)
	}
}

func TestFlowRepoIsAStoreNameOrEmpty(t *testing.T) {
	s := open(t)
	if got, _ := s.FlowRepo(); got != "" {
		t.Fatalf("unset reads %q", got)
	}
	if err := s.SetFlowRepo("github.com/dovholuknf/atrium"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FlowRepo(); got != "github.com/dovholuknf/atrium" {
		t.Fatalf("reads %q", got)
	}
	if err := s.SetFlowRepo("../etc"); !IsRefusal(err) {
		t.Fatalf("bad name: %v", err)
	}
	if err := s.SetFlowRepo(""); err != nil {
		t.Fatal(err)
	}
}

func TestEpochOpensOnceAndClosesWithTheTips(t *testing.T) {
	s := open(t)
	if _, err := s.EpochOpenNow(); !errors.Is(err, ErrNoEpoch) {
		t.Fatalf("none open: %v", err)
	}
	e, err := s.EpochOpen("abc1234", "operator")
	if err != nil || e.N != 1 || e.State != "open" {
		t.Fatalf("open: %+v %v", e, err)
	}
	if _, err := s.EpochOpen("def5678", "operator"); !errors.Is(err, ErrEpochOpen) || !IsRefusal(err) {
		t.Fatalf("second open: %v", err)
	}
	if _, err := s.EpochOpen("zz", "operator"); !IsRefusal(err) {
		t.Fatalf("bad sha: %v", err)
	}
	c, err := s.EpochClose(1, "abc1234", "def5678", "merger")
	if err != nil || c.State != "closed" || c.OldTip != "abc1234" || c.NewTip != "def5678" || c.ClosedAt == "" {
		t.Fatalf("close: %+v %v", c, err)
	}
	if _, err := s.EpochClose(1, "abc1234", "def5678", "merger"); !errors.Is(err, ErrNoEpoch) {
		t.Fatalf("close twice: %v", err)
	}
	if e, err = s.EpochOpen("def5678", "operator"); err != nil || e.N != 2 {
		t.Fatalf("next round: %+v %v", e, err)
	}
	if got, _ := s.Epochs(0); len(got) != 2 || got[0].N != 2 {
		t.Fatalf("epochs: %+v", got)
	}
}

func TestTheMockStagesAreOffUntilTheExperimentalSettingIsOn(t *testing.T) {
	s := open(t)
	_, _ = s.ItemFile(newItem("f-off", "fabric"))
	for _, f := range []FlowSet{{ItemID: "f-off", Stage: "mocked"}, {ItemID: "f-off", Stage: "idea", UI: true}} {
		if _, err := s.FlowSetStage(f); !errors.Is(err, ErrMockStagesOff) {
			t.Fatalf("%+v: %v", f, err)
		}
	}
	if f, err := s.FlowSetStage(FlowSet{ItemID: "f-off", Stage: "implementing"}); err != nil || f.Stage != "implementing" {
		t.Fatalf("today's stages: %+v %v", f, err)
	}
}

func TestAUIItemIsNotBuiltBeforeItsMockIsReviewedAndApproved(t *testing.T) {
	s := open(t)
	_ = s.SetMockStages(true)
	_, _ = s.ItemFile(newItem("f-ui", "fabric"))
	if _, err := s.FlowSetStage(FlowSet{ItemID: "f-ui", Stage: "mocked", By: "author", UI: true}); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"mock-reviewed", "approved", "implementing"} {
		if _, err := s.FlowSetStage(FlowSet{ItemID: "f-ui", Stage: stage, By: "author"}); !errors.Is(err, ErrMockOrder) {
			t.Fatalf("%s without a review: %v", stage, err)
		}
	}
	if _, err := s.MockReviewAdd(FlowMockReview{ItemID: "f-ui", Verdict: "ready", By: "author"}); !IsRefusal(err) {
		t.Fatalf("the author reviewing its own mock: %v", err)
	}
	if _, err := s.MockReviewAdd(FlowMockReview{ItemID: "f-ui", Verdict: "not-ready", By: "rev", Note: "no phone"}); err != nil {
		t.Fatal(err)
	}
	if f, _ := s.FlowGet("f-ui"); f.Stage != "mocked" {
		t.Fatalf("a not-ready review moved it to %s", f.Stage)
	}
	if _, err := s.MockReviewAdd(FlowMockReview{ItemID: "f-ui", Verdict: "ready", By: "rev"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FlowSetStage(FlowSet{ItemID: "f-ui", Stage: "implementing"}); !errors.Is(err, ErrMockOrder) {
		t.Fatalf("implementing before approved: %v", err)
	}
	if _, err := s.FlowSetStage(FlowSet{ItemID: "f-ui", Stage: "approved", By: "board"}); err != nil {
		t.Fatal(err)
	}
	if f, err := s.FlowSetStage(FlowSet{ItemID: "f-ui", Stage: "implementing"}); err != nil || !f.UI {
		t.Fatalf("implementing after approved: %+v %v", f, err)
	}
	if got, _ := s.MockReviews("f-ui"); len(got) != 2 || got[0].Verdict != "ready" {
		t.Fatalf("reviews: %+v", got)
	}
}

func TestANonUIItemKeepsItsStagesAndGitMayRaiseAUIItem(t *testing.T) {
	s := open(t)
	_ = s.SetMockStages(true)
	_, _ = s.ItemFile(newItem("f-plain", "fabric"))
	if f, err := s.FlowSetStage(FlowSet{ItemID: "f-plain", Stage: "implementing"}); err != nil || f.UI {
		t.Fatalf("non-UI: %+v %v", f, err)
	}
	_, _ = s.ItemFile(newItem("f-ui2", "fabric"))
	_, _ = s.FlowSetStage(FlowSet{ItemID: "f-ui2", Stage: "idea", UI: true})
	if f, err := s.FlowSetStage(FlowSet{ItemID: "f-ui2", Stage: "implemented", FromGit: true}); err != nil || f.Stage != "implemented" {
		t.Fatalf("git: %+v %v", f, err)
	}
	if _, err := s.MockReviewAdd(FlowMockReview{ItemID: "f-plain", Verdict: "ready", By: "rev"}); !IsRefusal(err) {
		t.Fatalf("a review of a non-UI item: %v", err)
	}
}
