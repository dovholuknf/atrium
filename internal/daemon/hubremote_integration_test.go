//go:build integration

package daemon

import (
	"github.com/dovholuknf/atrium/internal/daemon/home"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/store"
)

// launchDump launches the env-dump helper as a runner and answers its environment, upper-cased by name.
func launchDump(t *testing.T, d *Daemon, req shared.LaunchRequest) map[string]string {
	t.Helper()
	t.Setenv("ATRIUM_TEST_ENV_DUMP", "1")
	if _, err := d.st.SaveHarness(store.Harness{
		ID: "envdump", Label: "env dump", Enabled: true, LaunchMode: store.LaunchPTY,
		Cmd: os.Args[0], Args: []string{"-test.run=^TestHelperEnvDump$"}, Env: req.Env,
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	req.Harness, req.Cwd, req.SpawnedBy, req.Env = "envdump", dir, store.HumanLauncher, nil
	_, _ = d.Launch(req)
	var raw []byte
	testwait.Eventually(t, 10*time.Second, "the runner to write its environment", func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "env.txt"))
		raw = b
		return err == nil
	})
	seen := map[string]string{}
	for _, kv := range strings.Split(string(raw), "\n") {
		if i := strings.Index(kv, "="); i > 0 {
			seen[strings.ToUpper(kv[:i])] = kv[i+1:]
		}
	}
	return seen
}

// testGitIsolation is a GIT_CONFIG_ variable that internal/testguard sets for every test, and not one of the
// token-carrying GIT_CONFIG_COUNT, GIT_CONFIG_KEY_n and GIT_CONFIG_VALUE_n these tests look for.
func testGitIsolation(k string) bool {
	k = strings.ToUpper(k)
	return k == "GIT_CONFIG_GLOBAL" || k == "GIT_CONFIG_NOSYSTEM"
}

func gitEnvOf(seen map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range seen {
		if strings.HasPrefix(k, "GIT_CONFIG_") && !testGitIsolation(k) {
			out[k] = v
		}
	}
	return out
}

func TestACardsLaunchEnvCarriesItsGitTokenScopedToTheForwarder(t *testing.T) {
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	// A room started from inside another card: its token must not be passed on to this one.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "http.http://127.0.0.1:7777/git/.extraHeader")
	t.Setenv("GIT_CONFIG_VALUE_0", gitsync.HeaderCardToken+": other-card.deadbeef")

	seen := launchDump(t, d, shared.LaunchRequest{})
	id := seen["ATRIUM_TASK_ID"]
	g := gitEnvOf(seen)
	if g["GIT_CONFIG_COUNT"] != "1" ||
		g["GIT_CONFIG_KEY_0"] != "http.http://127.0.0.1:7777/git/.extraHeader" {
		t.Fatalf("the card's git env: %v", g)
	}
	v := g["GIT_CONFIG_VALUE_0"]
	if !strings.HasPrefix(v, gitsync.HeaderCardToken+": "+id+".") || strings.Contains(v, "other-card") {
		t.Fatalf("the header is %q, want this card's token (%s)", v, id)
	}
	// never bare, never in a repository's config or the card's args
	for k, val := range g {
		if strings.HasPrefix(k, "GIT_CONFIG_KEY_") && (val == "http.extraHeader" || strings.HasSuffix(val, ".extraHeader") && !strings.Contains(val, "127.0.0.1:7777/git/")) {
			t.Fatalf("an unscoped header key: %s=%s", k, val)
		}
	}
	// The helper exits at once, and a card that exits loses its token: the room forgets it and the forwarder
	// stops accepting it. (Revoked when the card exits.)
	tok := strings.TrimPrefix(v, gitsync.HeaderCardToken+": ")
	testwait.Eventually(t, 10*time.Second, "the room to let go of the exited card's git token", func() bool {
		d.HubGit.Mu.Lock()
		defer d.HubGit.Mu.Unlock()
		_, held := d.HubGit.Issued[id]
		return !held
	})
	if _, ok := d.HubGit.Cards.Check(tok); ok {
		t.Fatal("an exited card's token is still accepted by the forwarder")
	}
	// the room never keeps a copy where the board shows card details
	if task, err := d.st.Get(id); err != nil || strings.Contains(task.Why+task.Title, tok) {
		t.Fatalf("the token leaked into the card: %v", err)
	}
}

func TestACardThatRunsOutsideCodeGetsNoGitTokenInItsEnv(t *testing.T) {
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	for name, req := range map[string]shared.LaunchRequest{
		"flag": {OutsideCode: true},
		"tag":  {Tags: []string{home.OutsideCodeTag}},
	} {
		seen := launchDump(t, d, req)
		if g := gitEnvOf(seen); len(g) != 0 {
			t.Errorf("%s: a card that runs outside code has a git env: %v", name, g)
		}
		d.HubGit.Mu.Lock()
		n := len(d.HubGit.Issued)
		d.HubGit.Mu.Unlock()
		if n != 0 {
			t.Errorf("%s: the room minted a token for it", name)
		}
	}
}

func TestAHarnessGitConfigIsContinuedNotReplaced(t *testing.T) {
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	seen := launchDump(t, d, shared.LaunchRequest{Env: map[string]string{
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "user.name", "GIT_CONFIG_VALUE_0": "Worker"}})
	g := gitEnvOf(seen)
	if g["GIT_CONFIG_COUNT"] != "2" || g["GIT_CONFIG_KEY_0"] != "user.name" || g["GIT_CONFIG_VALUE_0"] != "Worker" ||
		!strings.HasSuffix(g["GIT_CONFIG_KEY_1"], "/git/.extraHeader") {
		t.Fatalf("the git env: %v", g)
	}
}

// A PR's tests and `prove` run from the PR runner, which builds its environment from the room's own with atrium's
// taint filter. A card's token in the room's environment (a room started from inside a card) must not be in it.
func TestAPRRunnersCommandsAndForksHaveNoGitTokenInTheirEnv(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "http.http://127.0.0.1:7777/git/.extraHeader")
	t.Setenv("GIT_CONFIG_VALUE_0", gitsync.HeaderCardToken+": C1.abc")
	for _, env := range [][]string{
		childEnvFrom(os.Environ(), nil, map[string]string{"GIT_TERMINAL_PROMPT": "0"}),
		childEnvFrom(os.Environ(), nil, map[string]string{"ATRIUM_PERM_GATE": "off"}),
	} {
		for _, kv := range env {
			if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(strings.ToUpper(k), "GIT_CONFIG_") && !testGitIsolation(k) || strings.Contains(kv, gitsync.HeaderCardToken) {
				t.Fatalf("a PR runner's environment carries %q", kv)
			}
		}
	}
}

func TestGitPushIsRefusedWhenTheRoomOrTheCardSaysNo(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	task := plainTask(t, d, "pusher")
	if _, err := d.GitPush("no-such-card", "fix/x"); err == nil {
		t.Fatal("pushed for a card that is not there")
	}
	if err := d.st.SetSetting(store.SettingGitPush, "none"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GitPush(task.ID, "fix/x"); err == nil || !strings.Contains(err.Error(), "git.push is none") {
		t.Fatalf("git.push none: %v", err)
	}
	if err := d.st.SetSetting(store.SettingGitPush, "hub"); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetTags(task.ID, []string{home.OutsideCodeTag}); err != nil {
		t.Skipf("no way to tag a card here: %v", err)
	}
	if _, err := d.GitPush(task.ID, "fix/x"); err == nil || !strings.Contains(err.Error(), "not the room's own") {
		t.Fatalf("outside code: %v", err)
	}
	if _, err := d.GitPush(task.ID, "+fix/x"); err == nil {
		t.Fatal("a + refspec was taken")
	}
}

func TestACardLosesItsTokenWhenItIsNoLongerRunning(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task := plainTask(t, d, "finisher")
	tok, err := d.HubGit.Cards.Mint(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := d.HubGit.Cards.Check(tok); !ok || id != task.ID {
		t.Fatal("a running card's token was refused")
	}
	if err := d.st.SetStatus(task.ID, store.StatusDead); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.HubGit.Cards.Check(tok); ok {
		t.Fatal("a dead card's token was accepted")
	}
	d.RevokeHubGit(task.ID, time.Time{})
}

func TestAResumedDoneCardKeepsItsTokenWhileItsRunnerIsUp(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task := plainTask(t, d, "woken")
	tok, err := d.HubGit.Cards.Mint(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetStatus(task.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.HubGit.Cards.Check(tok); ok {
		t.Fatal("a done card with no runner kept its token")
	}
	typedRunner(t, d, task.ID)
	if id, ok := d.HubGit.Cards.Check(tok); !ok || id != task.ID {
		t.Fatal("a resumed card's token was refused while its runner is up")
	}
}

func TestTheForwarderRouteIsOnTheAgentListenerAndTheTokenOpensNothingElse(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	base := "http://" + d.opts.AgentAddr
	task := plainTask(t, d, "walker")
	tok, _ := d.HubGit.Cards.Mint(task.ID)
	do := func(path string, withToken bool) (int, string) {
		req, _ := http.NewRequest("GET", base+path, nil)
		if withToken {
			req.Header.Set(gitsync.HeaderCardToken, tok)
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	// The route is mounted: with a good token and no hub it says so, in the forwarder's own words, and with no
	// token it says that instead.
	code, body := do("/git/hub/github/o/r.git/info/refs?service=git-upload-pack", true)
	if code != 200 || !strings.Contains(body, "not attached to a hub") {
		t.Fatalf("the forwarder route with a token: %d %q", code, body)
	}
	if code, body := do("/git/hub/github/o/r.git/info/refs?service=git-receive-pack", false); code != 401 || !strings.Contains(body, "atrium token") {
		t.Fatalf("the forwarder route with none: %d %q", code, body)
	}
	// The token is not a credential for anything else on the agent listener.
	for _, p := range []string{"/peers", "/hooks-changed", "/session", "/permission"} {
		before, _ := do(p, false)
		after, _ := do(p, true)
		if before != after {
			t.Errorf("%s answers %d without the token and %d with it", p, before, after)
		}
	}
}

// A GIT_CONFIG_* an inherited environment carries (a room started from inside a card) is not passed to a runner.
func TestInheritedGitConfigIsTaintedForLaunchedRunners(t *testing.T) {
	t.Parallel()
	for _, k := range []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_CONFIG_VALUE_12", "git_config_value_1"} {
		if !inheritedTaint(k) {
			t.Errorf("%s is passed to launched runners", k)
		}
	}
	// Only those: the operator's own git settings elsewhere in GIT_* are not this filter's business.
	if inheritedTaint("GIT_CONFIG_GLOBAL") {
		t.Error("GIT_CONFIG_GLOBAL was tainted too")
	}
}

// A resume mints its token before it registers the new runner, so the old run's late exit must not take it away.
func TestAnOldRunsExitDoesNotRevokeTheTokenOfAResume(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	task := plainTask(t, d, "resumer")
	oldStarted := time.Now()
	clockMoves(t)
	into := map[string]string{}
	d.HubGitEnv(task.ID, false, nil, into) // the resume's launch
	tok := strings.TrimPrefix(into["GIT_CONFIG_VALUE_0"], gitsync.HeaderCardToken+": ")
	d.RevokeHubGit(task.ID, oldStarted) // the old runner's awaitExit
	if id, ok := d.HubGit.Cards.Check(tok); !ok || id != task.ID {
		t.Fatal("the old run's exit revoked the resumed card's new token")
	}
	// The new run's own exit does revoke it.
	d.RevokeHubGit(task.ID, time.Now())
	if _, ok := d.HubGit.Cards.Check(tok); ok {
		t.Fatal("the token survived its own run's exit")
	}
}

// A listener bound to one address is reached at that address. Only a wildcard bind is reached at loopback.
func TestAgentAddrIsKeptForASpecificBindAndMappedForAWildcard(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	for _, c := range []struct {
		in   net.Addr
		want string
	}{
		{&net.TCPAddr{IP: net.ParseIP("192.168.1.7"), Port: 7777}, "192.168.1.7:7777"},
		{&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7777}, "127.0.0.1:7777"},
		{&net.TCPAddr{IP: net.IPv4zero, Port: 7777}, "127.0.0.1:7777"},
		{&net.TCPAddr{IP: net.IPv6unspecified, Port: 7777}, "127.0.0.1:7777"},
	} {
		d.SetAgentAddr(c.in)
		if got := d.AgentAddr(); got != c.want {
			t.Errorf("%v: %s, want %s", c.in, got, c.want)
		}
	}
}

func TestARunnerKeptThroughARoomRestartKeepsItsGitToken(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	task := plainTask(t, d, "reattached")
	env := map[string]string{}
	d.HubGitEnv(task.ID, false, nil, env)
	header := env["GIT_CONFIG_VALUE_0"]
	tok := strings.TrimPrefix(header, gitsync.HeaderCardToken+": ")
	if tok == header || tok == "" {
		t.Fatalf("launch put no token in the environment: %q", header)
	}

	again := &Daemon{hk: *testHooks(), st: d.st}

	again.initServices()
	again.HubGit.Cards = &gitsync.CardTokens{Live: func(string) bool { return true }}
	again.RestoreHubGit()
	if id, ok := again.HubGit.Cards.Check(tok); !ok || id != task.ID {
		t.Fatal("the restarted room refused the token the runner was launched with")
	}
	if again.HubGit.Issued[task.ID].Tok != "" {
		t.Fatal("the clear token was restored from the store")
	}
	toks, err := d.st.GitTokens()
	if err != nil || len(toks) != 1 {
		t.Fatalf("kept tokens: %v %v", toks, err)
	}
	if strings.Contains(toks[0].Hash, tok[strings.LastIndexByte(tok, '.')+1:]) {
		t.Fatal("the table holds the secret")
	}

	again.RevokeHubGit(task.ID, time.Time{})
	third := &Daemon{hk: *testHooks(), st: d.st}
	third.initServices()
	third.HubGit.Cards = &gitsync.CardTokens{Live: func(string) bool { return true }}
	third.RestoreHubGit()
	if _, ok := third.HubGit.Cards.Check(tok); ok {
		t.Fatal("a revoked token came back after a restart")
	}
}

func TestTheRoomPushesForAReattachedCardWithoutReplacingItsToken(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	task := plainTask(t, d, "reattached-pusher")
	env := map[string]string{}
	d.HubGitEnv(task.ID, false, nil, env)
	runner := strings.TrimPrefix(env["GIT_CONFIG_VALUE_0"], gitsync.HeaderCardToken+": ")

	again := &Daemon{hk: *testHooks(), st: d.st}

	again.initServices()
	again.HubGit.Cards = &gitsync.CardTokens{Live: func(string) bool { return true }}
	again.RestoreHubGit()
	ct := again.HubGit.Cards.(*gitsync.CardTokens)
	room, err := ct.RoomToken(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if room == runner {
		t.Fatal("the room's token is the runner's")
	}
	if id, ok := ct.Check(room); !ok || id != task.ID {
		t.Fatal("the room's own token was refused")
	}
	if id, ok := ct.Check(runner); !ok || id != task.ID {
		t.Fatal("minting the room's token replaced the runner's")
	}
	other, _ := ct.RoomToken("someone-else")
	forged := "another-card" + other[strings.LastIndexByte(other, '.'):]
	if _, ok := ct.Check(forged); ok {
		t.Fatal("a room token for one card opened another")
	}
	if _, ok := (&gitsync.CardTokens{}).Check(other); ok {
		t.Fatal("a token from another start was accepted")
	}
}

func TestADoneCardWhoseRunnerStillRunsMayPush(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	gone, _, err := d.st.Register(store.Observed{WireName: "gone", Worktree: "/tmp/atrium-test", Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	resident, _, err := d.st.Register(store.Observed{
		WireName: "resident", Worktree: "/tmp/atrium-test", Runner: "claude", PID: os.Getpid(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{gone.ID, resident.ID} {
		if err := d.st.SetStatus(id, store.StatusDone); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.GitPush(gone.ID, "fix/x"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("a done card with no runner: %v", err)
	}
	if _, err := d.GitPush(resident.ID, "fix/x"); err != nil && strings.Contains(err.Error(), "not running") {
		t.Fatalf("a done card whose runner still runs was refused: %v", err)
	}
}

// A second room on a machine records no address in the machine's file, so its runners' hooks find it by the URL it
// launches them with, ahead of that file.
func TestARunnerIsLaunchedWithItsOwnRoomsAgentAddress(t *testing.T) {
	d := testDaemon(t)
	d.SetAgentAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7787})
	t.Setenv("ATRIUM_HUB_URL", "http://127.0.0.1:7777")
	if got := launchDump(t, d, shared.LaunchRequest{})["ATRIUM_HUB_URL"]; got != "http://127.0.0.1:7787" {
		t.Fatalf("the runner's hooks are aimed at %q, want this room's http://127.0.0.1:7787", got)
	}
	if got := launchDump(t, d, shared.LaunchRequest{Env: map[string]string{"ATRIUM_HUB_URL": "http://127.0.0.1:1"}})["ATRIUM_HUB_URL"]; got != "http://127.0.0.1:1" {
		t.Fatalf("a harness that names ATRIUM_HUB_URL was overridden: %q", got)
	}
}
