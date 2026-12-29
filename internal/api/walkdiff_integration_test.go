//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

func walkDiffGet(t *testing.T, s *Server, id string) (int, walkDiffOut, string) {
	t.Helper()
	return walkDiffQuery(t, s, id, "")
}

func walkDiffQuery(t *testing.T, s *Server, id, query string) (int, walkDiffOut, string) {
	t.Helper()
	r := httptest.NewRequest("GET", "/v1/tasks/"+id+"/diff"+query, nil)
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	s.walkDiff(w, r)
	var out walkDiffOut
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("unreadable answer: %v", err)
		}
	}
	return w.Code, out, w.Body.String()
}

func TestWalkDiffOfATwoCommitBranchListsItsFiles(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	git(t, work, "init", "-q", "-b", "main")
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(work, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("base.txt", "base\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "base")
	git(t, work, "switch", "-q", "-c", "feature")
	write("one.txt", "one\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "one")
	write("base.txt", "base\nchanged\n")
	write("two.txt", "two\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "two")
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if out.Branch != "feature" || out.Base != "main" {
		t.Errorf("branch %q against %q", out.Branch, out.Base)
	}
	for _, f := range []string{"b/one.txt", "b/two.txt", "b/base.txt", "+changed"} {
		if !strings.Contains(out.Diff, f) {
			t.Errorf("the patch has no %s:\n%s", f, out.Diff)
		}
	}
}

func TestWalkDiffWithNoBaseWalksEveryCommit(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	git(t, work, "init", "-q", "-b", "claude/topic")
	for _, f := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(work, f), []byte(f+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, work, "add", ".")
		git(t, work, "commit", "-q", "-m", "add "+f)
	}
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK || out.Mode != "branch" || len(out.Commits) != 2 || !strings.Contains(out.Diff, "b/a.txt") || !strings.Contains(out.Diff, "b/b.txt") {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffRootCommit(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	git(t, work, "init", "-q", "-b", "claude/topic")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "add a")
	task := cardIn(t, st, work)

	_, out, _ := walkDiffGet(t, s, task.ID)
	code, one, body := walkDiffQuery(t, s, task.ID, "?commit="+out.Commits[0].SHA)
	if code != http.StatusOK || !strings.Contains(one.Diff, "b/a.txt") {
		t.Errorf("%d %s", code, body)
	}
}

// THE SAME IN A SHA-256 REPO, whose empty tree is another id.
func TestWalkDiffWithNoBaseWalksEveryCommitInSha256(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	git(t, work, "init", "-q", "--object-format=sha256", "-b", "claude/topic")
	for _, f := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(work, f), []byte(f+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, work, "add", ".")
		git(t, work, "commit", "-q", "-m", "add "+f)
	}
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK || out.Mode != "branch" || len(out.Commits) != 2 || !strings.Contains(out.Diff, "b/a.txt") || !strings.Contains(out.Diff, "b/b.txt") {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffCarriesUncommittedChanges(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	git(t, work, "init", "-q", "-b", "main")
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(work, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("base.txt", "base\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "base")
	git(t, work, "switch", "-q", "-c", "secfix-v0.5.2")
	write("one.txt", "one\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "one")
	write("base.txt", "base\nedited\n")
	task := cardIn(t, st, work)

	code, out, body := walkDiffQuery(t, s, task.ID, "?mode=branch")
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	for _, f := range []string{"b/one.txt", "b/base.txt", "+edited"} {
		if !strings.Contains(out.Diff, f) {
			t.Errorf("the patch has no %s:\n%s", f, out.Diff)
		}
	}
}

func TestWalkDiffCarriesUntrackedFiles(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	git(t, work, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "base")
	git(t, work, "switch", "-q", "-c", "dashboard-fixes")
	if err := os.MkdirAll(filepath.Join(work, "ziti-qs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{"dashboard-head.html": "<p>head</p>\n", "ziti-qs/run.sh": "echo qs\n",
		".gitignore": "ignored.log\n", "ignored.log": "noise\n"} {
		if err := os.WriteFile(filepath.Join(work, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, work, "switch", "-q", "main")
	git(t, work, "commit", "-q", "--allow-empty", "-m", "main moved on")
	git(t, work, "switch", "-q", "dashboard-fixes")
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	for _, f := range []string{"b/dashboard-head.html", "+<p>head</p>", "b/ziti-qs/run.sh", "+echo qs"} {
		if !strings.Contains(out.Diff, f) {
			t.Errorf("the patch has no %s:\n%s", f, out.Diff)
		}
	}
	if strings.Contains(out.Diff, "b/ignored.log") {
		t.Errorf("an ignored file was walked:\n%s", out.Diff)
	}
}

func walkRepo(t *testing.T, work, branch string) func(rel, body string) {
	t.Helper()
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(work, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, work, "init", "-q", "-b", "main")
	write("base.txt", "base\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "base")
	git(t, work, "switch", "-q", "-c", branch)
	write("one.txt", "one\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "one")
	return write
}

func TestWalkDiffModesOpenOnTheNearestChange(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "feature")
	task := cardIn(t, st, work)

	if code, out, body := walkDiffGet(t, s, task.ID); code != http.StatusOK || out.Mode != "branch" ||
		!strings.Contains(out.Diff, "b/one.txt") || out.Modes["unstaged"] != 0 || out.Modes["staged"] != 0 || out.Modes["branch"] != 1 {
		t.Errorf("a clean tree: %d %s", code, body)
	}
	write("staged.txt", "staged\n")
	git(t, work, "add", "staged.txt")
	if code, out, body := walkDiffGet(t, s, task.ID); code != http.StatusOK || out.Mode != "staged" ||
		!strings.Contains(out.Diff, "b/staged.txt") || strings.Contains(out.Diff, "b/one.txt") || out.Modes["staged"] != 1 {
		t.Errorf("only staged: %d %s", code, body)
	}
	write("base.txt", "base\nedited\n")
	write("new.txt", "new\n")
	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK || out.Mode != "unstaged" || out.Modes["unstaged"] != 2 || out.Modes["staged"] != 1 || out.Modes["branch"] != 3 {
		t.Fatalf("unstaged and staged: %d %s", code, body)
	}
	for _, f := range []string{"b/base.txt", "+edited", "b/new.txt"} {
		if !strings.Contains(out.Diff, f) {
			t.Errorf("unstaged has no %s:\n%s", f, out.Diff)
		}
	}
	if strings.Contains(out.Diff, "b/staged.txt") || strings.Contains(out.Diff, "b/one.txt") {
		t.Errorf("unstaged carries staged or committed work:\n%s", out.Diff)
	}
	if code, out, body := walkDiffQuery(t, s, task.ID, "?mode=staged"); code != http.StatusOK || out.Mode != "staged" ||
		!strings.Contains(out.Diff, "b/staged.txt") || strings.Contains(out.Diff, "b/new.txt") {
		t.Errorf("asked for staged: %d %s", code, body)
	}
	if code, _, body := walkDiffQuery(t, s, task.ID, "?mode=all"); code != http.StatusBadRequest {
		t.Errorf("an unknown mode: %d %s", code, body)
	}
}

func TestWalkDiffWithNothingChangedSaysWhy(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	walkRepo(t, work, "feature")
	task := cardIn(t, st, work)

	code, out, body := walkDiffQuery(t, s, task.ID, "?mode=unstaged")
	if code != http.StatusOK || out.Diff != "" || out.Why != "nothing unstaged in feature" {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffOutOfTimeSaysSoOnce(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	walkRepo(t, work, "feature")
	task := cardIn(t, st, work)
	key := task.ID + "\x00" + task.Worktree

	roomy := s.walkWait
	s.walkWait = -time.Nanosecond
	for range 2 {
		code, _, body := walkDiffGet(t, s, task.ID)
		if code != http.StatusGatewayTimeout || !strings.Contains(body, "git took longer than") {
			t.Fatalf("%d %s", code, body)
		}
	}
	if _, said := s.walkSlowSaid.Load(key); !said {
		t.Error("the slow diff was not recorded as said")
	}
	s.walkWait = roomy
	if code, _, body := walkDiffGet(t, s, task.ID); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if _, said := s.walkSlowSaid.Load(key); said {
		t.Error("a diff that answered did not clear the slow mark")
	}
}

func TestWalkDiffOfAFolderNotInGitRefuses(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	code, _, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusConflict || !strings.Contains(body, "is not a git checkout") {
		t.Errorf("%d %s", code, body)
	}
	if code, _, body := walkDiffQuery(t, s, task.ID, "?probe=1"); code != http.StatusConflict {
		t.Errorf("probe %d %s", code, body)
	}
	code, out, body := walkDiffQuery(t, s, task.ID, "?mode=branch&summary=1")
	if code != http.StatusOK || len(out.Modes) != 0 || !strings.Contains(out.Why, "is not a git checkout") {
		t.Errorf("summary %d %s", code, body)
	}
}

func TestWalkDiffOfAFolderHoldingOneRepositoryWalksIt(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	// A loaded Windows box ran git past the one minute default here while the whole suite shared it. The walk itself
	// is under test, not how fast git starts, so it is given room.
	s.walkWait = 5 * time.Minute
	inner := filepath.Join(work, "docprev")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	walkRepo(t, inner, "feature")("new.txt", "new\n")
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK || out.Branch != "feature" || !strings.Contains(out.Diff, "b/new.txt") {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffOfAHandedOffWorktree(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	walkRepo(t, work, "feature")
	task := cardIn(t, st, work)
	_, _, other := fileServer(t)
	write := walkRepo(t, other, "pr-tests")
	write("test.sh", "echo test\n")
	if _, _, err := st.Register(store.Observed{WireName: "handed", Worktree: filepath.ToSlash(other), Runner: "claude"}); err != nil {
		t.Fatal(err)
	}

	if code, _, body := walkDiffQuery(t, s, task.ID, "?dir="+url.QueryEscape(filepath.ToSlash(other))); code != http.StatusForbidden {
		t.Errorf("another card's worktree through this card: %d %s", code, body)
	}
	if err := st.SetSetting(SettingOpenPaths, filepath.ToSlash(other)); err != nil {
		t.Fatal(err)
	}
	code, out, body := walkDiffQuery(t, s, task.ID, "?dir="+url.QueryEscape(filepath.ToSlash(other)))
	if code != http.StatusOK || out.Mode != "unstaged" || out.Branch != "pr-tests" || !strings.Contains(out.Diff, "b/test.sh") {
		t.Errorf("an open_paths worktree: %d %s", code, body)
	}
	outside := t.TempDir()
	walkRepo(t, outside, "elsewhere")
	if code, _, body := walkDiffQuery(t, s, task.ID, "?dir="+url.QueryEscape(filepath.ToSlash(outside))); code != http.StatusForbidden {
		t.Errorf("a folder outside everything: %d %s", code, body)
	}
}

func TestWalkDiffOfAFreshBranchUsesTheNearestBase(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "claude/main")
	write("two.txt", "two\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "two")
	git(t, work, "switch", "-q", "-c", "claude/walk-interview")
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK || out.Base != "claude/main" || out.Modes["branch"] != 0 || out.Diff != "" {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffPrefersClaudeMainOverANearerMain(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "claude/main")
	git(t, work, "switch", "-q", "-c", "claude/walk-fix")
	write("fix.txt", "fix\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "fix")
	git(t, work, "branch", "-f", "main", "HEAD")
	write("more.txt", "more\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "more")
	task := cardIn(t, st, work)

	code, out, body := walkDiffQuery(t, s, task.ID, "?mode=branch")
	if code != http.StatusOK || out.Base != "claude/main" || out.Modes["branch"] != 2 ||
		!strings.Contains(out.Diff, "b/fix.txt") || !strings.Contains(out.Diff, "b/more.txt") {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffOnClaudeMainItselfHasNoBranchFiles(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "claude/main")
	write("base.txt", "base\ndirty\n")
	write("new.txt", "new\n")
	write("staged.txt", "staged\n")
	git(t, work, "add", "staged.txt")
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK || out.Base != "claude/main" || out.Mode != "unstaged" || out.Modes["branch"] != 0 ||
		out.Modes["unstaged"] != 2 || out.Modes["staged"] != 1 {
		t.Errorf("%d %s", code, body)
	}
	if code, out, body := walkDiffQuery(t, s, task.ID, "?mode=branch"); code != http.StatusOK || out.Diff != "" ||
		!strings.Contains(out.Why, "nothing to walk") {
		t.Errorf("asked for branch: %d %s", code, body)
	}
}

func TestWalkDiffBranchLeavesOutAnUntrackedMock(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "claude/main")
	git(t, work, "switch", "-q", "-c", "claude/copy-clean-fixes")
	write("fix.txt", "fix\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "fix")
	if err := os.MkdirAll(filepath.Join(work, "mock", "js"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("mock/index.html", "<p>mock</p>\n")
	write("mock/js/walk.js", "mock\n")
	task := cardIn(t, st, work)

	code, out, body := walkDiffQuery(t, s, task.ID, "?mode=branch")
	if code != http.StatusOK || out.Modes["branch"] != 1 || out.Modes["unstaged"] != 2 ||
		!strings.Contains(out.Diff, "b/fix.txt") || strings.Contains(out.Diff, "mock/") {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffLeavesOutTheWalkAgentFile(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "feature")
	if err := os.MkdirAll(filepath.Join(work, ".atrium"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(walkAgentFile, "{}\n")
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK || out.Mode != "branch" || out.Modes["unstaged"] != 0 || strings.Contains(out.Diff, "walk-agent") {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffNamesCommitsAndUncommittedFiles(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "feature")
	write("two.txt", "two\n")
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "two")
	write("base.txt", "base\nedited\n")
	task := cardIn(t, st, work)

	code, out, body := walkDiffQuery(t, s, task.ID, "?mode=branch")
	if code != http.StatusOK || len(out.Commits) != 2 || out.Commits[1].Subject != "two" || len(out.Dirty) != 1 || out.Dirty[0] != "base.txt" {
		t.Fatalf("%d %s", code, body)
	}
	code, one, body := walkDiffQuery(t, s, task.ID, "?commit="+out.Commits[1].SHA)
	if code != http.StatusOK || one.Mode != "commit" || !strings.Contains(one.Diff, "b/two.txt") || strings.Contains(one.Diff, "one.txt") {
		t.Errorf("one commit: %d %s", code, body)
	}
	if code, _, body := walkDiffQuery(t, s, task.ID, "?commit=--output"); code != http.StatusBadRequest {
		t.Errorf("a commit that is not a sha: %d %s", code, body)
	}
}

func TestWalkDiffOfAMergedBranchNamesTheMerge(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	walkRepo(t, work, "claude/main")
	git(t, work, "switch", "-q", "-c", "claude/done")
	git(t, work, "commit", "-q", "--allow-empty", "-m", "the work")
	git(t, work, "switch", "-q", "claude/main")
	git(t, work, "merge", "-q", "--no-ff", "claude/done", "-m", "Merge claude/done")
	git(t, work, "switch", "-q", "claude/done")
	task := cardIn(t, st, work)

	code, out, body := walkDiffGet(t, s, task.ID)
	if code != http.StatusOK || out.Landed == nil || out.Landed.Subject != "Merge claude/done" || out.Diff != "" {
		t.Errorf("%d %s", code, body)
	}
}

func TestWalkDiffProbeAndSummaryLeaveThePatchOut(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	git(t, work, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "a")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("a\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	task := cardIn(t, st, work)

	if code, out, body := walkDiffQuery(t, s, task.ID, "?probe=1"); code != http.StatusOK || out.Diff != "" {
		t.Errorf("probe: %d %s", code, body)
	}
	code, out, body := walkDiffQuery(t, s, task.ID, "?summary=1")
	if code != http.StatusOK || out.Diff != "" || out.Modes["unstaged"] != 1 {
		t.Errorf("summary: %d %s", code, body)
	}
}

// A board resyncs its walk every four seconds, and on Windows each git costs real CPU.
func TestWalkDiffOfAnUnchangedTreeRunsNoGitPerFile(t *testing.T) {
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "feature")
	write("base.txt", "base\nedited\n")
	for _, f := range []string{"n1.txt", "n2.txt", "n3.txt", "n4.txt", "n5.txt"} {
		write(f, f+"\n")
	}
	task := cardIn(t, st, work)
	// Git off Windows stats in whole seconds, so each settle takes its own second or a same-size edit reads as clean.
	then := time.Now().Add(-time.Hour).Truncate(time.Second)
	skew := time.Duration(0)
	s.hk.walkNow = func() time.Time { return time.Now().Add(skew) }
	settle := func() {
		t.Helper()
		skew += walkMaxAge + time.Second // a change that leaves the index alone shows once the entry is old
		then = then.Add(-time.Second)
		if err := filepath.WalkDir(work, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			if err != nil || d.IsDir() {
				return err
			}
			return os.Chtimes(p, then, then)
		}); err != nil {
			t.Fatal(err)
		}
	}
	trace := filepath.Join(t.TempDir(), "trace.txt")
	t.Setenv("GIT_TRACE", trace)
	spawns := func() int {
		raw, _ := os.ReadFile(trace)
		// gitexec rereads the hook names while .git is under two seconds old, which a fast run always is.
		return strings.Count(string(raw), "trace: built-in: git ") -
			strings.Count(string(raw), "trace: built-in: git config -z --show-scope --show-origin --list")
	}
	same := func(why string, want ...string) {
		t.Helper()
		code, out, body := walkDiffGet(t, s, task.ID)
		fresh, _, err := walkModeAnswer(context.Background(), work, "")
		if code != http.StatusOK || err != nil || !reflect.DeepEqual(out, fresh) {
			t.Fatalf("%s: %d %v\n%s\nnot\n%+v", why, code, err, body, fresh)
		}
		for _, w := range want {
			if !strings.Contains(out.Diff, w) {
				t.Errorf("%s: the patch has no %s:\n%s", why, w, out.Diff)
			}
		}
	}

	settle()
	first := spawns()
	walkDiffGet(t, s, task.ID)
	cold := spawns() - first
	walkDiffGet(t, s, task.ID)
	warm := spawns()
	_, _, before := walkDiffGet(t, s, task.ID)
	_, _, after := walkDiffGet(t, s, task.ID)
	again := spawns() - warm
	t.Logf("gits: first walk %d, each resync of the unchanged tree %d", cold, again/2)
	if again > 2*4 || before != after {
		t.Errorf("two resyncs of an unchanged tree ran %d gits, answers equal %v", again, before == after)
	}

	write("base.txt", "base\nedited twice\n")
	settle()
	same("a dirty file edited again", "+edited twice")
	write("one.txt", "ONE edited\n")
	settle()
	same("a clean tracked file edited", "+ONE")
	write("n1.txt", "N1\n")
	settle()
	same("a new file edited", "+N1")
	git(t, work, "update-ref", "refs/heads/main", "HEAD")
	settle()
	same("the base moved to HEAD")
	if _, out, _ := walkDiffGet(t, s, task.ID); len(out.Commits) != 0 {
		t.Errorf("the base moved to HEAD but the walk still names %v", out.Commits)
	}
}

// A cache hit must stat, not spawn git: the board resyncs every card's walk every few seconds.
func TestWalkDiffCacheHitSpawnsNoGitAndAChangeMisses(t *testing.T) {
	s, st, work := fileServer(t)
	write := walkRepo(t, work, "feature")
	task := cardIn(t, st, work)
	skew := time.Duration(0)
	s.hk.walkNow = func() time.Time { return time.Now().Add(skew) }
	// Let the files age past walkRacy so the walk is cacheable.
	old := time.Now().Add(-time.Hour)
	if err := filepath.WalkDir(filepath.Join(work, ".git"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return os.Chtimes(p, old, old)
	}); err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(t.TempDir(), "trace.txt")
	t.Setenv("GIT_TRACE", trace)
	// The handler still runs one rev-parse per request to confine the card; the walk's own gits, status first, are the cost.
	gits := func() int {
		raw, _ := os.ReadFile(trace)
		return strings.Count(string(raw), "trace: built-in: git ") -
			strings.Count(string(raw), "trace: built-in: git config -z --show-scope --show-origin --list") -
			strings.Count(string(raw), "trace: built-in: git rev-parse --show-toplevel")
	}
	walkDiffGet(t, s, task.ID)
	warm := gits()
	if warm == 0 {
		t.Fatal("the first walk ran no git, so the trace counts nothing")
	}
	walkDiffGet(t, s, task.ID)
	walkDiffGet(t, s, task.ID)
	if n := gits() - warm; n != 0 {
		t.Errorf("a cache hit ran %d gits, want 0", n)
	}

	skew += walkMaxAge + time.Second
	walkDiffGet(t, s, task.ID)
	if gits() == warm {
		t.Error("an entry older than walkMaxAge ran no git status")
	}

	write("two.txt", "two\n")
	git(t, work, "add", "two.txt")
	git(t, work, "commit", "-q", "-m", "two")
	mid := gits()
	_, out, _ := walkDiffGet(t, s, task.ID)
	if gits() == mid {
		t.Error("a new commit did not miss the cache")
	}
	if !strings.Contains(out.Diff, "two.txt") {
		t.Errorf("the walk after a commit lacks two.txt:\n%s", out.Diff)
	}
}
