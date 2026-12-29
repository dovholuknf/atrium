package store

import (
	"database/sql"
	"errors"
	"time"
)

// The two answers a human gives a card's html page.
const (
	VerdictApprove = "approve"
	VerdictChanges = "changes"
)

// PageVerdict is the human's last answer to one html file of a card.
type PageVerdict struct {
	Path    string    `json:"path"`
	Verdict string    `json:"verdict"`
	Note    string    `json:"note,omitempty"`
	At      time.Time `json:"at"`
}

// SetVerdict records an answer to a card's file, replacing the one before it.
func (s *Store) SetVerdict(taskID, path, verdict, note string) (*PageVerdict, error) {
	v := &PageVerdict{Path: path, Verdict: verdict, Note: note, At: s.now()}
	err := s.guard(func() error {
		_, err := s.db.Exec(
			`INSERT INTO page_verdict (task_id, path, verdict, note, at) VALUES (?,?,?,?,?)
			 ON CONFLICT(task_id, path) DO UPDATE SET verdict = excluded.verdict, note = excluded.note, at = excluded.at`,
			taskID, path, verdict, note, ts(v.At))
		return err
	})
	if err != nil {
		return nil, err
	}
	return v, nil
}

// Verdict is the answer a card's file has, or nil.
func (s *Store) Verdict(taskID, path string) (*PageVerdict, error) {
	return s.oneVerdict(`WHERE task_id = ? AND path = ?`, taskID, path)
}

// LatestVerdict is the newest answer to any of a card's files, or nil.
func (s *Store) LatestVerdict(taskID string) (*PageVerdict, error) {
	return s.oneVerdict(`WHERE task_id = ? ORDER BY at DESC LIMIT 1`, taskID)
}

func (s *Store) oneVerdict(where string, args ...any) (*PageVerdict, error) {
	var out *PageVerdict
	err := s.guard(func() error {
		_, v, err := scanVerdict(s.db.QueryRow(`SELECT task_id, path, verdict, note, at FROM page_verdict `+where, args...))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		out = v
		return err
	})
	return out, err
}

// LatestVerdicts is LatestVerdict for every card, for the board's list.
func (s *Store) LatestVerdicts() (map[string]*PageVerdict, error) {
	out := map[string]*PageVerdict{}
	err := s.guard(func() error {
		rows, err := s.db.Query(`SELECT task_id, path, verdict, note, at FROM page_verdict ORDER BY at`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			id, v, err := scanVerdict(rows)
			if err != nil {
				return err
			}
			out[id] = v
		}
		return rows.Err()
	})
	return out, err
}

func scanVerdict(sc interface{ Scan(...any) error }) (string, *PageVerdict, error) {
	var id, at string
	v := &PageVerdict{}
	err := sc.Scan(&id, &v.Path, &v.Verdict, &v.Note, &at)
	if err == nil {
		v.At, err = parseTS(at)
	}
	return id, v, err
}
