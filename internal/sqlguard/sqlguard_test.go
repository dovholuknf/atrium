package sqlguard

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "modernc.org/sqlite"
)

var (
	errHalted = errors.New("halted")
	errClosed = errors.New("closed")
)

func newGuard() *Guard { return &Guard{Halted: errHalted, Closed: errClosed, Tag: "test"} }

func TestRunHaltsOnAnythingItCannotNameAnAnswer(t *testing.T) {
	g := newGuard()
	var told error
	g.Notify = func(c error) { told = c }
	boom := errors.New("disk gone")
	if err := g.Run(func() error { return boom }); !errors.Is(err, errHalted) {
		t.Fatalf("answered %v, want halted", err)
	}
	if told != boom {
		t.Fatalf("told %v", told)
	}
	if err := g.Run(func() error { return nil }); !errors.Is(err, errHalted) {
		t.Fatalf("a halted guard ran work: %v", err)
	}
}

func TestRunHandsBackAnswers(t *testing.T) {
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for name, e := range map[string]error{
		"no rows":    sql.ErrNoRows,
		"constraint": errors.New("UNIQUE constraint failed: room.name"),
		"refusal":    Refuse(errors.New("no")),
		"cancelled":  gone.Err(),
		"deadline":   context.DeadlineExceeded,
	} {
		g := newGuard()
		if err := g.Run(func() error { return e }); !errors.Is(err, e) {
			t.Errorf("%s: answered %v", name, err)
		}
		if halted, _ := g.IsHalted(); halted {
			t.Errorf("%s: halted", name)
		}
	}
}

func TestRunRefusesAfterShut(t *testing.T) {
	g := newGuard()
	g.Shut()
	if err := g.Run(func() error { return nil }); !errors.Is(err, errClosed) {
		t.Fatalf("answered %v", err)
	}
}

func TestRefuseKeepsNil(t *testing.T) {
	if Refuse(nil) != nil {
		t.Fatal("nil became an error")
	}
}
