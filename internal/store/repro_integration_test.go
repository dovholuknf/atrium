//go:build integration

package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func reproPath(t *testing.T, s *Store) string {
	t.Helper()
	var path string
	if err := s.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	return path
}

// lockAfter forces a real SQLITE_BUSY between a method's two writes, through the clock the store asks between them.
func lockAfter(t *testing.T, s *Store, committed string, args ...any) (locked *atomic.Bool) {
	t.Helper()
	locked = &atomic.Bool{}
	other, err := sql.Open("sqlite", reproPath(t, s))
	if err != nil {
		t.Fatal(err)
	}
	other.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = other.Close() })
	if _, err := s.db.Exec(`PRAGMA busy_timeout = 0`); err != nil {
		t.Fatal(err)
	}
	released := false
	s.clock = func() time.Time {
		n := 0
		if locked.Load() && !released {
			released = true
			_, _ = other.Exec(`ROLLBACK`)
		} else if !locked.Load() && other.QueryRow(committed, args...).Scan(&n) == nil && n > 0 {
			if _, err := other.Exec(`BEGIN IMMEDIATE`); err == nil {
				locked.Store(true)
			}
		}
		return wallNow()
	}
	t.Cleanup(func() { s.clock = nil })
	return locked
}

func reproEvents(t *testing.T, s *Store, card, kind, holds string) int {
	t.Helper()
	n := 0
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM event WHERE task_id = ? AND kind = ? AND instr(payload, ?) > 0`,
		card, kind, holds).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestReproDecideLosesAudit(t *testing.T) {
	t.Parallel()
	s := openTestStore(t)
	c := mustRegister(t, s, "a")
	p, _, err := s.RecordPermission(c.ID, "Bash", "ls", "k", "")
	if err != nil {
		t.Fatal(err)
	}
	locked := lockAfter(t, s, `SELECT COUNT(*) FROM permission WHERE id = ? AND decided_at IS NOT NULL`, p.ID)
	got, err := s.DecidePermissionBy(p.ID, "approve", "", "you")
	if err != nil {
		t.Fatal(err)
	}
	if n := reproEvents(t, s, c.ID, EventPermDecided, p.ID); n != 1 {
		t.Errorf("decided %q with no error, but %d audit rows, want 1 (real SQLITE_BUSY forced: %v)", got.Decision, n, locked.Load())
	}
}

func TestReproRewriteLosesAudit(t *testing.T) {
	t.Parallel()
	s := openTestStore(t)
	c := mustRegister(t, s, "a")
	p, _, err := s.RecordPermission(c.ID, "Bash", "ls", "k", "")
	if err != nil {
		t.Fatal(err)
	}
	locked := lockAfter(t, s, `SELECT COUNT(*) FROM permission WHERE id = ? AND command = 'pwd'`, p.ID)
	if err := s.RewriteCommand(p.ID, "pwd"); err != nil {
		t.Fatal(err)
	}
	if n := reproEvents(t, s, c.ID, EventPermRequested, `"rewritten":true`); n != 1 {
		t.Errorf("rewritten with no error, but %d audit rows, want 1 (real SQLITE_BUSY forced: %v)", n, locked.Load())
	}
}

func TestReproArchiveCulledLosesAudit(t *testing.T) {
	t.Parallel()
	s := openTestStore(t)
	c := mustRegister(t, s, "a")
	locked := lockAfter(t, s, `SELECT COUNT(*) FROM task WHERE id = ? AND archived_at != ''`, c.ID)
	if err := s.ArchiveCulled(c.ID, "merged"); err != nil {
		t.Fatal(err)
	}
	if n := reproEvents(t, s, c.ID, EventNotified, `"archived":true`); n != 1 {
		t.Errorf("archived with no error, but %d audit rows, want 1 (real SQLITE_BUSY forced: %v)", n, locked.Load())
	}
}

func TestReproSetStatusLosesAudit(t *testing.T) {
	t.Parallel()
	s := openTestStore(t)
	c := mustRegister(t, s, "a")
	to := StatusDone
	if c.Status == to {
		t.Fatalf("a new card is already %s", to)
	}
	locked := lockAfter(t, s, `SELECT COUNT(*) FROM task WHERE id = ? AND status = ?`, c.ID, to)
	if err := s.SetStatusBecause(c.ID, to, ""); err != nil {
		t.Fatal(err)
	}
	if n := reproEvents(t, s, c.ID, EventStatusChanged, `"to":"`+to+`"`); n != 1 {
		t.Errorf("status set with no error, but %d status events, want 1 (real SQLITE_BUSY forced: %v)", n, locked.Load())
	}
}

func TestReproSetLauncherHalfMoves(t *testing.T) {
	t.Parallel()
	s := openTestStore(t)
	c := mustRegister(t, s, "worker")
	c.SpawnedBy, c.SpawnedByID = "boss@room", "boss"
	if _, err := s.CreateWorkItem(c, NewWorkItem{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER repro_stop BEFORE UPDATE ON work_item
		BEGIN SELECT RAISE(ABORT, 'stopped here'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLauncher(c.ID, "new@room", "new-id"); err == nil {
		t.Fatal("the second UPDATE did not fail, so this proves nothing")
	}
	if got := mustGet(t, s, c.ID); got.SpawnedByID == "new-id" {
		t.Errorf("SetLauncher failed, but the card already points at %q while its work item does not", got.SpawnedByID)
	}
}

func TestReproSetOverridesLostUpdate(t *testing.T) {
	t.Parallel()
	s := openTestStore(t)
	c := mustRegister(t, s, "a")
	var once atomic.Bool
	second := make(chan error, 1)
	// The second call runs in the first's read to write gap, bounded because a transaction makes it wait.
	s.clock = func() time.Time {
		if once.CompareAndSwap(false, true) {
			done := make(chan struct{})
			go func() {
				defer close(done)
				second <- s.SetOverrides(c.ID, map[string]string{"b": "2"})
			}()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		}
		return wallNow()
	}
	if err := s.SetOverrides(c.ID, map[string]string{"a": "1"}); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if got := mustGet(t, s, c.ID).Overrides; got["a"] != "1" || got["b"] != "2" {
		t.Errorf("both calls answered no error, but overrides = %v, want a=1 and b=2", got)
	}
}

func TestReproTagCutInsideRune(t *testing.T) {
	t.Parallel()
	got := NormalizeTags([]string{"a" + strings.Repeat("é", 30)})
	if len(got) != 1 || !utf8.ValidString(got[0]) {
		t.Errorf("tag %q is not valid UTF-8", got)
	}
}

// failRead reopens the store's database through a driver that fails one SELECT on table after its first row, once.
func failRead(t *testing.T, s *Store, table string, fail error) {
	t.Helper()
	f := &faultConnector{drv: s.db.Driver(), path: reproPath(t, s), table: table, fail: fail}
	db := sql.OpenDB(f)
	db.SetMaxOpenConns(1)
	real := s.db
	s.db = db
	t.Cleanup(func() {
		if !f.fired.Load() {
			t.Error("the read fault never fired, so this proves nothing")
		}
		s.db = real
		_ = db.Close()
	})
}

type faultConnector struct {
	drv   driver.Driver
	path  string
	table string
	fail  error
	fired atomic.Bool
}

func (f *faultConnector) Driver() driver.Driver { return f.drv }
func (f *faultConnector) Connect(context.Context) (driver.Conn, error) {
	c, err := f.drv.Open(f.path)
	return faultConn{c, f}, err
}

type faultConn struct {
	driver.Conn
	f *faultConnector
}

func (c faultConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
}

func (c faultConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	if err != nil || !strings.Contains(strings.Join(strings.Fields(q), " "), "FROM "+c.f.table) {
		return rows, err
	}
	return &faultRows{Rows: rows, f: c.f}, nil
}

type faultRows struct {
	driver.Rows
	f *faultConnector
	n int
}

func (r *faultRows) Next(dest []driver.Value) error {
	if r.n == 1 && r.f.fired.CompareAndSwap(false, true) {
		return r.f.fail
	}
	r.n++
	return r.Rows.Next(dest)
}

func reproPR(t *testing.T, s *Store, n int, claim string) {
	t.Helper()
	p, _, err := s.CreatePR(NewPR{URL: "https://github.com/o/r/pull/1", Host: "github.com", Org: "o", Repo: "r",
		Number: n, RunDir: filepath.ToSlash(filepath.Join(t.TempDir(), "run")), Claim: claim})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPRState(p.ID, "running", "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestReproRetriedListRepeats(t *testing.T) {
	t.Parallel()
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name, table string
		seed        func(t *testing.T, s *Store, card string)
		read        func(s *Store, card string) (int, error)
	}{
		{"Artifacts", "artifact", func(t *testing.T, s *Store, card string) {
			must(t, s.RecordArtifact(Artifact{TaskID: card, Kind: "file", Ref: "a"}))
			must(t, s.RecordArtifact(Artifact{TaskID: card, Kind: "file", Ref: "b"}))
		}, func(s *Store, card string) (int, error) { l, err := s.Artifacts(card); return len(l), err }},
		{"Findings", "card_finding", func(t *testing.T, s *Store, card string) {
			for range 2 {
				_, err := s.FindingAdd(Finding{Card: card, Title: "x", Grp: "single"})
				must(t, err)
			}
		}, func(s *Store, card string) (int, error) { l, err := s.Findings(card); return len(l), err }},
		{"cardHomes", "card_home", func(t *testing.T, s *Store, _ string) {
			must(t, s.CardHomeAdd("/h/1", "b", "t", 1, nil))
			must(t, s.CardHomeAdd("/h/2", "b", "t", 2, nil))
		}, func(s *Store, _ string) (int, error) { l, err := s.CardHomesOf("b", "t"); return len(l), err }},
		{"UnreadHeldNotices", "(SELECT at, payload FROM event", func(t *testing.T, s *Store, card string) {
			must(t, s.AppendEvent(card, EventNotified, HeldNoticePayload("fyi", "w", "w1", "one")))
			must(t, s.AppendEvent(card, EventNotified, HeldNoticePayload("fyi", "w", "w1", "two")))
		}, func(s *Store, card string) (int, error) { l, err := s.UnreadHeldNotices(card); return len(l), err }},
		{"WorkerIDs", "work_item", func(t *testing.T, s *Store, _ string) {
			for _, n := range []string{"w1", "w2"} {
				w := mustRegister(t, s, n)
				w.SpawnedBy, w.SpawnedByID = "boss@room", "boss"
				_, err := s.CreateWorkItem(w, NewWorkItem{})
				must(t, err)
			}
		}, func(s *Store, _ string) (int, error) { l, err := s.WorkerIDs("boss"); return len(l), err }},
		{"WantedCardShares", "card_share", func(t *testing.T, s *Store, _ string) {
			must(t, s.PutCardShare(CardShare{Mode: "public", TaskID: "c1", Wanted: true}))
			must(t, s.PutCardShare(CardShare{Mode: "public", TaskID: "c2", Wanted: true}))
		}, func(s *Store, _ string) (int, error) { l, err := s.WantedCardShares(); return len(l), err }},
		{"StaleCardShares", "card_share", func(t *testing.T, s *Store, _ string) {
			must(t, s.PutCardShare(CardShare{Mode: "public", TaskID: "c1"}))
			must(t, s.PutCardShare(CardShare{Mode: "public", TaskID: "c2"}))
		}, func(s *Store, _ string) (int, error) { l, err := s.StaleCardShares(); return len(l), err }},
		{"RequeueInterruptedPRs", "pr_review", func(t *testing.T, s *Store, _ string) {
			reproPR(t, s, 1, "")
			reproPR(t, s, 2, "")
		}, func(s *Store, _ string) (int, error) { l, err := s.RequeueInterruptedPRs(); return len(l), err }},
		{"PendingClaims", "pr_review", func(t *testing.T, s *Store, _ string) {
			reproPR(t, s, 1, "pending")
			reproPR(t, s, 2, "pending")
		}, func(s *Store, _ string) (int, error) { l, err := s.PendingClaims(); return len(l), err }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := openTestStore(t)
			card := mustRegister(t, s, "a").ID
			c.seed(t, s, card)
			failRead(t, s, c.table, errors.New("database is locked (5) (SQLITE_BUSY)"))
			if n, err := c.read(s, card); err != nil || n != 2 {
				t.Errorf("2 rows are stored, a read retried after its first row answers %d (err %v)", n, err)
			}
		})
	}
}

func TestReproReplayFrozenLosesMessages(t *testing.T) {
	t.Parallel()
	s := openTestStore(t)
	c := mustRegister(t, s, "old")
	if _, err := s.Freeze(c.ID, "m1", time.Hour); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"one", "two", "three"} {
		if _, err := s.QueueMessage(c.ID, text); err != nil {
			t.Fatal(err)
		}
	}
	failRead(t, s, "freeze_queue", errors.New("disk I/O error (10)"))
	n, err := s.Unfreeze(c.ID, "m1", true)
	kept := 0
	if qerr := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM message WHERE task_id = ?1) +
		(SELECT COUNT(*) FROM freeze_queue WHERE task_id = ?1)`, c.ID).Scan(&kept); qerr != nil {
		t.Fatal(qerr)
	}
	if kept != 3 {
		t.Errorf("3 messages were queued, %d are left after a read error (Unfreeze answered %d, %v)", kept, n, err)
	}
}
