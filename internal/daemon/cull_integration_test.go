//go:build integration

package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/store"
	"github.com/dovholuknf/atrium/internal/wtfree"
)

// cullRepo is a repository with claude/main and one worker's worktree on its
// own branch, holding one commit and atrium's untracked BRIEF.md. merged puts
// the worker's commit on claude/main.
type cullRepo struct {
	main, wt, branch string
}

func cullGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	// A failed git that said nothing is explained by its trace, which is kept in a file and read only when it fails.
	trace := filepath.Join(t.TempDir(), "git-trace.txt")
	cmd.Env = append(os.Environ(), "GIT_TRACE="+trace)
	out, err := cmd.CombinedOutput()
	if err != nil {
		tr, _ := os.ReadFile(trace)
		t.Fatalf("git %v: %v\n%s\ngit trace:\n%s", args, err, out, tr)
	}
	return strings.TrimSpace(string(out))
}

func newCullRepo(t *testing.T, merged bool) cullRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	root := t.TempDir()
	r := cullRepo{main: filepath.Join(root, "repo"), wt: filepath.Join(root, "wt"), branch: "claude/w1"}
	if err := os.MkdirAll(r.main, 0o755); err != nil {
		t.Fatal(err)
	}
	cullGit(t, r.main, "init", "-q", "-b", "main")
	stream := "commit refs/heads/main\ncommitter t <t@t> 1 +0000\ndata 4\nroot\n\n" +
		"commit refs/heads/" + r.branch + "\ncommitter t <t@t> 2 +0000\ndata 8\nthe work\nfrom refs/heads/main\n" +
		"M 100644 inline work.txt\ndata 5\ndone\n\n"
	claudeMain := "main"
	if merged {
		claudeMain = r.branch
	}
	stream += "reset refs/heads/claude/main\nfrom refs/heads/" + claudeMain + "\n\n"
	fi := exec.Command("git", "fast-import", "--quiet")
	fi.Dir = r.main
	fi.Stdin = strings.NewReader(stream)
	if out, err := fi.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import: %v\n%s", err, out)
	}
	cullGit(t, r.main, "worktree", "add", "-q", r.wt, r.branch)
	if err := os.WriteFile(filepath.Join(r.wt, briefFile), []byte("brief\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r cullRepo) branchExists(t *testing.T) bool {
	cmd := exec.Command("git", "rev-parse", "--verify", "-q", "refs/heads/"+r.branch)
	cmd.Dir = r.main
	return cmd.Run() == nil
}

// cullCard is a finished card in dir, tagged as given.
func cullCard(t *testing.T, d *Daemon, dir string, tags ...string) *store.Task {
	t.Helper()
	task, _, err := d.st.Register(store.Observed{
		WireName: "worker", Worktree: filepath.ToSlash(dir), Runner: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetTags(task.ID, tags); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetStatus(task.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	// The automatic cull is off unless the operator sets a grace. These tests are about what it does when it is on.
	if err := d.st.SetSetting(SettingMergedCullGrace, "1800"); err != nil {
		t.Fatal(err)
	}
	return task
}

// Merged, clean but for BRIEF.md, and tagged: the worktree and branch go.
func TestCullRemovesAMergedWorkersWorktreeAndBranch(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)

	res, err := d.Cull(task.ID, "")
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if !res.WorktreeRemoved || !res.BranchDeleted || res.Kept != "" {
		t.Fatalf("result = %+v, want the worktree removed and the branch deleted", res)
	}
	if _, err := os.Stat(r.wt); !os.IsNotExist(err) {
		t.Errorf("the worktree is still on disk: %v", err)
	}
	if r.branchExists(t) {
		t.Error("the branch is still there")
	}
	if res.Branch != r.branch || res.Into != DefaultCullInto {
		t.Errorf("branch %q into %q, want %q into %q", res.Branch, res.Into, r.branch, DefaultCullInto)
	}
}

// An ignored node_modules-like folder, deep enough to pass the Windows path limit, is gone with the worktree, and
// the bytes it held are counted as freed.
func TestCullFreesAnIgnoredDeepFolderAndCountsItsBytes(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	exclude := cullGit(t, r.wt, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte("node_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(r.wt, "node_modules")
	for len(dir) < 330 {
		dir = filepath.Join(dir, strings.Repeat("d", 40))
	}
	if err := os.MkdirAll(wtfree.LongPath(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte(strings.Repeat("x", 100_000))
	if err := os.WriteFile(wtfree.LongPath(filepath.Join(dir, "big.js")), body, 0o644); err != nil {
		t.Fatal(err)
	}
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)

	res, err := d.Cull(task.ID, "")
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if !res.WorktreeRemoved || res.Kept != "" {
		t.Fatalf("result = %+v, want the worktree removed", res)
	}
	if _, err := os.Lstat(wtfree.LongPath(r.wt)); !os.IsNotExist(err) {
		t.Errorf("the folder is still on disk: %v", err)
	}
	if res.BytesFreed < int64(len(body)) {
		t.Errorf("bytes freed = %d, the ignored tree alone is %d", res.BytesFreed, len(body))
	}
}

// A file written after the plan was read makes git refuse the removal. The fallback must not then delete the folder:
// it runs only on a worktree git still reports clean.
func TestCullKeepsAWorktreeThatTurnedDirtyAfterThePlan(t *testing.T) {
	t.Parallel()
	r := newCullRepo(t, true)
	plan, err := inspectCull(r.wt, "claude/main")
	if err != nil {
		t.Fatal(err)
	}
	late := filepath.Join(r.wt, "late.txt")
	if err := os.WriteFile(late, []byte("written after the plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = removeWorktree(plan)
	if err == nil || !strings.Contains(err.Error(), "git kept the worktree") {
		t.Fatalf("removeWorktree = %v, want git kept the worktree", err)
	}
	if _, serr := os.Stat(late); serr != nil {
		t.Errorf("the late file is gone: %v", serr)
	}
	if _, serr := os.Stat(r.wt); serr != nil {
		t.Errorf("the folder is gone: %v", serr)
	}
}

// A locked worktree is refused by git whatever its state, and a clean status must not turn that into a delete.
func TestCullKeepsALockedCleanWorktree(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	cullGit(t, r.main, "worktree", "lock", r.wt)
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)

	res, err := d.Cull(task.ID, "")
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if res.WorktreeRemoved || !strings.Contains(res.Kept, "git kept the worktree") {
		t.Fatalf("result = %+v, want the worktree kept with git's refusal", res)
	}
	if _, serr := os.Stat(r.wt); serr != nil {
		t.Errorf("the folder is gone: %v", serr)
	}
}

// A cull takes the card off the board with an event saying why, and never files
// it as dead: that would put a death in the ledger for accepted work.
func TestCullArchivesTheCardWithoutKillingIt(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)

	if _, err := d.Cull(task.ID, ""); err != nil {
		t.Fatalf("cull: %v", err)
	}
	got, err := d.st.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ArchivedAt == nil {
		t.Fatal("the culled card is still on the board")
	}
	if got.Status != store.StatusDone {
		t.Errorf("status = %s, want done: a cull is not a death", got.Status)
	}
	evs, err := d.st.Events(task.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range evs {
		if e.Kind == store.EventNotified && strings.Contains(string(e.Payload), "culled") {
			found = true
		}
	}
	if !found {
		t.Error("no event says why the card was archived")
	}
}

// An unmerged branch refuses the whole cull and touches nothing.
func TestCullRefusesAnUnmergedBranch(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, false)
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)

	_, err := d.Cull(task.ID, "")
	if err == nil || !strings.Contains(err.Error(), "not merged") {
		t.Fatalf("err = %v, want a refusal naming the unmerged branch", err)
	}
	if _, err := os.Stat(filepath.Join(r.wt, "work.txt")); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
	if !r.branchExists(t) {
		t.Error("the branch was deleted")
	}
}

// A merged worktree with uncommitted changes is stashed to the hub as stash/<card>/<branch>, then removed with its branch.
func TestCullStashesADirtyWorktreeThenRemovesIt(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	if err := os.WriteFile(filepath.Join(r.wt, "notes.txt"), []byte("unsaved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)
	var gotCard, gotBranch string
	d.stashFn = func(_ context.Context, card, dir, branch string) (string, string, error) {
		gotCard, gotBranch = card, branch
		stashCommit(t, dir)
		return "stash/" + cardShortID(card) + "/" + branch, "hub/repo", nil
	}

	res, err := d.Cull(task.ID, "")
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if gotCard != task.ID || gotBranch != r.branch {
		t.Errorf("stashed %q on %q, want %q on %q", gotCard, gotBranch, task.ID, r.branch)
	}
	if want := "stash/" + cardShortID(task.ID) + "/" + r.branch; res.Stash != want {
		t.Errorf("stash = %q, want %q", res.Stash, want)
	}
	if !res.WorktreeRemoved || !res.BranchDeleted {
		t.Fatalf("result = %+v, want the worktree and branch removed", res)
	}
	if r.branchExists(t) {
		t.Error("the branch is still there")
	}
}

// When the stash does not land, nothing is removed and the card stays.
func TestCullKeepsADirtyWorktreeWhenTheStashFails(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	if err := os.WriteFile(filepath.Join(r.wt, "notes.txt"), []byte("unsaved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)

	_, err := d.Cull(task.ID, "")
	if err == nil || !strings.Contains(err.Error(), "notes.txt") {
		t.Fatalf("cull err = %v, want a refusal naming notes.txt", err)
	}
	if _, err := os.Stat(filepath.Join(r.wt, "notes.txt")); err != nil {
		t.Errorf("the uncommitted file is gone: %v", err)
	}
	if !r.branchExists(t) {
		t.Error("the branch was deleted")
	}
	if got, _ := d.st.Get(task.ID); got.ArchivedAt != nil {
		t.Error("the card was closed though nothing was stashed")
	}
}

// A card without atrium:subagent is never culled, whoever asks.
func TestCullRefusesACardNotTaggedSubagent(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	task := cullCard(t, d, r.wt, OriginAgentTag)

	if _, err := d.Cull(task.ID, ""); err == nil || !strings.Contains(err.Error(), SubagentTag) {
		t.Fatalf("err = %v, want a refusal naming %s", err, SubagentTag)
	}
	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("the worktree was touched: %v", err)
	}
}

// The main checkout is never removed, even on a worker's card.
func TestCullRefusesTheMainCheckout(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	cullGit(t, r.main, "checkout", "-q", "-b", "feature")
	task := cullCard(t, d, r.main, OriginAgentTag, SubagentTag)

	if _, err := d.Cull(task.ID, ""); err == nil || !strings.Contains(err.Error(), "main checkout") {
		t.Fatalf("err = %v, want a refusal for the main checkout", err)
	}
}

// A card whose work is not done is not reclaimed, and a live session atrium does not own could not be asked to
// leave anyway, so nothing is removed from under it. H4: it stays where the operator can see it.
func TestCullRefusesALiveSessionItDoesNotOwn(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	r := newCullRepo(t, true)
	task := cullCard(t, d, r.wt, OriginAgentTag, SubagentTag)
	if err := d.st.SetStatus(task.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.st.Register(store.Observed{
		WireName: "worker", Worktree: filepath.ToSlash(r.wt), Runner: "claude", PID: os.Getpid(),
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Cull(task.ID, ""); err == nil || !strings.Contains(err.Error(), "its work is not done") {
		t.Fatalf("err = %v, want a refusal for work that is not done", err)
	}
	if _, err := os.Stat(r.wt); err != nil {
		t.Errorf("the worktree was removed from under a live session: %v", err)
	}
}

// A supervised worker is asked to leave first, then its worktree and branch go.
func TestCullExitsASupervisedWorkerFirst(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, errCh := startDaemon(t)
	defer func() {
		cancel()
		noteEnd(t, <-errCh)
	}()
	r := newCullRepo(t, true)
	task, err := d.Launch(shared.LaunchRequest{
		Harness: slowHarness(t, d), Cwd: filepath.ToSlash(r.wt), Tags: []string{SubagentTag},
	})
	if err != nil {
		t.Skipf("could not spawn a slow test runner on this machine: %v", err)
	}
	if d.sup.get(task.ID) == nil {
		t.Skip("the slow test runner did not stay up long enough to supervise")
	}
	// It reported done and its launcher accepted, which is what a cull is for.
	if err := d.st.SetTags(task.ID, []string{OriginAgentTag, SubagentTag}); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetStatus(task.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}

	res, err := d.Cull(task.ID, "")
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if !res.Exited || !res.WorktreeRemoved || !res.BranchDeleted {
		t.Fatalf("result = %+v, want exited, worktree removed and branch deleted", res)
	}
	if d.sup.get(task.ID) != nil {
		t.Error("the runner is still supervised")
	}
}

func TestProtectedBranches(t *testing.T) {
	t.Parallel()
	for _, b := range []string{"main", "master", "claude/main", "Release"} {
		if !protectedBranch(b, "release") {
			t.Errorf("%s is not protected", b)
		}
	}
	if protectedBranch("claude/w1", "claude/main") {
		t.Error("a worker's branch is protected")
	}
}
