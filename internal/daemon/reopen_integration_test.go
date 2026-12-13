//go:build integration

package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/store"
)

// reopenDaemon is a daemon with a store and a temporary directory, and no
// listeners. Nothing here spawns a process: what is under test is which cards
// are chosen, not whether claude starts.
func reopenDaemon(t *testing.T) *Daemon {
	t.Helper()
	return testDaemon(t)
}

func reopenCard(t *testing.T, d *Daemon, name string) string {
	t.Helper()
	task, _, err := d.st.Register(store.Observed{WireName: name, Worktree: t.TempDir(), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	return task.ID
}

// THE BUG: a card with a runner that was not a fixture was left behind.
func TestWhatWasOpenIsRecordedAtTheWindDown(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	a, b := reopenCard(t, d, "card-a"), reopenCard(t, d, "card-b")
	live := []*runner{
		{taskID: a, buf: newRing(64, 80)},
		{taskID: b, buf: newRing(64, 80)},
	}
	d.saveReopen(live)

	got := d.readReopen()
	if !slices.Equal(got, []string{a, b}) {
		t.Fatalf("recorded %v", got)
	}
}

// 2026-10-27: a reboot gave the wind-down no chance to write, the list was the one from the last clean stop a week
// before, and the seven cards started since stayed dead.
func TestACardStartedSinceTheLastStopIsReopenedAfterACrash(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	old, started := reopenCard(t, d, "open-at-the-last-stop"), reopenCard(t, d, "started-since")
	d.saveReopen([]*runner{{taskID: old, buf: newRing(64, 80)}})

	d.noteOpen(started)
	d.noteOpen(started)

	var ids []string
	for _, task := range d.reopenWanted() {
		ids = append(ids, task.ID)
	}
	if !slices.Equal(ids, []string{old, started}) {
		t.Fatalf("would reopen %v, want both cards", ids)
	}
}

// A stop with nothing running keeps a card a failure killed and drops one closed on purpose.
func TestAStopKeepsAKilledCardAndDropsAClosedOne(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	killed, closed := reopenCard(t, d, "killed-by-a-failure"), reopenCard(t, d, "closed-on-purpose")
	d.noteOpen(killed)
	d.noteOpen(closed)
	if err := d.st.SetStatus(killed, store.StatusDead); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetExitAsked(closed); err != nil {
		t.Fatal(err)
	}

	d.saveReopen(nil)

	if got := d.readReopen(); !slices.Equal(got, []string{killed}) {
		t.Fatalf("a stop left %v, want only the killed card", got)
	}
}

// A machine that has never run this, and every card that had no runner.
func TestNoRecordIsNormal(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	if got := d.readReopen(); got != nil {
		t.Fatalf("invented a list out of nothing: %v", got)
	}
}

// An unreadable old file is removed and refuses nothing: refusing to start over it would be a self-inflicted outage.
func TestAnUnreadableRecordIsIgnored(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	if err := os.WriteFile(d.reopenPath(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := d.readReopen(); got != nil {
		t.Fatalf("accepted a corrupt record: %v", got)
	}
	if _, err := os.Stat(d.reopenPath()); !os.IsNotExist(err) {
		t.Fatal("left the corrupt file behind")
	}
}

// A room upgraded from the file keeps what the file named, once, and the file goes.
func TestAnOldReopenFileIsTakenIntoTheDatabase(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	a := reopenCard(t, d, "on-the-old-file")
	raw, err := json.Marshal(map[string]any{"saved_at": "2026-10-20T23:23:21Z", "cards": []string{a, "pruned-since"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.reopenPath(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := d.readReopen(); !slices.Equal(got, []string{a}) {
		t.Fatalf("took %v from the old file, want %v", got, []string{a})
	}
	if _, err := os.Stat(d.reopenPath()); !os.IsNotExist(err) {
		t.Fatal("left the old file behind")
	}
	if got := d.readReopen(); !slices.Equal(got, []string{a}) {
		t.Fatalf("a second read gave %v", got)
	}
}

// WHICH CARDS ARE CHOSEN, which is the whole decision this makes.
//
// The launch itself is not exercised: `testDaemon` has no claude to spawn and
// a test that needed one would be a test of the operating system. What is
// asserted is the filter, one row at a time, because every one of these was a
// way to reopen the wrong thing.
func TestOnlyCardsWorthReopeningAreChosen(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)

	mk := func(t *testing.T, name, runner, worktree, status string) string {
		t.Helper()
		task, _, err := d.st.Register(store.Observed{
			WireName: name, Worktree: worktree, Runner: runner,
		})
		if err != nil {
			t.Fatal(err)
		}
		if status != "" {
			if err := d.st.SetStatus(task.ID, status); err != nil {
				t.Fatal(err)
			}
		}
		return task.ID
	}

	dir := t.TempDir()
	good := mk(t, "worth-reopening", "claude", dir, "")
	shelved := mk(t, "put-down-on-purpose", "claude", dir, store.StatusPaused)
	noRunner := mk(t, "no-runner-recorded", "", dir, "")
	noDir := mk(t, "no-directory-recorded", "claude", "", "")

	d.saveReopen([]*runner{
		{taskID: good, buf: newRing(64, 80)},
		{taskID: shelved, buf: newRing(64, 80)},
		{taskID: noRunner, buf: newRing(64, 80)},
		{taskID: noDir, buf: newRing(64, 80)},
		{taskID: "a card that has since been pruned", buf: newRing(64, 80)},
	})

	got := d.reopenWanted()
	var ids []string
	for _, task := range got {
		ids = append(ids, task.ID)
	}
	if !slices.Equal(ids, []string{good}) {
		t.Fatalf("chose %v, wanted just the one card worth reopening", ids)
	}
}

// A FIXTURE MUST WIN. It is on this list too, since it had a runner when the
// daemon stopped, and the fixture is what pins the card, themes it and decides
// whether it resumes from the directory or from the card. Reopening it here
// first would quietly change how a fixture starts.
func TestACardAFixtureAlreadyStartedIsSkipped(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	dir := t.TempDir()
	task, _, err := d.st.Register(store.Observed{
		WireName: "a-fixture", Worktree: dir, Runner: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	d.saveReopen([]*runner{{taskID: task.ID, buf: newRing(64, 80)}})

	// The fixture got there first.
	d.sup.add(&runner{
		taskID:   task.ID,
		buf:      newRing(64, 80),
		watchers: map[chan []byte]struct{}{},
		done:     make(chan struct{}),
	})

	if got := d.reopenWanted(); len(got) != 0 {
		t.Fatalf("would have started a second runner on a card that already has one: %v", got)
	}
}

// A resume id that no longer names a conversation makes the runner exit within
// a second, which reaches the board as a dead card and a terminal that never
// appeared. Starting fresh in the right directory is worth more.
func TestAStaleResumeIsDroppedRatherThanUsed(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	task := &store.Task{
		ID:       "card-a",
		Worktree: t.TempDir(),
		ResumeID: "a-conversation-that-is-not-on-disk",
	}
	if got := d.reopenResume(task); got != "" {
		t.Fatalf("would have resumed %q, which is gone", got)
	}
	// And a card that never had one asks for nothing rather than for "".
	task.ResumeID = ""
	if got := d.reopenResume(task); got != "" {
		t.Fatalf("invented a resume id: %q", got)
	}
}

// The old file is read from beside the database, so naming another database isolates it
// and a test can never reach the machine's real one.
func TestTheRecordSitsBesideTheDatabase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	d := &Daemon{hk: *testHooks(), opts: Options{DBPath: filepath.ToSlash(filepath.Join(dir, "a.db"))}}
	d.initServices()
	if filepath.Dir(d.reopenPath()) != dir {
		t.Fatalf("the record went to %q, outside the database's directory", d.reopenPath())
	}
}

// A session that quits by itself is closed. A kill, a crash and a wind-down are not.
func TestAQuitLeavesTheLiveCardsAndAKillOrAStopStays(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	quit, killed, stopped := reopenCard(t, d, "quit"), reopenCard(t, d, "killed"), reopenCard(t, d, "stopped")
	for _, x := range []runExit{
		{taskID: quit, runID: "r-quit", code: 0, lived: time.Hour},
		{taskID: killed, runID: "r-killed", code: 1073807364, lived: time.Hour},
		{taskID: stopped, runID: "r-stopped", code: 0, lived: time.Hour, cause: store.CauseShutdown},
	} {
		d.noteOpen(x.taskID)
		if !d.fileExit(x) {
			t.Fatalf("%s was not filed", x.runID)
		}
	}
	if got := d.readReopen(); !slices.Equal(got, []string{killed, stopped}) {
		t.Fatalf("live after the exits: %v, want the killed and the stopped card", got)
	}
}

// b-closed-card-reopened-on-restart: a card closed on purpose whose runner then crashed non-zero kept live_at, and
// every room start reopened it.
func TestAClosedCardWhoseRunnerCrashedIsNotReopened(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	closed := reopenCard(t, d, "closed")
	d.noteOpen(closed)
	if err := d.st.SetTags(closed, []string{api.ClosedTag}); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetStatus(closed, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	if !d.fileExit(runExit{taskID: closed, runID: "r-closed", code: 3221225477, lived: time.Hour}) {
		t.Fatal("the crash was not filed")
	}
	if got := d.reopenWanted(); len(got) != 0 {
		t.Fatalf("would reopen a closed card: %v", got)
	}
	if err := d.st.SetStatus(closed, store.StatusDead); err != nil {
		t.Fatal(err)
	}
	if got := d.reopenCandidate(closed); got != nil {
		t.Fatal("the lost run path would resume a closed card")
	}
}

// 2026-10-27: the sweep archived the seven cards the room did not revive 17 seconds after it started, which took them
// off the board and off any list.
func TestTheSweepLeavesAKilledLiveCard(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	killed, closed, never := reopenCard(t, d, "killed"), reopenCard(t, d, "closed"), reopenCard(t, d, "never-ran")
	d.noteOpen(killed)
	d.noteOpen(closed)
	for _, id := range []string{killed, closed, never} {
		if err := d.st.SetStatus(id, store.StatusDead); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.st.SetExitAsked(closed); err != nil {
		t.Fatal(err)
	}
	if n, err := d.st.Archive(-time.Hour, store.StatusDead); err != nil || n != 2 {
		t.Fatalf("archived %d (%v), want the closed card and the one that never ran", n, err)
	}
	if got := d.readReopen(); !slices.Equal(got, []string{killed}) {
		t.Fatalf("live after the sweep: %v", got)
	}
}

// A harness with its own session store keeps its resume id: claude's transcript folder says nothing about it.
func TestAnotherHarnessKeepsItsResumeIDWithNoClaudeTranscript(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	if _, err := d.st.SaveHarness(store.Harness{ID: "codexlike", Label: "codexlike", Cmd: "codexlike",
		LaunchMode: store.LaunchPTY, ResumeArgs: []string{"resume", "{resume}"}}); err != nil {
		t.Fatal(err)
	}
	task := &store.Task{ID: "card-codex", Runner: "codexlike", Worktree: t.TempDir(), ResumeID: "019e-rollout"}
	if got := d.reopenResume(task); got != task.ResumeID {
		t.Fatalf("resumed %q, want %q", got, task.ResumeID)
	}
}

func TestACardThatCannotBeReopenedSaysWhyOnTheCard(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	h, err := d.st.Harness("codex")
	if err != nil {
		t.Fatal(err)
	}
	h.ResumeArgs, h.Enabled = []string{"resume", "--last"}, true
	if _, err := d.st.SaveHarness(*h); err != nil {
		t.Fatal(err)
	}
	task, _, err := d.st.Register(store.Observed{WireName: "cx", Worktree: t.TempDir(), Runner: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetResumeID(task.ID, "conv-1"); err != nil {
		t.Fatal(err)
	}
	d.saveReopen([]*runner{{taskID: task.ID, buf: newRing(64, 80)}})

	d.reopenSaved()

	got, err := d.st.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.StatusDead || !strings.Contains(got.Why, "runners page") {
		t.Fatalf("the card was left silently down: status %s, why %q", got.Status, got.Why)
	}
}

func TestACodexThatExitedToUpdateItselfIsResumedOnce(t *testing.T) {
	t.Parallel()
	d := reopenDaemon(t)
	task, _, err := d.st.Register(store.Observed{WireName: "cx-up", Worktree: t.TempDir(), Runner: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetResumeID(task.ID, "conv-1"); err != nil {
		t.Fatal(err)
	}
	runID := store.NewRunID()
	if err := d.st.RecordRun(store.PtyRun{RunID: runID, TaskID: task.ID, Kind: store.RunKindRunner}); err != nil {
		t.Fatal(err)
	}

	d.fileExit(runExit{taskID: task.ID, runID: runID, code: 0, lived: 53 * time.Second, resumed: true})

	evs, err := d.st.Events(task.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if strings.Contains(string(e.Payload), "after codex updated itself") {
			return
		}
	}
	t.Fatalf("a codex that quit 0 after 53s with no turn was left dead: %+v", evs)
}
