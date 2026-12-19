//go:build integration

package daemon

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

func landOnMainByPick(t *testing.T, r cullRepo) {
	t.Helper()
	cullGit(t, r.main, "switch", "-q", "claude/main")
	cullGit(t, r.main, "cherry-pick", "-x", r.branch)
	cullGit(t, r.main, "switch", "-q", "main")
}

func idleLanded(t *testing.T, d *Daemon, r cullRepo, tags ...string) *store.Task {
	t.Helper()
	if len(tags) == 0 {
		tags = []string{OriginAgentTag, SubagentTag}
	}
	task := cullCard(t, d, r.wt, tags...)
	if err := d.st.SetStatus(task.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	got, err := d.st.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCullTakesABranchLandedByPatchIDThatIsNotAnAncestor(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)

	res, err := d.Cull(task.ID, "")
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if !res.WorktreeRemoved || !res.BranchDeleted {
		t.Fatalf("result = %+v, want the worktree removed and the branch deleted", res)
	}
	if r.branchExists(t) {
		t.Error("the branch is still there")
	}
}

func TestCullRefusesABranchWithAPatchMainLacks(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)

	if _, err := d.Cull(task.ID, ""); err == nil || !strings.Contains(err.Error(), "not merged") {
		t.Fatalf("err = %v, want a refusal saying it is not merged", err)
	}
	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
}

func TestTheSweepReclaimsAnIdleLandedWorkerThatNeverSaidDone(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	task := idleLanded(t, d, r)

	d.landedPass(time.Hour, time.Now().Add(2*time.Hour))

	if _, err := os.Stat(r.wt); !os.IsNotExist(err) {
		t.Errorf("the worktree is still on disk: %v", err)
	}
	if r.branchExists(t) {
		t.Error("the branch is still there")
	}
	got, _ := d.st.Get(task.ID)
	if got.ArchivedAt == nil {
		t.Error("the card was not taken off the board")
	}
}

func TestTheSweepLeavesALandedWorkerThatIsNotIdleYet(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	idleLanded(t, d, r)

	d.landedPass(time.Hour, time.Now())

	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
}

func TestTheSweepKeepsALandedWorkerTaggedToStayAndSaysWhy(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	task := idleLanded(t, d, r, OriginAgentTag, SubagentTag, KeepOpenTag)

	d.landedPass(time.Hour, time.Now().Add(2*time.Hour))

	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
	why, _ := d.landedKeptFor(task.ID).(string)
	if !strings.Contains(why, KeepOpenTag) {
		t.Errorf("landed_kept = %q, want it to name %s", why, KeepOpenTag)
	}
}

func TestTheSweepStashesALandedWorkersDirtyWorktreeThenClosesIt(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	task := idleLanded(t, d, r)
	if err := os.WriteFile(r.wt+"/scratch.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	stashed := ""
	d.stashFn = func(_ context.Context, card, dir, branch string) (string, string, error) {
		stashCommit(t, dir)
		stashed = "stash/" + cardShortID(card) + "/" + branch
		return stashed, "hub/repo", nil
	}

	d.landedPass(time.Hour, time.Now().Add(2*time.Hour))

	if stashed == "" {
		t.Error("the dirty worktree was not stashed")
	}
	if _, err := os.Stat(r.wt); !os.IsNotExist(err) {
		t.Errorf("the worktree is still on disk: %v", err)
	}
	if got, _ := d.st.Get(task.ID); got.ArchivedAt == nil {
		t.Error("the card was not closed")
	}
}

func TestTheSweepKeepsADirtyLandedWorkerWhoseStashFailsAndSaysWhy(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	task := idleLanded(t, d, r)
	if err := os.WriteFile(r.wt+"/scratch.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	d.landedPass(time.Hour, time.Now().Add(2*time.Hour))

	if _, err := os.Stat(r.wt + "/scratch.txt"); err != nil {
		t.Errorf("the dirty file is gone: %v", err)
	}
	if got, _ := d.st.Get(task.ID); got.ArchivedAt != nil {
		t.Error("the card was closed though nothing was stashed")
	}
	if why, _ := d.landedKeptFor(task.ID).(string); !strings.Contains(why, "stash") {
		t.Errorf("landed_kept = %q, want it to say the stash failed", why)
	}
}

func TestTheSweepNeverTouchesACardTheOperatorStarted(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	idleLanded(t, d, r, SubagentTag)

	d.landedPass(time.Hour, time.Now().Add(2*time.Hour))

	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
}

// branchFromClaudeMain is a worktree on a new branch made from claude/main the way a launch makes one, so its reflog
// records where it was created.
func branchFromClaudeMain(t *testing.T, r cullRepo, name string) string {
	t.Helper()
	wt := r.main + "-" + strings.ReplaceAll(name, "/", "-")
	cullGit(t, r.main, "worktree", "add", "-q", "-b", name, wt, "claude/main")
	return wt
}

func commitIn(t *testing.T, wt, file string) {
	t.Helper()
	if err := os.WriteFile(wt+"/"+file, []byte(file+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cullGit(t, wt, "add", file)
	cullGit(t, wt, "commit", "-q", "-m", file)
}

func TestAFreshBranchFromClaudeMainIsNotLanded(t *testing.T) {
	t.Parallel()
	r := newCullRepo(t, false)
	branchFromClaudeMain(t, r, "claude/fresh")

	got, err := landedInto(r.main, "claude/fresh", DefaultCullInto)
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Error("a branch with no commit of its own reads as landed on claude/main")
	}
}

func TestABranchMergedIntoClaudeMainIsLanded(t *testing.T) {
	t.Parallel()
	r := newCullRepo(t, false)
	wt := branchFromClaudeMain(t, r, "claude/merged")
	commitIn(t, wt, "merged.txt")
	cullGit(t, r.main, "switch", "-q", "claude/main")
	cullGit(t, r.main, "merge", "-q", "--no-ff", "-m", "merge", "claude/merged")

	got, err := landedInto(r.main, "claude/merged", DefaultCullInto)
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Error("a branch merged into claude/main does not read as landed")
	}
}

func TestABranchSquashMergedIntoClaudeMainIsLandedByPatchID(t *testing.T) {
	t.Parallel()
	r := newCullRepo(t, false)
	wt := branchFromClaudeMain(t, r, "claude/squashed")
	commitIn(t, wt, "squashed.txt")
	cullGit(t, r.main, "switch", "-q", "claude/main")
	cullGit(t, r.main, "merge", "-q", "--squash", "claude/squashed")
	cullGit(t, r.main, "commit", "-q", "-m", "squashed")

	got, err := landedInto(r.main, "claude/squashed", DefaultCullInto)
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Error("a branch squash-merged into claude/main does not read as landed")
	}
}

func TestTheSweepLeavesAFreshWorkerAloneAndSaysNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	wt := branchFromClaudeMain(t, r, "claude/fresh")
	task := idleLanded(t, d, cullRepo{main: r.main, wt: wt, branch: "claude/fresh"})

	d.landedPass(time.Hour, time.Now().Add(2*time.Hour))

	if _, err := os.Stat(wt); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
	if why := d.landedKeptFor(task.ID); why != nil {
		t.Errorf("landed_kept = %v, want nothing for a branch with no commit of its own", why)
	}
}

// A room that set merged_cull_grace `off` keeps its merged cards: the sweep is off, so the upgrade does not close them.
func TestTheSweepIsOffWithMergedCullGraceOff(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	if err := d.st.SetSetting(SettingMergedCullGrace, "off"); err != nil {
		t.Fatal(err)
	}
	if _, on := d.landedGrace(); on {
		t.Fatal("the landed sweep is on with merged_cull_grace off")
	}
}

// A hold is the human's opt-out: a held, landed worker stays whatever the grace.
func TestTheSweepKeepsAHeldLandedWorkerWithMergedCullGraceOff(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	if err := d.st.SetSetting(SettingMergedCullGrace, "off"); err != nil {
		t.Fatal(err)
	}
	task := idleLanded(t, d, r)
	launcher := peerCard(t, d, "orchestrator")
	if err := d.st.SetLineage(task.ID, "orchestrator", launcher.ID); err != nil {
		t.Fatal(err)
	}
	task, _ = d.st.Get(task.ID)
	if _, err := d.st.CreateWorkItem(task, store.NewWorkItem{Brief: "do the thing"}); err != nil {
		t.Fatal(err)
	}
	if err := d.HoldCull(task.ID, "human"); err != nil {
		t.Fatal(err)
	}

	d.landedPass(time.Hour, time.Now().Add(2*time.Hour))

	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("a held worker's worktree was touched: %v", err)
	}
	if got, _ := d.st.Get(task.ID); got.ArchivedAt != nil {
		t.Error("a held worker was taken off the board")
	}
}

// keep-open is the other opt-out, and it holds with merged_cull_grace off as well.
func TestTheSweepKeepsAKeepOpenLandedWorkerWithMergedCullGraceOff(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	if err := d.st.SetSetting(SettingMergedCullGrace, "off"); err != nil {
		t.Fatal(err)
	}
	task := idleLanded(t, d, r, OriginAgentTag, SubagentTag, KeepOpenTag)

	d.landedPass(time.Hour, time.Now().Add(2*time.Hour))

	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("a keep-open worker's worktree was touched: %v", err)
	}
	if got, _ := d.st.Get(task.ID); got.ArchivedAt != nil {
		t.Error("a keep-open worker was taken off the board")
	}
}

func sweepWithRoomOff(t *testing.T, tags []string, lifetime string) (cullRepo, *store.Task) {
	t.Helper()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	if err := d.st.SetSetting(SettingMergedCullGrace, "off"); err != nil {
		t.Fatal(err)
	}
	task := idleLanded(t, d, r, tags...)
	if lifetime != "" {
		if err := d.st.SetLifetime(task.ID, lifetime); err != nil {
			t.Fatal(err)
		}
	}
	d.landedPassFor(time.Hour, time.Now().Add(2*time.Hour), false)
	got, _ := d.st.Get(task.ID)
	return r, got
}

// close_when_done decides alone: the room's off setting does not keep the card.
func TestACloseWhenDoneCardIsClosedAfterMergeWithMergedCullGraceOff(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	r, got := sweepWithRoomOff(t, nil, store.LifetimeWork)
	if _, err := os.Stat(r.wt); !os.IsNotExist(err) {
		t.Errorf("the worktree is still on disk: %v", err)
	}
	if got.ArchivedAt == nil {
		t.Error("the card was not closed")
	}
}

// stay_open is never closed by a sweep, whatever the room says.
func TestAStayOpenCardIsNotClosedByTheSweepEvenWithItOn(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	landOnMainByPick(t, r)
	task := idleLanded(t, d, r, OriginAgentTag, SubagentTag, KeepOpenTag)

	d.landedPassFor(time.Hour, time.Now().Add(2*time.Hour), true)

	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
	if got, _ := d.st.Get(task.ID); got.ArchivedAt != nil {
		t.Error("a stay_open card was closed")
	}
}

// A card with no recorded choice keeps the room's setting: off keeps it.
func TestACardWithNoLaunchChoiceKeepsTheRoomSetting(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	r, got := sweepWithRoomOff(t, nil, "")
	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
	if got.ArchivedAt != nil {
		t.Error("a card with no choice was closed on a room with the sweep off")
	}
}

// stashCommit is what StashTo does to the worktree: the dirty files go into one WIP commit on its branch.
func stashCommit(t *testing.T, dir string) {
	t.Helper()
	cullGit(t, dir, "add", "-A")
	cullGit(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "wip")
}
