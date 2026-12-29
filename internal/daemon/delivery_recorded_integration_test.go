//go:build integration

package daemon

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// reproDaemon is testDaemon with the database path, so a test can reach the file a second way.
func reproDaemon(t *testing.T) (*Daemon, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.ToSlash(filepath.Join(dir, "atrium.db"))
	seedMigratedDB(t, path)
	d, err := testNew(Options{
		AgentAddr: freePort(t), HumanAddr: freePort(t), DBPath: path, LongPoll: time.Second,
		LocationFile: filepath.Join(dir, "daemon.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	closeAtCleanup(t, d)
	return d, path
}

// rawDB is a second connection to the room's file.
func rawDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// bug: a lost notice is never retried (a2a.go:288)
func TestReproNoticeIsNotRecordedWhenItsMessageCouldNotBeQueued(t *testing.T) {
	d, path := reproDaemon(t)
	launcher, worker := launchedPair(t, d)
	worker, _ = d.st.Get(worker.ID)
	db := rawDB(t, path)
	if _, err := db.Exec(`CREATE TRIGGER repro_no_message BEFORE INSERT ON message
		BEGIN SELECT RAISE(ABORT, 'repro: the queue write fails'); END`); err != nil {
		t.Fatal(err)
	}
	if d.notifyLauncher(worker, "silent", "k1", "the worker stopped") {
		t.Fatal("the notice reported as sent, and its message cannot have been queued")
	}
	var notices, queued int
	if err := db.QueryRow(`SELECT COUNT(*) FROM a2a_notice WHERE worker_id = ?`, worker.ID).Scan(&notices); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM message WHERE task_id = ?`, launcher.ID).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if notices > 0 && queued == 0 {
		t.Fatalf("the notice is recorded as sent (%d row) and nothing was queued, so no later tick sends it", notices)
	}
}

// bug: a nudge can be recorded and never sent (item_stuck.go:113)
func TestReproRetypeIsNotRecordedWhenItsMessageCouldNotBeQueued(t *testing.T) {
	d, path := reproDaemon(t)
	_, worker, it := itemRunning(t, d, "")
	blockWith(t, d, "need the staging key")
	if _, _, err := d.itemUnblock(it.ID, "use KEY-9", "orchestrator"); err != nil {
		t.Fatal(err)
	}
	if err := d.markDelivered(worker.ID, "stop", messageIDs(pendingFrom(t, d, worker.ID))); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, path)
	var before int
	if err := db.QueryRow(`SELECT COUNT(*) FROM message WHERE task_id = ?`, worker.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER repro_no_message BEFORE INSERT ON message
		BEGIN SELECT RAISE(ABORT, 'repro: the queue write fails'); END`); err != nil {
		t.Fatal(err)
	}
	d.sweepItems(time.Now().Add(3 * time.Minute))
	var after int
	var retyped string
	if err := db.QueryRow(`SELECT COUNT(*) FROM message WHERE task_id = ?`, worker.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT retyped_at FROM item_mirror WHERE item_id = ?`, it.ID).Scan(&retyped); err != nil {
		t.Fatal(err)
	}
	if retyped != "" && after == before {
		t.Fatalf("the answer is marked typed again at %s and no message was queued, so it is never retried", retyped)
	}
}
