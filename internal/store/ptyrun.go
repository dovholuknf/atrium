package store

import (
	"errors"
	"strings"
	"time"
)

// One row per terminal start, so an exit is filed exactly once. The key is the start and not the card, because a card
// is started many times.

const (
	// RunKindRunner is a card's runner, and RunKindShell is the plain shell
	// beside it. A card holds both at once, which is why a card id alone never
	// names a terminal.
	RunKindRunner = "runner"
	RunKindShell  = "shell"
)

// SettingPtyHost is `on` when new terminals should be started in a pty host
// rather than in this process. Unset is on, only `off` turns it off.
const SettingPtyHost = "pty_host"

// PtyHostOn reports whether the setting is on. Unset is on, so a room that never set it keeps its runners across a
// restart. A read failure answers off: the store is halted and nothing can be started anyway.
func (s *Store) PtyHostOn() bool {
	v, err := s.Setting(SettingPtyHost)
	return err == nil && !strings.EqualFold(strings.TrimSpace(v), "off")
}

// SettingCardRootRequired is `on` when the room refuses an agent launch whose directory is outside the card root.
const SettingCardRootRequired = "card_root_required"

// CardRootRequiredOn reports whether the setting is on. Unset is on, only `off` turns it off.
func (s *Store) CardRootRequiredOn() bool {
	v, err := s.Setting(SettingCardRootRequired)
	return err != nil || !strings.EqualFold(strings.TrimSpace(v), "off")
}

// NewRunID makes a run id: random, 128 bits, the same shape as every other key.
func NewRunID() string { return newID() }

// PtyRun is one terminal start.
type PtyRun struct {
	RunID   string
	TaskID  string
	Kind    string
	Host    string // empty for a terminal in the daemon's own process
	Started time.Time
	Filed   bool
}

// RecordRun writes a start down. Idempotent on run_id, so a retry is harmless.
func (s *Store) RecordRun(r PtyRun) error {
	if r.RunID == "" || r.TaskID == "" {
		return errors.New("a run needs a run_id and a task_id")
	}
	if r.Kind != RunKindRunner && r.Kind != RunKindShell {
		return errors.New("a run is a runner or a shell")
	}
	if r.Started.IsZero() {
		r.Started = s.now()
	}
	return s.guard(func() error {
		_, err := s.db.Exec(
			`INSERT OR IGNORE INTO pty_run (run_id, task_id, kind, host, started_at, filed_at)
			 VALUES (?, ?, ?, ?, ?, '')`,
			r.RunID, r.TaskID, r.Kind, r.Host, ts(r.Started))
		return err
	})
}

// Run reads one row. sql.ErrNoRows when there is none.
func (s *Store) Run(runID string) (*PtyRun, error) {
	var r PtyRun
	var started, filed string
	err := s.guard(func() error {
		return s.db.QueryRow(
			`SELECT run_id, task_id, kind, host, started_at, filed_at FROM pty_run WHERE run_id = ?`,
			runID).Scan(&r.RunID, &r.TaskID, &r.Kind, &r.Host, &started, &filed)
	})
	if err != nil {
		return nil, err
	}
	if t, perr := time.Parse(time.RFC3339Nano, started); perr == nil {
		r.Started = t
	}
	r.Filed = filed != ""
	return &r, nil
}

// UnfiledRunnerRuns is every runner start whose exit was never filed, oldest first.
func (s *Store) UnfiledRunnerRuns() ([]PtyRun, error) {
	var out []PtyRun
	err := s.guard(func() error {
		out = nil
		rows, err := s.db.Query(
			`SELECT run_id, task_id, kind, host, started_at FROM pty_run
			 WHERE filed_at = '' AND kind = ? ORDER BY started_at`, RunKindRunner)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r PtyRun
			var started string
			if err := rows.Scan(&r.RunID, &r.TaskID, &r.Kind, &r.Host, &started); err != nil {
				return err
			}
			if t, perr := time.Parse(time.RFC3339Nano, started); perr == nil {
				r.Started = t
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// PtyRunKeep is how long a filed run row stays. An exit is filed once and a row only exists to say so, so a
// filed row older than any host still holding that run is dead weight.
const PtyRunKeep = 7 * 24 * time.Hour

// PrunePtyRuns deletes filed rows that started more than keep ago and returns how many. An unfiled row is never
// deleted: it is a run a host may still hold, and the row is what lets a daemon file its exit.
func (s *Store) PrunePtyRuns(keep time.Duration) (int, error) {
	n := 0
	err := s.guard(func() error {
		res, err := s.db.Exec(`DELETE FROM pty_run WHERE filed_at != '' AND started_at < ?`, ts(s.now().Add(-keep)))
		if err != nil {
			return err
		}
		got, _ := res.RowsAffected()
		n = int(got)
		return nil
	})
	return n, err
}

// ExitFiling is everything one exit writes together.
type ExitFiling struct {
	TaskID string
	RunID  string
	// Kind names the row to create if the run was never recorded. Empty means
	// a runner.
	Kind string
	// Payload is the `exited` event. Nil files a run without an event, which is
	// what a shell's exit is: it belongs to nobody's history.
	Payload map[string]any
	// Why, when set, is written to the card in the same transaction.
	Why string
}

// FileExit records an exit at most once per (task_id, run_id) and reports whether this call did it.
//
// The row's mark, the `why` and the `exited` event commit together. A second call for the same pair changes nothing and
// returns false with no error. A run that was never recorded gets a row here, already marked.
//
// An empty RunID has no identity, so it files every time.
func (s *Store) FileExit(f ExitFiling) (bool, error) {
	filed := false
	err := s.inTx(func(tx *Tx) error {
		filed = false
		if f.RunID != "" {
			kind := f.Kind
			if kind == "" {
				kind = RunKindRunner
			}
			n := s.now()
			if _, err := tx.Exec(
				`INSERT OR IGNORE INTO pty_run (run_id, task_id, kind, host, started_at, filed_at)
				 VALUES (?, ?, ?, '', ?, '')`, f.RunID, f.TaskID, kind, ts(n)); err != nil {
				return err
			}
			res, err := tx.Exec(
				`UPDATE pty_run SET filed_at = ? WHERE run_id = ? AND task_id = ? AND filed_at = ''`,
				ts(n), f.RunID, f.TaskID)
			if err != nil {
				return err
			}
			if c, _ := res.RowsAffected(); c == 0 {
				return nil
			}
		}
		if f.Why != "" {
			if _, err := tx.Exec(`UPDATE task SET why = ?, last_activity_at = ? WHERE id = ?`,
				f.Why, ts(s.activityAt(f.TaskID)), f.TaskID); err != nil {
				return err
			}
		}
		if f.Payload != nil {
			e, err := s.appendEventOn(tx, f.TaskID, EventExited, f.Payload)
			if err != nil {
				return err
			}
			if err := s.ledgerOnSession(tx, f.TaskID, e); err != nil {
				return err
			}
		}
		filed = true
		return nil
	})
	return filed, err
}
