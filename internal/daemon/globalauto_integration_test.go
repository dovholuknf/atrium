//go:build integration

package daemon

import (
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/store"
)

// A plain card, with auto mode off, to prove the global switch is what
// answered rather than anything about the card.
func plainTask(t *testing.T, d *Daemon, name string) *store.Task {
	t.Helper()
	task, _, err := d.st.Register(store.Observed{
		WireName: name, Worktree: "/tmp/atrium-test", Runner: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// The whole point: a session nobody turned loose individually is turned loose
// with everything else.
func TestGlobalAutoApprovesASessionThatWasNotSetUp(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	plainTask(t, d, "global-1")

	if _, auto := ask(t, d, "global-1", "Bash", "go test ./..."); auto != nil {
		t.Fatal("something answered before global auto was even on")
	}
	if err := d.st.SetGlobalAuto(true); err != nil {
		t.Fatal(err)
	}
	_, auto := ask(t, d, "global-1", "Bash", "go build ./...")
	if auto == nil {
		t.Fatal("global auto left the request for a human")
	}
	if auto.Decision != "approve" {
		t.Fatalf("global auto answered %q, wanted approve", auto.Decision)
	}
}

// The record has to say which switch answered. Six hours later, "I turned this
// session loose" and "I turned the whole board loose" are different answers.
func TestGlobalAutoIsRecordedUnderItsOwnName(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	plainTask(t, d, "global-2")
	if err := d.st.SetGlobalAuto(true); err != nil {
		t.Fatal(err)
	}

	id, _ := ask(t, d, "global-2", "Bash", "rm -rf /tmp/nothing")
	p, err := d.st.GetPermission(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.DecidedBy != "global-auto" {
		t.Fatalf("recorded as decided by %q, wanted global-auto", p.DecidedBy)
	}
}

// A session with its own auto mode on keeps saying so, rather than being
// relabeled by the global switch being on at the same time.
func TestPerSessionAutoKeepsItsOwnMarker(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	autoTask(t, d, "global-3")
	if err := d.st.SetGlobalAuto(true); err != nil {
		t.Fatal(err)
	}

	id, _ := ask(t, d, "global-3", "Bash", "ls")
	p, err := d.st.GetPermission(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.DecidedBy != "auto" {
		t.Fatalf("recorded as decided by %q, wanted auto", p.DecidedBy)
	}
}

// Global auto stops new questions. It does not discard answers already given,
// so a shelved card is still a standing no.
func TestGlobalAutoDoesNotOverrideShelving(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	task := plainTask(t, d, "global-4")
	if err := d.st.SetStatus(task.ID, store.StatusPaused); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetGlobalAuto(true); err != nil {
		t.Fatal(err)
	}

	_, auto := ask(t, d, "global-4", "Bash", "ls")
	if auto == nil || auto.Decision != "block" {
		t.Fatalf("a shelved card was let through by global auto: %+v", auto)
	}
}

// Off means asking again, immediately, with nothing to restart.
func TestGlobalAutoOffAsksAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	plainTask(t, d, "global-5")
	if err := d.st.SetGlobalAuto(true); err != nil {
		t.Fatal(err)
	}
	if _, auto := ask(t, d, "global-5", "Bash", "ls"); auto == nil {
		t.Fatal("global auto did not answer while it was on")
	}
	if err := d.st.SetGlobalAuto(false); err != nil {
		t.Fatal(err)
	}
	if _, auto := ask(t, d, "global-5", "Bash", "ls -la"); auto != nil {
		t.Fatalf("still answering after global auto was turned off: %+v", auto)
	}
}

// It is kept in the database on purpose. A restart is not consent to start
// asking again, and it is not consent to keep approving either: it is whatever
// it was when you left.
func TestGlobalAutoSurvivesAReopen(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, errCh := startDaemon(t)
	path := d.opts.DBPath
	if err := d.st.SetGlobalAuto(true); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-errCh:
		noteEnd(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("the daemon did not stop")
	}
	_ = d.Close()

	// A connection a goroutine was still using when the store closed is let go when that query ends, and until then
	// the reopen is refused as busy. A restart is a new process, which never sees that.
	var st *store.Store
	var err error
	testwait.PollEvery(testwait.HTTP, 5*time.Second, func() bool {
		st, err = store.Open(path)
		return err == nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if !st.GlobalAuto() {
		t.Fatal("global auto was forgotten across a restart")
	}
}

// The hub's board-wide switch reaches the room as a lease, so the room decides inside its own chain at once rather
// than parking the ask for the hub to answer seconds later.
func TestHubAutoLeaseDecidesAtOnceAndLapses(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	plainTask(t, d, "lease-1")

	d.st.SetHubAutoLease(time.Now().Add(time.Minute))
	start := time.Now()
	_, auto := ask(t, d, "lease-1", "Bash", "go build ./...")
	if auto == nil || auto.Decision != "approve" {
		t.Fatalf("a leased hub switch left the ask for a human: %+v", auto)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("decided after %s, wanted at once", time.Since(start))
	}
	d.st.SetHubAutoLease(time.Time{})
	if _, auto := ask(t, d, "lease-1", "Bash", "go vet ./..."); auto != nil {
		t.Fatal("an ended lease still approved")
	}
}
