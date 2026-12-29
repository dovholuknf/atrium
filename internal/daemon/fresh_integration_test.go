//go:build integration

package daemon

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An empty board looks the same whether your state is gone or whether you are
// pointed at the wrong file. Only one of those is a problem, and the daemon is
// the only thing that knows which.
//
// This is not hypothetical: WORKTREE_ROOT unset once sent the path to the home
// directory, and a hundred and twenty five rules appeared to have vanished.
func TestNewDatabaseIsAnnouncedLoudly(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	_, logs, cancel, _ := startDaemonWith(t, func(o *Options) {
		last := filepath.Join(filepath.Dir(o.LocationFile), "lastdb.json")
		if err := os.WriteFile(last, []byte(`{"db":"/elsewhere/atrium.db"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	defer cancel()

	out := logs.String()
	if !strings.Contains(out, "THIS IS A NEW DATABASE") {
		t.Fatalf("creating a database said nothing about it:\n%s", out)
	}
	if !strings.Contains(out, "WORKTREE_ROOT") {
		t.Errorf("the warning does not name the usual cause:\n%s", out)
	}
}

// With no daemon ever run here, a new database is the expected first start and is said calmly.
func TestAFirstStartIsNotAWarning(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	_, logs, cancel, _ := startDaemon(t)
	defer cancel()

	out := logs.String()
	if strings.Contains(out, "THIS IS A NEW DATABASE") {
		t.Fatalf("a first start was warned about as the wrong path:\n%s", out)
	}
	if !strings.Contains(out, "first run here") {
		t.Fatalf("a first start did not say it made a database:\n%s", out)
	}
}

// The warning has to be rare enough to mean something. A daemon reopening the
// database it made last time must be silent about it, or the notice becomes
// noise and stops being read.
func TestReopeningADatabaseIsQuiet(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	dir := t.TempDir()
	path := filepath.ToSlash(filepath.Join(dir, "atrium.db"))
	opts := Options{
		AgentAddr: freePort(t),
		HumanAddr: freePort(t),
		DBPath:    path,
		LongPoll:  2 * time.Second,
		// Never the machine's real one. See Options.LocationFile.
		LocationFile: filepath.Join(dir, "daemon.json"),
	}

	first, err := testNew(opts)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	_ = first.Close()

	logs := &safeBuf{}
	old := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(old) })

	opts.AgentAddr, opts.HumanAddr = freePort(t), freePort(t)
	second, err := testNew(opts)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = second.Run(ctx) }()
	logs.waitFor(t, "ready. ctrl-c to stop")

	if strings.Contains(logs.String(), "THIS IS A NEW DATABASE") {
		t.Fatalf("reopening an existing database warned anyway:\n%s", logs.String())
	}
}
