package store

import (
	"strings"

	"github.com/dovholuknf/atrium/internal/base/text"
)

// A note is a scratch pad per card, for the operator. Unlike a queued message, it is sent only when they say so. It
// accumulates while they type and empties when they send.

// MaxNote bounds a card's scratch pad.
const MaxNote = 8000

// SetNote replaces a card's note. Empty clears it.
func (s *Store) SetNote(id, note string) error {
	note = strings.TrimSpace(note)
	if len(note) > MaxNote {
		note = strings.TrimSpace(text.CutBytes(note, MaxNote))
	}
	return s.guard(func() error {
		// last_activity_at is deliberately NOT touched, for the same reason
		// tagging does not touch it: writing a note is you thinking, not the
		// session doing anything, and bumping it would move a silent card to
		// the top of an activity-sorted list.
		_, err := s.db.Exec(`UPDATE task SET note = ? WHERE id = ?`, note, id)
		return err
	})
}

// HasNote reports whether there is anything written down on this card.
func (t *Task) HasNote() bool { return strings.TrimSpace(t.Note) != "" }
