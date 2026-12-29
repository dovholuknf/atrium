//go:build integration

package daemon

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/nowindow"
	"github.com/dovholuknf/atrium/internal/base/testdiag"
)

// hubWtGitBound is how long one git of these tests may run. A local git is well under a second.
const hubWtGitBound = time.Minute

func hubWtGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := hubWtGitRun(dir, hubWtGitBound, nil, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

// hubWtGitRun is one bounded git. WaitDelay ends the wait even when a grandchild still holds the output pipes.
func hubWtGitRun(dir string, bound time.Duration, stdin *os.File, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	c := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_TERMINAL_PROMPT=0")
	if stdin != nil {
		c.Stdin = stdin
	}
	c.WaitDelay = 5 * time.Second
	nowindow.Hide(c)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return strings.TrimSpace(out.String()), err
}

// watchHang dumps every goroutine to testdiag's file if t is still running after `after`, so a hang on a runner
// leaves its stack behind even when the package timeout kills the binary.
func watchHang(t *testing.T, after time.Duration) {
	var mu sync.Mutex
	done := false
	tm := time.AfterFunc(after, func() {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			testdiag.Dump(t, "still running after "+after.String())
		}
	})
	t.Cleanup(func() {
		tm.Stop()
		mu.Lock()
		done = true
		mu.Unlock()
	})
}

func TestHubWtGitIsBounded(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	defer func() { _ = w.Close() }()
	start := time.Now()
	// hash-object --stdin reads until EOF, and the pipe is never closed: a git that would wait forever.
	if _, err := hubWtGitRun(t.TempDir(), time.Second, r, "hash-object", "--stdin"); err == nil {
		t.Fatal("a git that never ends answered no error")
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("a hung git held the test %v", took)
	}
}

func TestScopeHubRemoteIsWorktreeOnly(t *testing.T) {
	watchHang(t, 2*time.Minute)
	main := t.TempDir()
	hubWtGit(t, main, "init", "-q", "-b", "main")
	hubWtGit(t, main, "commit", "-q", "--allow-empty", "-m", "x")
	other := "http://127.0.0.1:7787/git/hub/github/o/r.git"
	hubWtGit(t, main, "remote", "add", "hub", other)
	wt := filepath.Join(t.TempDir(), "wt")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "w", wt)

	d := &Daemon{hk: *testHooks()}

	d.initServices()
	d.HubGit.Agent = "127.0.0.1:7777"
	d.scopeHubRemote(wt)

	if got := hubWtGit(t, wt, "config", "remote.hub.url"); got != "http://127.0.0.1:7777/git/hub/github/o/r.git" {
		t.Fatalf("worktree url = %s", got)
	}
	if got := hubWtGit(t, main, "config", "remote.hub.url"); got != other {
		t.Fatalf("main checkout url changed: %s", got)
	}
}

func TestScopeHubRemoteIgnoresPlainDirInsideCheckout(t *testing.T) {
	watchHang(t, 2*time.Minute)
	main := t.TempDir()
	hubWtGit(t, main, "init", "-q", "-b", "main")
	other := "http://127.0.0.1:7787/git/hub/github/o/r.git"
	hubWtGit(t, main, "remote", "add", "hub", other)
	sub := filepath.Join(main, "cards", "c")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{hk: *testHooks()}
	d.initServices()
	d.HubGit.Agent = "127.0.0.1:7777"
	d.scopeHubRemote(sub)
	if got := hubWtGit(t, main, "config", "remote.hub.url"); got != other {
		t.Fatalf("enclosing checkout url changed: %s", got)
	}
	if _, err := os.Stat(filepath.Join(main, ".git", "config.worktree")); err == nil {
		t.Fatal("config.worktree written")
	}
}

func TestScopeHubRemoteNoOps(t *testing.T) {
	watchHang(t, 2*time.Minute)
	d := &Daemon{hk: *testHooks()}
	d.initServices()
	d.HubGit.Agent = "127.0.0.1:7777"
	d.scopeHubRemote(t.TempDir()) // not a git dir

	r := t.TempDir()
	hubWtGit(t, r, "init", "-q")
	d.scopeHubRemote(r) // no hub remote
	hubWtGit(t, r, "remote", "add", "hub", "https://github.com/o/r.git")
	d.scopeHubRemote(r) // not a forwarder
	if got := hubWtGit(t, r, "config", "remote.hub.url"); got != "https://github.com/o/r.git" {
		t.Fatalf("url changed: %s", got)
	}
}

func TestScopeHubRemoteLeavesOneUrlPerWorktree(t *testing.T) {
	watchHang(t, 2*time.Minute)
	main := t.TempDir()
	hubWtGit(t, main, "init", "-q", "-b", "main")
	hubWtGit(t, main, "commit", "-q", "--allow-empty", "-m", "x")
	a := "http://127.0.0.1:7787/git/hub/github/o/r.git"
	b := "http://127.0.0.1:7777/git/hub/github/o/r.git"
	hubWtGit(t, main, "remote", "add", "hub", a)
	sib := filepath.Join(t.TempDir(), "sib")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "s", sib)
	wt := filepath.Join(t.TempDir(), "wt")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "w", wt)

	d := &Daemon{}

	d.initServices()
	d.HubGit.Agent = "127.0.0.1:7777"
	d.scopeHubRemote(wt)
	d.scopeHubRemote(wt) // idempotent

	for dir, want := range map[string]string{wt: b, main: a, sib: a} {
		if got := hubWtGit(t, dir, "config", "--get-all", "remote.hub.url"); got != want {
			t.Fatalf("%s urls = %q, want %q", dir, got, want)
		}
	}
}

func TestScopeHubRemoteRepairsDoubleUrl(t *testing.T) {
	watchHang(t, 2*time.Minute)
	main := t.TempDir()
	hubWtGit(t, main, "init", "-q", "-b", "main")
	hubWtGit(t, main, "commit", "-q", "--allow-empty", "-m", "x")
	a := "http://127.0.0.1:7787/git/hub/github/o/r.git"
	b := "http://127.0.0.1:7777/git/hub/github/o/r.git"
	hubWtGit(t, main, "remote", "add", "hub", a)
	wt := filepath.Join(t.TempDir(), "wt")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "w", wt)
	// the old behaviour: a second url in the worktree
	hubWtGit(t, main, "config", "extensions.worktreeConfig", "true")
	hubWtGit(t, wt, "config", "--worktree", "remote.hub.url", b)
	if n := len(strings.Fields(hubWtGit(t, wt, "config", "--get-all", "remote.hub.url"))); n != 2 {
		t.Fatalf("setup should double the url, got %d", n)
	}

	d := &Daemon{}

	d.initServices()
	d.HubGit.Agent = "127.0.0.1:7777"
	d.scopeHubRemote(wt)

	if got := hubWtGit(t, wt, "config", "--get-all", "remote.hub.url"); got != b {
		t.Fatalf("worktree urls = %q", got)
	}
	if got := hubWtGit(t, main, "config", "--get-all", "remote.hub.url"); got != a {
		t.Fatalf("main urls = %q", got)
	}
}

func TestScopeHubRemoteWorktreeAddedAfterTheMove(t *testing.T) {
	watchHang(t, 2*time.Minute)
	main := t.TempDir()
	hubWtGit(t, main, "init", "-q", "-b", "main")
	hubWtGit(t, main, "commit", "-q", "--allow-empty", "-m", "x")
	a := "http://127.0.0.1:7787/git/hub/github/o/r.git"
	b := "http://127.0.0.1:7777/git/hub/github/o/r.git"
	hubWtGit(t, main, "remote", "add", "hub", a)
	first := filepath.Join(t.TempDir(), "first")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "f", first)
	d := &Daemon{}
	d.initServices()
	d.HubGit.Agent = "127.0.0.1:7777"
	d.scopeHubRemote(first) // the move: .git/config loses the url

	late := filepath.Join(t.TempDir(), "late")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "l", late)
	// some git versions copy main's config.worktree into a new worktree: make it start with none either way
	hubWtGit(t, late, "config", "--worktree", "--unset-all", "remote.hub.url")
	d.scopeHubRemote(late)

	for dir, want := range map[string]string{late: b, first: b, main: a} {
		if got := hubWtGit(t, dir, "config", "--get-all", "remote.hub.url"); got != want {
			t.Fatalf("%s urls = %q, want %q", dir, got, want)
		}
	}
}

func TestScopeHubRemoteSkipsWalkWhenSharedConfigHasNoUrl(t *testing.T) {
	watchHang(t, 2*time.Minute)
	main := t.TempDir()
	hubWtGit(t, main, "init", "-q", "-b", "main")
	hubWtGit(t, main, "commit", "-q", "--allow-empty", "-m", "x")
	a := "http://127.0.0.1:7787/git/hub/github/o/r.git"
	b := "http://127.0.0.1:7777/git/hub/github/o/r.git"
	hubWtGit(t, main, "remote", "add", "hub", a)
	first := filepath.Join(t.TempDir(), "first")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "f", first)
	d := &Daemon{}
	d.initServices()
	d.HubGit.Agent = "127.0.0.1:7777"
	d.scopeHubRemote(first) // the move: .git/config loses the url

	other := filepath.Join(t.TempDir(), "other")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "o", other)
	late := filepath.Join(t.TempDir(), "late")
	hubWtGit(t, main, "worktree", "add", "-q", "-b", "l", late)
	hubWtGit(t, other, "config", "--worktree", "--unset-all", "remote.hub.url")
	hubWtGit(t, late, "config", "--worktree", "--unset-all", "remote.hub.url")
	d.scopeHubRemote(late)

	if got := hubWtGit(t, late, "config", "--get-all", "remote.hub.url"); got != b {
		t.Fatalf("late urls = %q, want %q", got, b)
	}
	if got, _ := hubWtGitRun(other, hubWtGitBound, nil, "config", "--worktree", "--get-all", "remote.hub.url"); got != "" {
		t.Fatalf("other worktree was walked and got %q", got)
	}
}

func TestSameDirFoldsCaseOnlyWhereTheMachineDoes(t *testing.T) {
	folds := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if got := sameDir("C:/Work", "c:/work"); got != folds {
		t.Errorf("sameDir of two spellings = %v, this machine folds case = %v", got, folds)
	}
}
