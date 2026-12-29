//go:build integration

package daemon

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/store"
)

const expiredFrame = "\x1b[H\x1b[2J> hello\r\n  Login reached its time limit · Please run /login\r\n" + frameRule + "\r\n❯ \r\n" + frameRule + "\r\n"

func credsAt(t *testing.T, mod time.Time) string {
	t.Helper()
	p := filepath.ToSlash(filepath.Join(t.TempDir(), ".credentials.json"))
	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
	return p
}

func limitCycle(t *testing.T, d *Daemon, id string) uint64 {
	t.Helper()
	gen, ok := d.Nctx.Claim(id, &cycle.NewContext{Step: cycle.NewContextLimit, Since: time.Now(), Kick: make(chan struct{}, 1),
		Prompted: 1, Armed: true})
	if !ok {
		t.Fatal("could not claim a cycle")
	}
	return gen
}

func TestAnExpiredLoginWithNewerCredentialsRestartsTheSessionAndSaysItAgain(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, _ := runningCard(t, d, expiredFrame, time.Minute)
	d.login.credsPath = credsAt(t, time.Now())
	if err := d.st.AppendEvent(task.ID, store.EventPrompted, map[string]any{"text": "do the thing", "from": "orchestrator"}); err != nil {
		t.Fatal(err)
	}
	limitCycle(t, d, task.ID)
	called := make(chan string, 1)
	var heldDuring bool
	d.login.restart = func(id string) (*store.Task, error) {
		heldDuring = d.Nctx.Get(id).Restarting
		called <- id
		return nil, nil
	}

	d.watchExpiredLogin()
	select {
	case id := <-called:
		if id != task.ID {
			t.Fatalf("restarted %s", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the session was not restarted")
	}
	deadline := time.Now().Add(5 * time.Second)
	for d.Wake.Get(task.ID) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond) // wait: polled under the 5s deadline above
	}
	w := d.Wake.Get(task.ID)
	if w == nil || w.Text != "do the thing" {
		t.Fatalf("wake %+v, wanted the pending prompt said again", w)
	}
	nc := d.Nctx.Get(task.ID)
	if !heldDuring || nc == nil || nc.Restarting || nc.Prompted != 0 || nc.Step != cycle.NewContextLimit {
		t.Fatalf("cycle held=%v now %+v, wanted held across the restart and asking again after it", heldDuring, nc)
	}
}

func TestAnExpiredLoginWithOldCredentialsShowsTheChipAndEndsTheCycle(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, run := runningCard(t, d, expiredFrame, time.Minute)
	d.login.credsPath = credsAt(t, run.started.Add(-time.Hour))
	d.login.restart = func(string) (*store.Task, error) {
		t.Error("restarted on credentials that are not newer")
		return nil, nil
	}
	limitCycle(t, d, task.ID)

	d.watchExpiredLogin()
	e := d.launchStuck(task, time.Now())
	if e == nil || e.Source != NoticeLoginExpired || !strings.Contains(e.Text, "login expired") {
		t.Fatalf("escalation %+v, wanted login expired", e)
	}
	if nc := d.Nctx.Get(task.ID); nc == nil || !strings.Contains(nc.Expired, "/login") {
		t.Fatalf("cycle %+v, wanted it ended with the login reason", nc)
	}
}

func TestALaunchOnARoomWithNoLoginIsRefused(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	d.login.signedOut = func() bool { return true }
	err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"})
	if err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("launch answered %v, wanted not signed in", err)
	}
	if err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "no-such-runner"}); err != nil {
		t.Fatalf("a harness that is not claude was refused: %v", err)
	}
}

func TestALaunchIsRefusedWhenTheRunnerProbeSaysSignedOutAndAsksAgainEveryTime(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	var asked int
	state := "out"
	d.login.probe = func(string) string { asked++; return state }
	for i := 0; i < 2; i++ {
		err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"})
		if err == nil || !strings.Contains(err.Error(), "runner claude is not signed in") ||
			!strings.Contains(err.Error(), "claude auth login") || !strings.Contains(err.Error(), d.RoomWord()) {
			t.Fatalf("launch answered %v, wanted the room, the runner and the command", err)
		}
	}
	if asked != 2 {
		t.Fatalf("probed %d times, a signed out answer must not be cached", asked)
	}
	state = "in"
	for i := 0; i < 3; i++ {
		if err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"}); err != nil {
			t.Fatalf("signed in launch refused: %v", err)
		}
	}
	if asked != 3 {
		t.Fatalf("probed %d times, a signed in answer must be cached", asked)
	}
}

func TestALaunchIsRefusedUntilClaudeHasFinishedItsFirstRunSetup(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	d.login.probe = func(string) string { return "in" }
	done := false
	d.login.onboarded = func() bool { return done }
	err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"})
	if err == nil || !strings.Contains(err.Error(), "first-run setup") || !strings.Contains(err.Error(), d.RoomWord()) {
		t.Fatalf("launch answered %v, wanted the first-run setup refusal", err)
	}
	done = true
	if err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"}); err != nil {
		t.Fatalf("launch refused after setup: %v", err)
	}
}

func TestTheCapabilityTickFillsTheReadinessCacheSoALaunchPaysNoCheck(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	var asked int
	d.login.probe = func(string) string { asked++; return "in" }
	d.checkClaudeReadyOnTick()
	if err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"}); err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("probed %d times, the tick should have paid the only one", asked)
	}
}

func TestOnboardingIsUnknownWhenTheConfigFileIsMissingAndRefusesOnlyWhenItSaysNotDone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for p, want := range map[string]bool{
		filepath.Join(dir, "missing.json"):                      true,
		write("done.json", `{"hasCompletedOnboarding":true}`):   true,
		write("false.json", `{"hasCompletedOnboarding":false}`): false,
		write("absent.json", `{}`):                              false,
	} {
		if got := onboardedAt(p); got != want {
			t.Errorf("%s: %v, want %v", filepath.Base(p), got, want)
		}
	}
}

func TestConcurrentLaunchesShareOneReadinessCheck(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	var asked atomic.Int32
	d.login.probe = func(string) string {
		time.Sleep(50 * time.Millisecond) // wait: a slow probe, so the concurrent launches overlap
		if asked.Add(1) > 1 {
			return "out"
		}
		return "in"
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"}); err != nil {
				t.Errorf("signed in launch refused: %v", err)
			}
		}()
	}
	wg.Wait()
	if n := asked.Load(); n != 1 {
		t.Fatalf("probed %d times, concurrent launches must share one check", n)
	}
}

// sg4-control: claude auth status exits 1 (loggedIn false) while the room's sessions run on the credentials file.
func TestALaunchTrustsTheCredentialsFileOverClaudeAuthStatus(t *testing.T) {
	for _, n := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		t.Setenv(n, "")
	}
	d := testDaemon(t)
	d.login.probe = nil
	fe := &fakeExec{}
	fe.install(t, d)
	d.hk.preflightRun = func(_ context.Context, exe string, args []string, _ io.Writer) error {
		fe.mu.Lock()
		fe.runs = append(fe.runs, append([]string{exe}, args...))
		fe.mu.Unlock()
		return errors.New("exit status 1")
	}
	d.login.credsPath = credsAt(t, time.Now())
	if err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"}); err != nil {
		t.Fatalf("launch refused with the credentials file there: %v", err)
	}
	if len(fe.runs) != 0 {
		t.Fatalf("ran %v, the credentials file is the answer", fe.runs)
	}

	d = testDaemon(t)
	d.login.probe = nil
	fe.install(t, d)
	d.hk.preflightRun = func(context.Context, string, []string, io.Writer) error { return errors.New("exit status 1") }
	d.login.credsPath = filepath.ToSlash(filepath.Join(t.TempDir(), ".credentials.json"))
	d.login.home = t.TempDir()
	err := d.launchNeedsLogin(shared.LaunchRequest{Harness: "claude"})
	if err == nil || !strings.Contains(err.Error(), "runner claude is not signed in") {
		t.Fatalf("launch answered %v, wanted not signed in with no file and claude saying out", err)
	}
}

func TestATokenInTheRoomAuthFileCountsAsSignedIn(t *testing.T) {
	d := testDaemon(t)
	d.login.probe = nil
	d.login.home = t.TempDir()
	d.login.credsPath = filepath.ToSlash(filepath.Join(t.TempDir(), ".credentials.json"))
	d.hk.preflightLook = func(name string) (string, error) { return "/fake/" + name, nil }
	d.hk.preflightRun = func(context.Context, string, []string, io.Writer) error { return errors.New("exit status 1") }
	for _, n := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		t.Setenv(n, "")
	}
	h, err := d.st.Harness("claude")
	if err != nil {
		t.Fatal(err)
	}
	if why := d.checkClaudeReady(h); !strings.Contains(why, "setup-token") {
		t.Fatalf("no sign in answered %q, wanted setup-token named", why)
	}
	if !strings.Contains(notSignedInSay, "setup-token") || strings.Contains(notSignedInSay, "/login here") {
		t.Fatalf("the refusal %q does not say where to sign in", notSignedInSay)
	}
	dir := filepath.Join(d.login.home, ".atrium", "room-auth")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "env"), []byte("CLAUDE_CODE_OAUTH_TOKEN=sk-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !d.roomAuthSignedIn() {
		t.Fatal("a room-auth token did not count as signed in")
	}
	if why := d.checkClaudeReady(h); strings.Contains(why, "not signed in") {
		t.Fatalf("a room-auth token was refused: %q", why)
	}
	if got := d.signedInState("claude"); got != "in" {
		t.Fatalf("signedInState with a room-auth token = %q", got)
	}
}
