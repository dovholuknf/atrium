//go:build integration

package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/rules"
	"github.com/dovholuknf/atrium/internal/store"
)

func claudeWithAutocompact() *store.Harness {
	h := claudeWithModel()
	h.AutocompactArgs = []string{"--autocompact", "{autocompact}"}
	return h
}

func setK(t *testing.T, d *Daemon, key string, k string) {
	t.Helper()
	if err := d.st.SetSetting(key, k); err != nil {
		t.Fatal(err)
	}
}

func setLimits(t *testing.T, d *Daemon, v string) {
	t.Helper()
	setK(t, d, rules.SettingContextLimits, v)
}

// Untouched, the default claude limit gives a window.
func TestAutocompactKDefaultsToTheClaudeLimit(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	if got := d.autocompactK(&store.Task{Runner: "claude"}); got != 253 {
		t.Fatalf("default window = %dk, want 253k (200k + 10%% + the 33k claude keeps back)", got)
	}
}

func TestAutocompactKFollowsTheLimitAndClamps(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	setLimits(t, d, `{"claude":400}`)
	if got := d.autocompactK(&store.Task{Runner: "claude"}); got != 473 {
		t.Fatalf("400k limit gave %dk, want 473k", got)
	}
	setLimits(t, d, `{"claude":50}`)
	if got := d.autocompactK(&store.Task{Runner: "claude"}); got != 100 {
		t.Fatalf("a 50k limit gave %dk, want the 100k floor", got)
	}
	setLimits(t, d, `{"claude":1500}`)
	if got := d.autocompactK(&store.Task{Runner: "claude"}); got != 1000 {
		t.Fatalf("a 1500k limit gave %dk, want the 1000k ceiling", got)
	}
}

// A card's own limit moves its window.
func TestAutocompactKForACardOverride(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	got := d.autocompactK(&store.Task{Runner: "claude", Overrides: map[string]string{"context_limit_k": "300"}})
	if got != 363 {
		t.Fatalf("a 300k card limit gave %dk, want 363k", got)
	}
}

// The limit is one function: what the cycle is held to is the same number.
func TestCardLimitIsWhatTheCycleIsHeldTo(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task := &store.Task{ID: "x", Runner: "claude", Overrides: map[string]string{"context_limit_k": "120"}}
	if d.cardLimit(task) != d.cycleLimit(task) || d.cycleLimit(task) != 120000 {
		t.Fatalf("limit %d, cycle %d", d.cardLimit(task), d.cycleLimit(task))
	}
}

func TestTheRunnerRowSaysHowItTakesTheWindow(t *testing.T) {
	t.Parallel()
	args, logged, err := runnerArgsWith(claudeWithAutocompact(), "", "", launchOptions{Autocompact: "330k"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(args, " ") != "--autocompact 330k" || !strings.Contains(logged, "--autocompact 330k") {
		t.Fatalf("args %v logged %q", args, logged)
	}
}

// Resume replaces the base arguments, and the window must be on a resumed card too, before any prompt.
func TestAResumeAndAPromptCarryTheWindow(t *testing.T) {
	t.Parallel()
	args, _, err := runnerArgsWith(claudeWithAutocompact(), "sess-1", "", launchOptions{Autocompact: "330k"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(args, " ") != "--resume sess-1 --autocompact 330k" {
		t.Fatalf("resume args %v", args)
	}
	args, _, err = runnerArgsWith(claudeWithAutocompact(), "", "go", launchOptions{Autocompact: "330k"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(args, " ") != "--autocompact 330k go" {
		t.Fatalf("prompt args %v", args)
	}
}

// A runner with no way to take it is not refused, it just gets nothing.
func TestARunnerWithoutTheFlagIsLeftAlone(t *testing.T) {
	t.Parallel()
	args, _, err := runnerArgsWith(claudeWithModel(), "", "", launchOptions{Autocompact: "330k"})
	if err != nil || len(args) != 0 {
		t.Fatalf("args %v err %v", args, err)
	}
}

// Arguments that never name the value would start with whatever they spell.
func TestAutocompactArgsMustCarryThePlaceholder(t *testing.T) {
	t.Parallel()
	h := claudeWithModel()
	h.AutocompactArgs = []string{"--autocompact", "auto"}
	if _, _, err := runnerArgsWith(h, "", "", launchOptions{Autocompact: "330k"}); err == nil {
		t.Fatal("a row without {autocompact} was accepted")
	}
}

// The seeded claude row, and the migrated one, carry it.
func TestTheSeededClaudeRowTakesAutocompact(t *testing.T) {
	t.Parallel()
	for _, h := range store.DefaultHarnesses() {
		if h.ID == "claude" {
			if strings.Join(h.AutocompactArgs, " ") != "--autocompact {autocompact}" {
				t.Fatalf("claude row: %v", h.AutocompactArgs)
			}
			return
		}
	}
	t.Fatal("no claude row")
}

// A fake claude, a script that prints its --help. The probe asks it once. On Windows a sh script does not run, and a
// runner that cannot be asked is assumed to take the flag, so there it is a .cmd that types the help out of a file.
func fakeClaude(t *testing.T, help string) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		txt := filepath.Join(dir, "help.txt")
		if err := os.WriteFile(txt, []byte(help+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "claude.cmd")
		if err := os.WriteFile(p, []byte("@type \""+txt+"\"\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(p, "--help").CombinedOutput(); err != nil {
			t.Skipf("this account cannot run a .cmd it wrote here: %v %s", err, out)
		}
		return p
	}
	p := filepath.Join(dir, "claude")
	if err := os.WriteFile(p, []byte("#!/bin/sh\ncat <<'EOF'\n"+help+"\nEOF\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	execable(t, p)
	return p
}

// A fork in a parallel test can hold the write fd until it execs, so the first exec of a new script may get ETXTBSY.
func execable(t *testing.T, p string) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		err := exec.Command(p, "--help").Run()
		if err == nil || !strings.Contains(err.Error(), "text file busy") {
			return
		}
		time.Sleep(time.Millisecond) // wait: ETXTBSY clears once the forked child execs
	}
	t.Fatalf("%s stayed busy", p)
}

func TestARunnerThatListsTheFlagTakesIt(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	h := claudeWithAutocompact()
	h.BinPath = fakeClaude(t, "Options:\n  --autocompact <auto|tokens>  Auto-compact window size")
	if d.autocompactArgsFor(h) == nil {
		t.Fatal("a claude that lists --autocompact was not given the flag")
	}
}

// An older claude would hard-fail on the unknown option, so the flag is left off and the card says why.
func TestAnOlderClaudeIsStartedWithoutTheFlagAndTheDetailsSayWhy(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	h := claudeWithAutocompact()
	h.BinPath = fakeClaude(t, "Options:\n  --model <model>  Model")
	if d.autocompactArgsFor(h) != nil {
		t.Fatal("a claude without --autocompact was given it")
	}
	// Counted per exe and under the probe lock: the daemon's own start-up probe may be asking other runners meanwhile.
	var probes atomic.Int32
	d.acProbe.mu.Lock()
	d.acProbe.help = func(exe string) (string, error) {
		if exe == h.BinPath {
			probes.Add(1)
		}
		return "Options:\n  --model", nil
	}
	d.acProbe.seen = map[string]bool{}
	d.acProbe.mu.Unlock()
	d.autocompactArgsFor(h)
	d.autocompactArgsFor(h)
	if n := probes.Load(); n != 1 {
		t.Fatalf("probed %d times, want once and cached", n)
	}
	if _, err := d.st.SaveHarness(store.Harness{ID: "claude", Label: "c", Enabled: true, Cmd: "claude",
		BinPath: h.BinPath, LaunchMode: store.LaunchPTY, AutocompactArgs: h.AutocompactArgs}); err != nil {
		t.Fatal(err)
	}
	got, _ := d.autocompactFor(&store.Task{Runner: "claude"}).(*Autocompact)
	if got == nil || got.Note != NoAutocompactNote || got.WindowK != 0 {
		t.Fatalf("details = %+v", got)
	}
}

func TestAClaudeThatCannotBeAskedIsAssumedToTakeIt(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	d.acProbe.help = func(string) (string, error) { return "", os.ErrNotExist }
	if d.autocompactArgsFor(claudeWithAutocompact()) == nil {
		t.Fatal("an unprobeable claude lost the flag")
	}
}

// A window past the model's is clamped to it, and an unnamed model is left to the 100k-1M range.
func TestTheWindowNeverPassesTheModels(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	setLimits(t, d, `{"claude":300}`)
	for model, want := range map[string]int{
		"":                      363,
		"claude-opus-5-5":       363,
		"claude-sonnet-5-5":     200,
		"claude-sonnet-5-5[1m]": 363,
		"CLAUDE-OPUS-5-5[1M]":   363,
	} {
		if got := d.autocompactK(&store.Task{Runner: "claude", Model: model}); got != want {
			t.Errorf("model %q: %dk, want %dk", model, got, want)
		}
	}
}

// Opus 5.5 has a 400k window, not the 200k of an older named model.
func TestOpusFiveFiveCountsAsFourHundredK(t *testing.T) {
	t.Parallel()
	for model, want := range map[string]int{
		"claude-opus-5-5": 400, "CLAUDE-OPUS-5-5": 400, "claude-opus-5-5[1m]": 1000,
		"claude-sonnet-5-5": 200, "claude-opus-4-7": 200, "": 0,
	} {
		if got := modelWindowK(model); got != want {
			t.Errorf("model %q: %dk, want %dk", model, got, want)
		}
	}
}

// The peek's caption is the launch value less claude's reserve, from the same function, and it is never before the
// card's limit when the model's window leaves room.
func TestTheCaptionIsWhereTheSessionReallyCompacts(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task := &store.Task{Runner: "claude", Model: "claude-opus-5-5[1m]"}
	if w, c := d.autocompactK(task), d.compactsAtK(task); w != 253 || c != 220 {
		t.Fatalf("window %dk, compacts at %dk, want 253k and 220k", w, c)
	}
	got, _ := d.autocompactFor(task).(*Autocompact)
	if got == nil || got.CompactsK != 220 || got.WindowK != 253 || got.LimitK != 200 {
		t.Fatalf("card details = %+v", got)
	}
}

// The runner's compaction point is read from claude's own settings, and it caps the limit a card cycles at.
func TestACardIsCycledBeforeClaudesOwnSettingsCompactIt(t *testing.T) {
	d := testDaemon(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	task := &store.Task{ID: "x", Runner: "claude", Worktree: t.TempDir(),
		Overrides: map[string]string{"context_limit_k": "900"}}

	if got := d.runnerCompactAtK(task); got != 0 {
		t.Fatalf("no settings file gave %dk, want none", got)
	}
	if d.cycleLimit(task) != 900000 {
		t.Fatalf("with no settings the limit is %d, want the card's 900k", d.cycleLimit(task))
	}

	write(`{"autoCompactEnabled": true, "autoCompactWindow": 253000}`)
	if got := d.runnerCompactAtK(task); got != 220 {
		t.Fatalf("a 253k window compacts at %dk, want 220k", got)
	}
	if got := d.cycleLimit(task); got != 200000 {
		t.Fatalf("a 900k card limit under that cycles at %d, want 200000", got)
	}

	write(`{"autoCompactEnabled": false, "autoCompactWindow": 253000}`)
	if got := d.runnerCompactAtK(task); got != 0 {
		t.Fatalf("compaction switched off gave %dk, want none", got)
	}

	// A project's own file is narrower and wins.
	write(`{"autoCompactWindow": 253000}`)
	if err := os.MkdirAll(filepath.Join(task.Worktree, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.Worktree, ".claude", "settings.json"),
		[]byte(`{"autoCompactWindow": 143000}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := d.runnerCompactAtK(task); got != 110 {
		t.Fatalf("a project window of 143k compacts at %dk, want 110k", got)
	}

	// Not claude: not read.
	if got := d.runnerCompactAtK(&store.Task{Runner: "codex", Worktree: task.Worktree}); got != 0 {
		t.Fatalf("a non-claude runner gave %dk", got)
	}
}
