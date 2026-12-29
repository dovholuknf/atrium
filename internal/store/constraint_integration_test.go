//go:build integration

package store

import (
	"testing"
)

// A constraint never halts the room: a foreign key failure on any table is the caller's error.
func TestAConstraintNeverHalts(t *testing.T) {
	t.Parallel()
	s := open(t)
	err := s.guard(func() error {
		_, err := s.db.Exec(`INSERT INTO event (id, task_id, at, kind, payload) VALUES ('x', 'no-such-card', '2026-09-30T00:00:00.000Z', 'notified', '{}')`)
		return err
	})
	if err == nil || !constraint(err) {
		t.Fatalf("a foreign key failure answered %v, want the constraint error", err)
	}
	if halted, cause := s.Halted(); halted {
		t.Fatalf("a constraint halted the store: %v", cause)
	}
}
