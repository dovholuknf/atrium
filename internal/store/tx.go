package store

import (
	"context"
	"database/sql"
)

// One change, one transaction. `guard` alone is not one: a method that runs three statements through it commits each on
// its own. The work ledger needs an exit, the item it ends and the notice it queues to commit together. See
// docs/runtime/work-ledger-design.md, "Transactions".

// querier is what a statement runs on: the database for a write that stands
// alone, or a Tx for one that is part of a change. `*sql.DB` satisfies it
// already, so a helper written against it serves both.
type querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// Tx is one `BEGIN IMMEDIATE` transaction on the store's only connection. Nothing inside one may call `s.db`: the
// transaction holds the only connection, so the call would wait forever.
type Tx struct {
	c   *sql.Conn
	ctx context.Context
	// after runs once the transaction has committed: cold sink fan-out, and
	// telling the daemon what the ledger did. Never on a rollback.
	after []func()
}

func (t *Tx) Exec(query string, args ...any) (sql.Result, error) {
	return t.c.ExecContext(t.ctx, query, args...)
}

func (t *Tx) Query(query string, args ...any) (*sql.Rows, error) {
	return t.c.QueryContext(t.ctx, query, args...)
}

func (t *Tx) QueryRow(query string, args ...any) *sql.Row {
	return t.c.QueryRowContext(t.ctx, query, args...)
}

// afterCommit queues work for once the change is durable.
func (t *Tx) afterCommit(fn func()) { t.after = append(t.after, fn) }

// inTx runs fn inside one immediate transaction, under guard.
//
// Contention rolls back and runs fn again from the start, so fn must not carry state from one attempt to the next. Any
// other error rolls back and halts the store. So a caller that decides not to write returns nil and reports why through
// its own variables.
func (s *Store) inTx(fn func(tx *Tx) error) error {
	var after []func()
	err := s.guard(func() error {
		after = nil
		ctx := context.Background()
		c, err := s.db.Conn(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		if _, err := c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			return err
		}
		tx := &Tx{c: c, ctx: ctx}
		if err := fn(tx); err != nil {
			_, _ = c.ExecContext(ctx, "ROLLBACK")
			return err
		}
		if _, err := c.ExecContext(ctx, "COMMIT"); err != nil {
			_, _ = c.ExecContext(ctx, "ROLLBACK")
			return err
		}
		after = tx.after
		return nil
	})
	if err != nil {
		return err
	}
	for _, fn := range after {
		fn()
	}
	return nil
}
