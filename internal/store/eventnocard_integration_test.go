//go:build integration

package store

import (
	"database/sql"
	"errors"
	"testing"
)

// An event on a card that is not there is refused, never a halt.
func TestAnEventOnNoCardDoesNotHalt(t *testing.T) {
	t.Parallel()
	s := open(t)
	for _, id := range []string{"", "01a0dead-0000-7000-8000-000000000000"} {
		err := s.AppendEvent(id, EventNotified, map[string]any{"by": "test"})
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("an event on card %q answered %v, want no rows", id, err)
		}
	}
	if halted, cause := s.Halted(); halted {
		t.Fatalf("the store halted: %v", cause)
	}
}
