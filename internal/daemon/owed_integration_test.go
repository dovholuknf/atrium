//go:build integration

package daemon

import (
	"context"
	"github.com/dovholuknf/atrium/internal/daemon/hublink"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/store"
)

func endWorker(t *testing.T, d *Daemon, worker *store.Task) {
	t.Helper()
	if err := d.st.SetStatus(worker.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}
}

// orphanWorker is an agent-launched worker whose launcher is `by`, which names no card.
func orphanWorker(t *testing.T, d *Daemon, name, by string) *store.Task {
	t.Helper()
	w := peerCard(t, d, name)
	if err := d.st.SetTags(w.ID, []string{"sdk", OriginAgentTag}); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetLineage(w.ID, by, ""); err != nil {
		t.Fatal(err)
	}
	prompt(t, d, w.ID)
	w, _ = d.st.Get(w.ID)
	return w
}

func orchCard(t *testing.T, d *Daemon, name string) *store.Task {
	t.Helper()
	o := peerCard(t, d, name)
	if err := d.st.SetTags(o.ID, []string{OrchestratorTag}); err != nil {
		t.Fatal(err)
	}
	return o
}

func owedHeld(t *testing.T, d *Daemon, id, contains string) int {
	t.Helper()
	n := 0
	for _, h := range heldOn(t, d, id) {
		if h["source"] == NoticeOwed && strings.Contains(h["text"].(string), contains) {
			n++
		}
	}
	return n
}

func TestAWorkerThatEndsWithNoReportOpensAnItemOnItsLauncher(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	endWorker(t, d, worker)
	d.owedPass(time.Now())

	n, _, orphan := d.owedFor(launcher)
	if n != 1 || orphan {
		t.Fatalf("the launcher keeps %d items (orphan %v), want one", n, orphan)
	}
	// The launcher holds no notices, and the item is on its card all the same.
	if owedHeld(t, d, launcher.ID, "no report") != 1 {
		t.Fatalf("held = %v", heldOn(t, d, launcher.ID))
	}
	// Again changes nothing: one item per worker.
	d.owedPass(time.Now())
	if n, _, _ := d.owedFor(launcher); n != 1 {
		t.Fatalf("a second pass made %d", n)
	}
}

func TestAnOwedNoticeStaysOnTheLaunchersCardAndNeverToastsTheBoard(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	w := watchNotices(t, d, launcher.ID)
	endWorker(t, d, worker)
	d.owedPass(time.Now())
	if owedHeld(t, d, launcher.ID, "no report") != 1 {
		t.Fatalf("held = %v", heldOn(t, d, launcher.ID))
	}
	d.holdNotice(launcher, worker, NoticeSilentStop, "stopped without a word")
	ns := w.notices()
	if len(ns) != 1 || !strings.Contains(ns[0], NoticeSilentStop) {
		t.Fatalf("board notices %v, want only the silent stop", ns)
	}
}

func TestTheOrchestratorHearsOnceAtTenMinutesAndNothingIsTyped(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	orch := orchCard(t, d, "chief")
	endWorker(t, d, worker)
	now := time.Now()
	d.owedPass(now)
	d.owedPass(now.Add(owedPushAfter - time.Minute))
	if n := owedHeld(t, d, orch.ID, "has not answered"); n != 0 {
		t.Fatalf("pushed at nine minutes: %d", n)
	}
	d.owedPass(now.Add(owedPushAfter + time.Second))
	d.owedPass(now.Add(3 * owedPushAfter))
	if n := owedHeld(t, d, orch.ID, launcher.WireName+" has not answered "+worker.WireName); n != 1 {
		t.Fatalf("the orchestrator got %d pushes, want one: %v", n, heldOn(t, d, orch.ID))
	}
	if msgs := pendingFrom(t, d, orch.ID); len(msgs) != 0 {
		t.Fatalf("something was queued or typed for the orchestrator: %v", msgs)
	}
	if msgs := pendingFrom(t, d, worker.ID); len(msgs) != 0 {
		t.Fatalf("something was written to the worker: %v", msgs)
	}
}

func TestTheOrchestratorIsNeverToldAboutItself(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	if err := d.st.SetTags(launcher.ID, []string{OrchestratorTag}); err != nil {
		t.Fatal(err)
	}
	endWorker(t, d, worker)
	now := time.Now()
	d.owedPass(now)
	d.owedPass(now.Add(2 * owedPushAfter))
	if n := owedHeld(t, d, launcher.ID, "has not answered"); n != 0 {
		t.Fatalf("the orchestrator was pushed about its own worker: %d", n)
	}
	if n, _, _ := d.owedFor(launcher); n != 1 {
		t.Fatalf("its row shows %d, want the chip's one", n)
	}
}

func TestAQuestionOpensAnItemAndTheLaunchersReplyClosesIt(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	d.peerSaid(worker.WireName, launcher, askTable, KindNeeds)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now())
	if n, _, _ := d.owedFor(launcher); n != 1 {
		t.Fatalf("a worker waiting on an answer opened %d", n)
	}
	if it, _ := d.st.OwedItemOf(worker.ID); it == nil || it.Reason != owedAsked {
		t.Fatalf("item = %+v", it)
	}
	worker, _ = d.st.Get(worker.ID)
	d.peerSaid(launcher.WireName, worker, "table three", KindNeeds)
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("the reply left %d open", n)
	}
	d.owedPass(time.Now().Add(time.Hour))
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("an answered question reopened: %d", n)
	}
}

func TestAnFYIOpensNothing(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	d.peerSaid(worker.WireName, launcher, "fyi: tests pass", KindFYI)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now())
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("an fyi opened %d", n)
	}
}

func TestADoneReportOwesOnlyWhenItCarriesAnAsk(t *testing.T) {
	for name, c := range map[string]struct {
		ask  string
		want int
	}{"no ask": {"", 0}, "an ask": {"which table, from the launcher", 1}} {
		d := testDaemon(t)
		d.hk.stopAfterReport = func(runnerStopper, string) error { return nil }
		launcher, _ := launchedPair(t, d)
		rec, _ := finishWith(t, d, FinishRequest{Agent: "worker", Status: ReportDone, NoCommit: "research",
			Recap: "written up", Ask: c.ask})
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		d.owedPass(time.Now())
		if n, _, _ := d.owedFor(launcher); n != c.want {
			t.Fatalf("%s: %d items, want %d", name, n, c.want)
		}
	}
}

func TestReadingTheNoticesDoesNotCloseAnItem(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	if err := d.st.SetTags(launcher.ID, []string{HoldNoticesTag}); err != nil {
		t.Fatal(err)
	}
	endWorker(t, d, worker)
	d.owedPass(time.Now())
	evs := heldOn(t, d, launcher.ID)
	if len(evs) == 0 {
		t.Fatal("no held notice")
	}
	if _, err := d.st.MarkNoticesRead(launcher.ID, time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now())
	if n, _, _ := d.owedFor(launcher); n != 1 {
		t.Fatalf("reading closed the item: %d", n)
	}
}

func TestADismissClosesAndAnExitClosesTheItem(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	endWorker(t, d, worker)
	d.owedPass(time.Now())
	d.closeOwed(worker.ID, "dismissed")
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("a dismiss left %d", n)
	}
	// A dismissed item is not reopened by the same ending.
	d.owedPass(time.Now())
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("the same ending reopened it: %d", n)
	}
}

func TestExitingTheWorkerClosesItsItem(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	parent := peerCard(t, d, "orchestrator")
	h := slowHarness(t, d)
	task, err := d.Launch(shared.LaunchRequest{Harness: h, Cwd: t.TempDir(), Tags: []string{OriginAgentTag},
		SpawnedBy: "orchestrator"})
	if err != nil {
		t.Skipf("could not spawn a test runner on this machine: %v", err)
	}
	t.Cleanup(func() { _ = d.StopRunner(task.ID) })
	if err := d.st.PutOwedItem(store.OwedItem{Worker: task.ID, WorkerWire: task.WireName, Host: parent.ID,
		Launcher: parent.ID, Reason: owedEnded, Since: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := d.StopRunner(task.ID); err != nil {
		t.Fatal(err)
	}
	if it, _ := d.st.OwedItemOf(task.ID); it != nil {
		t.Fatalf("the exit left the item open: %+v", it)
	}
}

func TestTheListingLineAfterAClearAndAfterACompaction(t *testing.T) {
	t.Parallel()
	for _, ev := range []SessionEvent{
		{Event: "start", Source: "clear"},
		{Event: "compact", Trigger: "auto"},
	} {
		d := testDaemon(t)
		launcher, worker := launchedPair(t, d)
		endWorker(t, d, worker)
		d.owedPass(time.Now())
		if msgs := pendingFrom(t, d, launcher.ID); len(msgs) != 0 {
			t.Fatalf("%s: queued before a clear: %v", ev.Event, msgs)
		}
		ev.Agent = launcher.WireName
		if err := d.onSession(ev); err != nil {
			t.Fatal(err)
		}
		msgs := pendingFrom(t, d, launcher.ID)
		if len(msgs) != 1 || msgs[0].FromPeer != "atrium" ||
			!strings.Contains(msgs[0].Text, "1 open item from your workers: "+worker.WireName) ||
			!strings.Contains(msgs[0].Text, "atrium task --notices") {
			t.Fatalf("%s: line = %+v", ev.Event, msgs)
		}
	}
}

func TestAnOrphanKeepsItsItemOnTheOrchestratorOrOnItsOwnRow(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	worker := orphanWorker(t, d, "worker", "ghost")
	endWorker(t, d, worker)
	d.owedPass(time.Now())
	if n, _, orphan := d.owedFor(worker); n != 1 || !orphan {
		t.Fatalf("with no orchestrator the worker's row shows %d (orphan %v)", n, orphan)
	}

	d2 := testDaemon(t)
	w2 := orphanWorker(t, d2, "worker", "ghost")
	orch := orchCard(t, d2, "chief")
	endWorker(t, d2, w2)
	d2.owedPass(time.Now())
	if n, _, _ := d2.owedFor(orch); n != 1 {
		t.Fatalf("the orchestrator's card shows %d", n)
	}
	if n, _, _ := d2.owedFor(w2); n != 0 {
		t.Fatalf("the worker's row shows %d too", n)
	}
}

func TestAnOrphanOnARoomWithNoOrchestratorTellsTheHubsOne(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	rl := &fakeRelay{peers: []hublink.RemotePeer{{Handle: "chief", Room: "room-e-control", Tags: []string{OrchestratorTag}}}}
	d.SetRelay(rl)
	worker := orphanWorker(t, d, "worker", "ghost")
	endWorker(t, d, worker)
	now := time.Now()
	d.owedPass(now)
	d.owedPass(now.Add(owedPushAfter + time.Second))
	testwait.Poll(3*time.Second, func() bool {
		rl.mu.Lock()
		defer rl.mu.Unlock()
		return len(rl.got) > 0
	})
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if len(rl.got) != 1 || rl.got[0].To != "chief" || rl.got[0].Room != "room-e-control" ||
		!strings.Contains(rl.got[0].Text, "has no launcher") {
		t.Fatalf("the hub's orchestrator was told %+v", rl.got)
	}
}

func TestAPermissionItemClosesWithoutAPushWhenApprovedInTime(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	orch := orchCard(t, d, "chief")
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsPermission); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	d.owedPass(now.Add(owedPermAfter - time.Minute))
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("an item opened before five minutes: %d", n)
	}
	d.owedPass(now.Add(owedPermAfter + time.Second))
	if n, _, _ := d.owedFor(launcher); n != 1 {
		t.Fatalf("a five minute wait opened %d", n)
	}
	// The operator approves; the worker runs again.
	if err := d.st.SetStatus(worker.ID, store.StatusRunning); err != nil {
		t.Fatal(err)
	}
	d.owedPass(now.Add(owedPermAfter + owedPushAfter))
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("the item outlived its reason: %d", n)
	}
	if n := owedHeld(t, d, orch.ID, "has not answered"); n != 0 {
		t.Fatalf("a closed item was pushed: %d", n)
	}
}

func TestAReportThatReachesNobodyIsNotStampedAndTheOrchestratorHearsOfIt(t *testing.T) {
	d := testDaemon(t)
	d.hk.stopAfterReport = func(runnerStopper, string) error { return nil }
	worker := orphanWorker(t, d, "worker", store.HumanLauncher)
	orch := orchCard(t, d, "chief")
	rec, out := finishWith(t, d, FinishRequest{Agent: "worker", Status: ReportDone, NoCommit: "research",
		Recap: "the clone is done"})
	if rec.Code != 200 || out["launcher_told"] != false {
		t.Fatalf("report: %d %v", rec.Code, out)
	}
	got, _ := d.st.Get(worker.ID)
	if got.ReportedAt != nil {
		t.Fatal("reported_at was stamped for a report nobody was queued to hear")
	}
	if n := func() int {
		c := 0
		for _, h := range heldOn(t, d, orch.ID) {
			if h["source"] == NoticeNoLauncher && strings.Contains(h["text"].(string), "the clone is done") {
				c++
			}
		}
		return c
	}(); n != 1 {
		t.Fatalf("the orchestrator heard of it %d times: %v", n, heldOn(t, d, orch.ID))
	}
}

func TestAnAnsweredQuestionBeforeTheWorkerStopsOwesNothing(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	d.peerSaid(worker.WireName, launcher, askTable, KindNeeds)
	worker, _ = d.st.Get(worker.ID)
	d.peerSaid(launcher.WireName, worker, "table three", KindNeeds)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now())
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("an answered question owed %d", n)
	}
}

func TestAReportWithNoAskWithdrawsAnEarlierQuestion(t *testing.T) {
	d := testDaemon(t)
	d.hk.stopAfterReport = func(runnerStopper, string) error { return nil }
	launcher, worker := launchedPair(t, d)
	d.peerSaid(worker.WireName, launcher, askTable, KindNeeds)
	finishWith(t, d, FinishRequest{Agent: "worker", Status: ReportDone, NoCommit: "research", Recap: "done anyway"})
	d.owedPass(time.Now())
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("a done report with no ask left %d open", n)
	}
}

func TestOnlyAPermissionWaitNudgesALauncherThatHoldsNothing(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsPermission); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now().Add(owedPermAfter + time.Second))
	if msgs := pendingFrom(t, d, launcher.ID); len(msgs) != 1 || !strings.Contains(msgs[0].Text, "needs-permission") {
		t.Fatalf("the typed nudge = %v", msgs)
	}
	// A holder is never typed at.
	d2 := testDaemon(t)
	l2, w2 := launchedPair(t, d2)
	if err := d2.st.SetTags(l2.ID, []string{HoldNoticesTag}); err != nil {
		t.Fatal(err)
	}
	if err := d2.st.SetStatus(w2.ID, store.StatusNeedsPermission); err != nil {
		t.Fatal(err)
	}
	d2.owedPass(time.Now().Add(owedPermAfter + time.Second))
	if msgs := pendingFrom(t, d2, l2.ID); len(msgs) != 0 {
		t.Fatalf("a holder was typed at: %v", msgs)
	}
	if n, _, _ := d2.owedFor(l2); n != 1 {
		t.Fatalf("a holder's item is missing: %d", n)
	}
}

func TestNoListingLineWhenNothingIsOwedOrWhenTheItemIsTheWorkersOwn(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, _ := launchedPair(t, d)
	if err := d.onSession(SessionEvent{Agent: launcher.WireName, Event: "start", Source: "clear"}); err != nil {
		t.Fatal(err)
	}
	if err := d.onSession(SessionEvent{Agent: launcher.WireName, Event: "compact"}); err != nil {
		t.Fatal(err)
	}
	if msgs := pendingFrom(t, d, launcher.ID); len(msgs) != 0 {
		t.Fatalf("a launcher owed nothing got %v", msgs)
	}
	// An orphan's item is on its own row, which is not the worker's to be told about.
	o := orphanWorker(t, d, "stray", "ghost")
	endWorker(t, d, o)
	d.owedPass(time.Now())
	if err := d.onSession(SessionEvent{Agent: o.WireName, Event: "start", Source: "clear"}); err != nil {
		t.Fatal(err)
	}
	if msgs := pendingFrom(t, d, o.ID); len(msgs) != 0 {
		t.Fatalf("the orphan was told about itself: %v", msgs)
	}
}

func TestAnOrchestratorsOwnWorkNeverReachesTheOrchestratorsRow(t *testing.T) {
	d := testDaemon(t)
	d.hk.stopAfterReport = func(runnerStopper, string) error { return nil }
	other := orchCard(t, d, "chief")
	w := orphanWorker(t, d, "second-chief", "ghost")
	if err := d.st.SetTags(w.ID, []string{OriginAgentTag, OrchestratorTag}); err != nil {
		t.Fatal(err)
	}
	endWorker(t, d, w)
	now := time.Now()
	d.owedPass(now)
	d.owedPass(now.Add(2 * owedPushAfter))
	if n := owedHeld(t, d, other.ID, "has not answered"); n != 0 {
		t.Fatalf("an orchestrator was the subject of a push: %d", n)
	}
	finishWith(t, d, FinishRequest{Agent: "second-chief", Status: ReportDone, NoCommit: "x", Recap: "all done"})
	for _, h := range heldOn(t, d, other.ID) {
		if h["source"] == NoticeNoLauncher {
			t.Fatalf("an orchestrator's report was held for another: %v", h)
		}
	}
}

// peersDown is a relay whose hub does not answer a peers call.
type peersDown struct{ *fakeRelay }

func (peersDown) Peers(context.Context, bool, bool) ([]hublink.RemotePeer, string, error) {
	return nil, "", hublink.ErrRelayDown
}

func orphanEndedAndPushed(t *testing.T, d *Daemon) {
	t.Helper()
	w := orphanWorker(t, d, "worker", "ghost")
	endWorker(t, d, w)
	now := time.Now()
	d.owedPass(now)
	d.owedPass(now.Add(owedPushAfter + time.Second))
}

func waitSays(rl *fakeRelay, want int) []hublink.RelaySay {
	testwait.Poll(2*time.Second, func() bool {
		rl.mu.Lock()
		defer rl.mu.Unlock()
		return len(rl.got) >= want
	})
	time.Sleep(100 * time.Millisecond) // wait: a negative check, no further say may come
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return append([]hublink.RelaySay(nil), rl.got...)
}

func TestAnUntaggedPeerCalledOrchestratorGetsNothingAndIsNotRemembered(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	t.Parallel()
	d := testDaemon(t)
	rl := &fakeRelay{peers: []hublink.RemotePeer{{Handle: "orchestrator", Room: "someroom"}}}
	d.SetRelay(rl)
	orphanEndedAndPushed(t, d)
	if got := waitSays(rl, 1); len(got) != 0 {
		t.Fatalf("an untagged peer was sent %+v", got)
	}
	// And a hub that is away does not bring it back from a cache.
	d.SetRelay(peersDown{rl})
	if n, r := d.remoteOrchestrator(); n != "" || r != "" {
		t.Fatalf("remembered %s@%s", n, r)
	}
}

func TestTheRememberedOrchestratorIsUsedOnlyWhenTheHubIsAway(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	rl := &fakeRelay{peers: []hublink.RemotePeer{{Handle: "chief", Room: "room-e", Tags: []string{OrchestratorTag}}}}
	d.SetRelay(rl)
	if n, r := d.remoteOrchestrator(); n != "chief" || r != "room-e" {
		t.Fatalf("found %s@%s", n, r)
	}
	d.SetRelay(peersDown{rl})
	if n, r := d.remoteOrchestrator(); n != "chief" || r != "room-e" {
		t.Fatalf("away: %s@%s, want the remembered one", n, r)
	}
	// The hub answers and lists none: what was remembered is stale.
	rl.peers = nil
	d.SetRelay(rl)
	if n, _ := d.remoteOrchestrator(); n != "" {
		t.Fatalf("a stale orchestrator %q survived an answer with none", n)
	}
	d.SetRelay(peersDown{rl})
	if n, _ := d.remoteOrchestrator(); n != "" {
		t.Fatalf("a stale orchestrator %q came back", n)
	}
}

func TestAnExitedItemDoesNotReopenWhenTheCardGoesDead(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	endWorker(t, d, worker)
	d.owedPass(time.Now())
	d.closeOwed(worker.ID, "exited")
	if err := d.st.SetStatus(worker.ID, store.StatusDead); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now().Add(time.Second))
	d.owedPass(time.Now().Add(owedPushAfter + time.Minute))
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("the item reopened: %d", n)
	}
	if n := owedHeld(t, d, launcher.ID, "owes an answer"); n != 1 {
		t.Fatalf("%d notices, want the one from the first opening", n)
	}
}

func TestANewQuestionAfterAClosedOneOpensANewItem(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	d.peerSaid(worker.WireName, launcher, askTable, KindNeeds)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now())
	d.closeOwed(worker.ID, "dismissed")
	time.Sleep(10 * time.Millisecond) // wait: spaces the new question's stamp after the close, no event marks it
	d.peerSaid(worker.WireName, launcher, askColumn, KindNeeds)
	d.owedPass(time.Now().Add(time.Second))
	if n, _, _ := d.owedFor(launcher); n != 1 {
		t.Fatalf("a new question opened %d", n)
	}
}

func TestAnOrphansDoneReportIsTheOnlyNoticeTheOrchestratorGets(t *testing.T) {
	d := testDaemon(t)
	d.hk.stopAfterReport = func(runnerStopper, string) error { return nil }
	w := orphanWorker(t, d, "worker", "ghost")
	if got, _ := d.st.Get(w.ID); !got.OwesReport() {
		t.Fatal("the fixture does not owe a report, so it proves nothing")
	}
	orch := orchCard(t, d, "chief")
	finishWith(t, d, FinishRequest{Agent: "worker", Status: ReportDone, NoCommit: "research", Recap: "the clone is done"})
	now := time.Now()
	d.owedPass(now)
	d.owedPass(now.Add(2 * owedPushAfter))
	if held := heldOn(t, d, orch.ID); len(held) != 1 || held[0]["source"] != NoticeNoLauncher {
		t.Fatalf("the orchestrator holds %v, want only the report", held)
	}
	if n, _, _ := d.owedFor(w); n != 0 {
		t.Fatalf("the worker also owes: %d", n)
	}
}

func TestAnOrphansPushDoesNotNameALauncher(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	orch := orchCard(t, d, "chief")
	w := orphanWorker(t, d, "worker", "ghost")
	endWorker(t, d, w)
	now := time.Now()
	d.owedPass(now)
	d.owedPass(now.Add(owedPushAfter + time.Second))
	found := false
	for _, h := range heldOn(t, d, orch.ID) {
		txt := h["text"].(string)
		if strings.Contains(txt, "no launcher, and has been waiting") {
			found = true
		}
		if strings.Contains(txt, "has not answered") || strings.Contains(txt, "its launcher") {
			t.Fatalf("an orphan's push names a launcher: %q", txt)
		}
	}
	if !found {
		t.Fatalf("no push for the orphan: %v", heldOn(t, d, orch.ID))
	}
}

func TestAWorkerWhoseLauncherIsOnAnotherRoomIsNamedNotCalledLauncherless(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	orch := orchCard(t, d, "chief")
	w := orphanWorker(t, d, "worker", "boss@room-e")
	endWorker(t, d, w)
	now := time.Now()
	d.owedPass(now)
	d.owedPass(now.Add(owedPushAfter + time.Second))
	for _, h := range heldOn(t, d, orch.ID) {
		if strings.Contains(h["text"].(string), "boss@room-e has not answered") {
			return
		}
	}
	t.Fatalf("the push does not name the remote launcher: %v", heldOn(t, d, orch.ID))
}

func TestAnOrphanWithNoOrchestratorHoldsNothingOnItsOwnCard(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	w := orphanWorker(t, d, "worker", "ghost")
	endWorker(t, d, w)
	d.owedPass(time.Now())
	if n, _, orphan := d.owedFor(w); n != 1 || !orphan {
		t.Fatalf("the row shows %d (orphan %v)", n, orphan)
	}
	if held := heldOn(t, d, w.ID); len(held) != 0 {
		t.Fatalf("the worker was written to: %v", held)
	}
	if msgs := pendingFrom(t, d, w.ID); len(msgs) != 0 {
		t.Fatalf("the worker was queued: %v", msgs)
	}
}

func TestACardTheOperatorLaunchedStillStampsItsReport(t *testing.T) {
	d := testDaemon(t)
	d.hk.stopAfterReport = func(runnerStopper, string) error { return nil }
	w := peerCard(t, d, "worker")
	if err := d.st.SetLineage(w.ID, store.HumanLauncher, ""); err != nil {
		t.Fatal(err)
	}
	prompt(t, d, w.ID)
	rec, _ := finishWith(t, d, FinishRequest{Agent: "worker", Status: ReportDone, NoCommit: "research", Recap: "done"})
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got, _ := d.st.Get(w.ID); got.ReportedAt == nil {
		t.Fatal("the operator's card reported and reported_at stayed empty")
	}
}

func TestALaunchNamedAtriumMovesOnToTheNextName(t *testing.T) {
	t.Parallel()
	free := func(string) (bool, error) { return false, nil }
	for title, cwd := range map[string]string{"": "/home/c/atrium", "Atrium": "/x/y", "ATRIUM": "/x/y"} {
		if got, err := launchedName(title, cwd, free); err != nil || got != "atrium-2" {
			t.Fatalf("title %q cwd %q: %q %v", title, cwd, got, err)
		}
	}
}

func TestADismissedQuestionStaysClosedUntilANewOne(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	d.peerSaid(worker.WireName, launcher, askTable, KindNeeds)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now())
	d.closeOwed(worker.ID, "dismissed")
	d.owedPass(time.Now().Add(time.Minute))
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("a dismissed question reopened: %d", n)
	}
}

// A launcher that re-tasks a worker by TYPING writes the prompt before peerSaid closes the item, so the
// close is stamped after it. The worker's next silent ending still owes. M6 of the review.
func TestARetaskedWorkerOwesAgainInTheTypedAndTheQueuedOrder(t *testing.T) {
	t.Parallel()
	for _, typed := range []bool{true, false} {
		d := testDaemon(t)
		launcher, worker := launchedPair(t, d)
		endWorker(t, d, worker)
		d.owedPass(time.Now())
		if n, _, _ := d.owedFor(launcher); n != 1 {
			t.Fatalf("typed %v: the first ending opened %d", typed, n)
		}
		time.Sleep(5 * time.Millisecond) // wait: spaces the retask's stamp after the first ending, no event marks it
		retask := func() {
			if err := d.st.SetStatus(worker.ID, store.StatusRunning); err != nil {
				t.Fatal(err)
			}
			if err := d.st.AppendEvent(worker.ID, store.EventPrompted, map[string]any{
				"text": "one more thing", "via": "terminal", "from_peer": launcher.WireName}); err != nil {
				t.Fatal(err)
			}
		}
		say := func() {
			w, _ := d.st.Get(worker.ID)
			d.peerSaid(launcher.WireName, w, "one more thing", KindNeeds)
		}
		if typed {
			retask()
			say()
		} else {
			say()
			time.Sleep(5 * time.Millisecond) // wait: spaces the retask's stamp after the say, no event marks it
			retask()
		}
		if n, _, _ := d.owedFor(launcher); n != 0 {
			t.Fatalf("typed %v: the say left %d open", typed, n)
		}
		time.Sleep(5 * time.Millisecond) // wait: spaces the second ending's stamp after the retask, no event marks it
		endWorker(t, d, worker)
		d.owedPass(time.Now().Add(time.Second))
		if n, _, _ := d.owedFor(launcher); n != 1 {
			t.Fatalf("typed %v: the second silent ending opened %d, want one", typed, n)
		}
	}
}

// A question asked while an older one's item is open is answered by the close, however it closes.
func TestAQuestionAskedWhileAnItemIsOpenIsClosedWithIt(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	d.peerSaid(worker.WireName, launcher, askTable, KindNeeds)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now())
	time.Sleep(5 * time.Millisecond) // wait: spaces the second question's stamp after the pass, no event marks it
	d.peerSaid(worker.WireName, launcher, askColumn, KindNeeds)
	time.Sleep(5 * time.Millisecond) // wait: spaces the close's stamp after the second question, no event marks it
	d.closeOwed(worker.ID, "dismissed")
	d.owedPass(time.Now().Add(time.Minute))
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("a question asked before the close reopened it: %d", n)
	}
}

// A dismissed permission wait does not let an old, stale question open an item.
func TestADifferentReasonFromBeforeTheCloseDoesNotReopen(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	d.peerSaid(worker.WireName, launcher, askTable, KindNeeds)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsPermission); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	d.owedPass(now.Add(owedPermAfter + time.Second))
	it, _ := d.st.OwedItemOf(worker.ID)
	if it == nil || it.Reason != owedPermission {
		t.Fatalf("item = %+v", it)
	}
	time.Sleep(5 * time.Millisecond) // wait: spaces the close's stamp after the item opened, no event marks it
	d.closeOwed(worker.ID, "dismissed")
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	d.owedPass(now.Add(2 * owedPermAfter))
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("a stale question reopened after a dismissed permission wait: %d", n)
	}
}

// An orphan's report was its one notice. Re-tasked, and ending silent again, it owes again.
func TestAnOrphanThatIsRetaskedAfterItsReportOwesAgain(t *testing.T) {
	d := testDaemon(t)
	d.hk.stopAfterReport = func(runnerStopper, string) error { return nil }
	w := orphanWorker(t, d, "worker", "ghost")
	orch := orchCard(t, d, "chief")
	finishWith(t, d, FinishRequest{Agent: "worker", Status: ReportDone, NoCommit: "research", Recap: "done"})
	d.owedPass(time.Now())
	if n := len(heldOn(t, d, orch.ID)); n != 1 {
		t.Fatalf("the report made %d notices", n)
	}
	time.Sleep(5 * time.Millisecond) // wait: spaces the prompt's stamp after the report, no event marks it
	prompt(t, d, w.ID)
	endWorker(t, d, w)
	d.owedPass(time.Now().Add(time.Second))
	d.owedPass(time.Now().Add(owedPushAfter + time.Minute))
	if it, _ := d.st.OwedItemOf(w.ID); it == nil {
		t.Fatal("a re-tasked orphan that ended silently owes nothing")
	}
}

const (
	askTable  = "Open Questions:\n1. which table?"
	askColumn = "Open Questions:\n1. and which column?"
)

// A worker's plain say to its launcher is its report, and the default kind is needs. It owes the
// launcher nothing and holds no notice on it. A say that ends in an Open Questions list does.
func TestAReportSayOpensNothingOnTheLauncherButAQuestionListDoes(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	launcher, worker := launchedPair(t, d)
	d.peerSaid(launcher.WireName, worker, "merge it and tell me", KindNeeds)
	worker, _ = d.st.Get(worker.ID)
	d.peerSaid(worker.WireName, launcher, "merged, 28 pass", KindNeeds)
	if err := d.st.SetStatus(worker.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	d.owedPass(time.Now())
	d.owedPass(time.Now().Add(2 * owedPushAfter))
	if n, _, _ := d.owedFor(launcher); n != 0 {
		t.Fatalf("a result opened %d on the launcher", n)
	}
	if n := owedHeld(t, d, launcher.ID, "owes an answer"); n != 0 {
		t.Fatalf("a result held %d notices on the launcher", n)
	}
	d.peerSaid(worker.WireName, launcher, "merged, one thing left.\n\nOpen Questions:\n1. drop the branch?", KindNeeds)
	d.owedPass(time.Now())
	if n, _, _ := d.owedFor(launcher); n != 1 {
		t.Fatalf("a say with an Open Questions list opened %d, want 1", n)
	}
}
