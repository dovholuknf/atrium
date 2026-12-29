package store

import (
	"strings"
	"time"
)

// An agent saying it finished, and what it did. See `atrium finish`.

// MaxRecap bounds what a session may write about itself: a few sentences, not a transcript.
const MaxRecap = 2000

// SetRecap records what a session says it did. A long one is truncated and not refused, because a refusal makes an
// agent retry. Empty clears the recap.
func (s *Store) SetRecap(id, recap string) error {
	// On a rune boundary, so truncating never produces invalid UTF-8 in a
	// field the board renders.
	recap, at := s.boundRecap(recap)
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET recap = ?, recap_at = ? WHERE id = ?`,
			recap, at, id)
		return err
	})
}

// Recapped reports whether this card left an account of itself.
func (t *Task) Recapped() bool { return strings.TrimSpace(t.Recap) != "" }

// FinishedAt is when the work on this card was declared over, or nil.
func (t *Task) FinishedAt() *time.Time { return t.RecapAt }

// SetSkippedFiled keeps the backlog item the board filed for a done's skipped note.
func (s *Store) SetSkippedFiled(id, item string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET skipped_filed = ? WHERE id = ?`, item, id)
		return err
	})
}
