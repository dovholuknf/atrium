//go:build integration

package daemon

import (
	"context"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

func fastWrap(t *testing.T, d *Daemon) {
	t.Helper()
	fastNewContext(t, d)
	d.hk.WrapTiming.Poll = 5 * time.Millisecond
}

// runWrap runs the wrap-up in the background and returns where its report lands.
func runWrap(d *Daemon, wait time.Duration) chan cycle.WrapReport {
	out := make(chan cycle.WrapReport, 1)
	go func() { out <- d.WrapUpForRestart(context.Background(), wait, "a test") }()
	return out
}

func report(t *testing.T, ch chan cycle.WrapReport) cycle.WrapReport {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("the wrap-up never finished")
		return cycle.WrapReport{}
	}
}

func wakeOf(d *Daemon, id string) *store.RestartWake {
	ws, _ := d.st.RestartWakes()
	for _, w := range ws {
		if w.TaskID == id {
			return w
		}
	}
	return nil
}

func TestWrapWaitsForAQuietPointAndTypesNothing(t *testing.T) {
	d := testDaemon(t)
	fastWrap(t, d)
	task, f, _ := ncCard(t, d)
	midTurn(d, task.ID)

	ch := runWrap(d, time.Minute)
	select {
	case <-ch:
		t.Fatal("the wrap-up ended while the card was mid-turn")
	case <-time.After(100 * time.Millisecond): // a negative check, the wrap-up must still be waiting
	}
	ncTurnEnds(d, task.ID)
	rep := report(t, ch)
	if len(rep.Ready) != 1 || len(rep.Unanswered) != 0 || len(rep.Woken) != 0 {
		t.Fatalf("report = %+v", rep)
	}
	if f.written() != "" || wakeOf(d, task.ID) != nil {
		t.Fatalf("the wrap-up typed or queued something: %q", f.written())
	}
}

func historySays(d *Daemon, id, what string) bool {
	evs, _ := d.st.Events(id, 100)
	for _, e := range evs {
		if strings.Contains(string(e.Payload), what) {
			return true
		}
	}
	return false
}

func TestWrapTimeoutNamesTheCardAndTypesNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d := testDaemon(t)
	fastWrap(t, d)
	task, f, _ := ncCard(t, d)
	midTurn(d, task.ID)

	start := time.Now()
	rep := report(t, runWrap(d, 300*time.Millisecond))
	if time.Since(start) < 250*time.Millisecond {
		t.Fatalf("the wrap-up gave up after %s, before its wait", time.Since(start))
	}
	if len(rep.Unanswered) != 1 || rep.Unanswered[0] != task.DisplayTitle() || len(rep.Woken) != 0 {
		t.Fatalf("report = %+v", rep)
	}
	if f.written() != "" || wakeOf(d, task.ID) != nil {
		t.Fatalf("the wrap-up typed or queued something: %q", f.written())
	}
	if !historySays(d, task.ID, "was still working after") {
		t.Fatal("the card's history does not say it was still working")
	}
}

func TestWrapSkipsACardWhoseRunnerSurvivesUnlessTheRestartEndsIt(t *testing.T) {
	d := testDaemon(t)
	fastWrap(t, d)
	d.hk.RunnerSurvives = func(string) bool { return true }
	task, _, _ := ncCard(t, d)
	midTurn(d, task.ID)

	if rep := report(t, runWrap(d, time.Minute)); len(rep.Asked) != 0 {
		t.Fatalf("a card whose runner survives was waited on: %+v", rep)
	}
	ch := make(chan cycle.WrapReport, 1)
	go func() { ch <- d.WrapUpForRestart(cycle.WrapEndsRunners(context.Background()), time.Minute, "a test") }()
	select {
	case <-ch:
		t.Fatal("a restart that ends the runner did not wait for the working card")
	case <-time.After(100 * time.Millisecond): // a negative check, the wrap-up must still be waiting
	}
	ncTurnEnds(d, task.ID)
	if rep := report(t, ch); len(rep.Ready) != 1 {
		t.Fatalf("a restart that ends the runner did not wait: %+v", rep)
	}
}

func TestWrapLeavesAnIdleCardAlone(t *testing.T) {
	d := testDaemon(t)
	fastWrap(t, d)
	task, f, _ := ncCard(t, d)
	ncTurnEnds(d, task.ID)

	rep := report(t, runWrap(d, time.Minute))
	if len(rep.Asked) != 0 || f.written() != "" || wakeOf(d, task.ID) != nil {
		t.Fatalf("an idle card was asked or woken: %+v %q", rep, f.written())
	}
}

func wrapShutdownReq(query string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/shutdown"+query, nil)
	req.Header.Set("X-Atrium-Token", "tok")
	return req
}

func stopped(d *Daemon) bool {
	select {
	case <-d.stop.ch:
		return true
	default:
		return false
	}
}

func TestShutdownWaitsForAQuietPointFirst(t *testing.T) {
	d := testDaemon(t)
	fastWrap(t, d)
	d.opts.ShutdownToken = "tok"
	task, f, _ := ncCard(t, d)
	midTurn(d, task.ID)
	if err := d.st.SetSetting(store.SettingRestartWrapWait, "10"); err != nil {
		t.Fatal(err)
	}

	d.handleShutdown(httptest.NewRecorder(), wrapShutdownReq(""))
	until(t, "the wrap-up waiting", func() bool { return wrapRunning(d) })
	if stopped(d) {
		t.Fatal("the room stopped while the wrap-up waited")
	}
	ncTurnEnds(d, task.ID)
	until(t, "the stop after the quiet point", func() bool { return stopped(d) })
	if f.written() != "" || wakeOf(d, task.ID) != nil {
		t.Fatalf("the stop typed or queued something: %q", f.written())
	}
}

func TestShutdownNowDoesNotAskOrWake(t *testing.T) {
	d := testDaemon(t)
	fastWrap(t, d)
	d.opts.ShutdownToken = "tok"
	task, f, _ := ncCard(t, d)
	midTurn(d, task.ID)

	d.handleShutdown(httptest.NewRecorder(), wrapShutdownReq("?now=1"))
	until(t, "the stop", func() bool { return stopped(d) })
	if f.written() != "" || wakeOf(d, task.ID) != nil {
		t.Fatalf("the opt-out asked or woke a card: %q", f.written())
	}
}

func TestShutdownNowEndsAWrapUpAlreadyWaiting(t *testing.T) {
	d := testDaemon(t)
	fastWrap(t, d)
	d.opts.ShutdownToken = "tok"
	task, _, _ := ncCard(t, d)
	midTurn(d, task.ID)
	if err := d.st.SetSetting(store.SettingRestartWrapWait, "3600"); err != nil {
		t.Fatal(err)
	}

	d.handleShutdown(httptest.NewRecorder(), wrapShutdownReq(""))
	until(t, "the wrap-up waiting", func() bool { return wrapRunning(d) })
	d.handleShutdown(httptest.NewRecorder(), wrapShutdownReq("?now=1"))
	until(t, "the stop", func() bool { return stopped(d) })
}

func TestRestartWrapWaitSetting(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	if got := d.st.RestartWrapWait(); got != 5*time.Minute {
		t.Fatalf("default = %s", got)
	}
	for _, bad := range []string{"5", "9999", "soon"} {
		if _, err := store.CheckRestartWrapWait(bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	_ = d.st.SetSetting(store.SettingRestartWrapWait, "90")
	if got := d.st.RestartWrapWait(); got != 90*time.Second {
		t.Fatalf("set = %s", got)
	}
}

func TestSecondStopJoinsTheRunningWrapUp(t *testing.T) {
	d := testDaemon(t)
	fastWrap(t, d)
	d.opts.ShutdownToken = "tok"
	task, _, _ := ncCard(t, d)
	midTurn(d, task.ID)
	if err := d.st.SetSetting(store.SettingRestartWrapWait, "3600"); err != nil {
		t.Fatal(err)
	}

	d.handleShutdown(httptest.NewRecorder(), wrapShutdownReq(""))
	until(t, "the wrap-up waiting", func() bool { return wrapRunning(d) })
	joined := make(chan cycle.WrapReport, 1)
	go func() { joined <- d.WrapUpForRestart(context.Background(), time.Hour, "a second stop") }()
	d.handleShutdown(httptest.NewRecorder(), wrapShutdownReq(""))
	time.Sleep(50 * time.Millisecond) // wait: a negative check, the second stop must not return while the wrap-up runs
	select {
	case <-joined:
		t.Fatal("the second stop did not wait for the running wrap-up")
	default:
	}
	if stopped(d) {
		t.Fatal("the room stopped while the wrap-up waited")
	}
	ncTurnEnds(d, task.ID)
	rep := report(t, joined)
	if !rep.Already || len(rep.Ready) != 1 {
		t.Fatalf("the joiner got %+v, want the running outcome", rep)
	}
	until(t, "the stop", func() bool { return stopped(d) })
}

func TestJoinGivesUpPastTheRunningDeadline(t *testing.T) {
	d := testDaemon(t)
	d.hk.WrapJoinMargin = 20 * time.Millisecond
	run, mine := d.Wrap.Begin(func() {}, time.Now().Add(20*time.Millisecond))
	if !mine {
		t.Fatal("begin refused")
	}
	start := time.Now()
	rep := d.JoinWrapUp(context.Background(), run)
	if !rep.Already || time.Since(start) > 2*time.Second {
		t.Fatalf("join = %+v after %s", rep, time.Since(start))
	}
}

func TestCapWrapWait(t *testing.T) {
	if got := cycle.CapWrapWait(99999 * time.Second); got != time.Hour {
		t.Fatalf("over-cap = %s", got)
	}
	if got := cycle.CapWrapWait(90 * time.Second); got != 90*time.Second {
		t.Fatalf("under-cap = %s", got)
	}
}

func wrapRunning(d *Daemon) bool {
	d.Wrap.Mu.Lock()
	defer d.Wrap.Mu.Unlock()
	return d.Wrap.Running
}
