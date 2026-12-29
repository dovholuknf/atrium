//go:build integration

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dovholuknf/atrium/internal/sqlguard"
)

// A caller that gave up, a constraint the driver reported only by message and a deliberate refusal are answers. The
// hub's guard has always handed them back, and the room's halted on all three.
func TestAnswersAreNotAHalt(t *testing.T) {
	t.Parallel()
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	refused := errors.New("not allowed")
	for name, c := range map[string]struct {
		op   func(s *Store) error
		want func(error) bool
	}{
		"a cancelled caller": {
			func(s *Store) error { _, err := s.db.ExecContext(gone, "SELECT 1"); return err },
			func(err error) bool { return errors.Is(err, context.Canceled) },
		},
		"a constraint known only by its message": {
			func(*Store) error { return errors.New("CHECK constraint failed: state") },
			func(err error) bool { return err != nil },
		},
		"a refusal": {
			func(*Store) error { return sqlguard.Refuse(refused) },
			func(err error) bool { return errors.Is(err, refused) },
		},
	} {
		s := open(t)
		var told error
		s.OnHalt = func(cause error) { told = cause }
		err := s.guard(func() error { return c.op(s) })
		if !c.want(err) {
			t.Errorf("%s: answered %v", name, err)
		}
		if halted, cause := s.Halted(); halted || told != nil {
			t.Errorf("%s: halted the store: %v", name, cause)
		}
	}
}

// A file that is not a database is refused at open, as the hub does, and not found at the first query.
func TestOpenRefusesAFileThatIsNotADatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "room.db")
	if err := os.WriteFile(path, []byte("this is not sqlite, it is a long line of rubbish to fill a page"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(path); err == nil {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		t.Fatal("a file of rubbish opened as the room's store")
	}
}
