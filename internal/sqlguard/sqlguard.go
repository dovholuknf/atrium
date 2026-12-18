// Package sqlguard is the "storage failure halts" rule, once, for every SQLite store in atrium.
//
// A Guard runs each database operation, retries contention, hands back what is an answer (no rows, a constraint, a
// deliberate refusal, a caller that gave up) and halts on anything else. Open does the pragmas and the integrity
// check. Each store keeps its own schema, migrations and the OnHalt it tells its daemon with.
package sqlguard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	retryAttempts = 12
	retryBase     = 2 * time.Millisecond
	// closeWait bounds Shut's wait for calls in flight. Each is bounded by busy_timeout, so this is never reached.
	closeWait = 10 * time.Second
)

// Guard is one store's halt state and its retry loop.
type Guard struct {
	// Halted and Closed are the sentinels the store answers with once halted or closed.
	Halted, Closed error
	// Notify is called once, from the goroutine that hit the failure.
	Notify func(cause error)
	// Tag prefixes the log line Shut writes.
	Tag string

	mu        sync.RWMutex
	haltCause error
	closed    atomic.Bool
	inflight  atomic.Int64
}

// IsHalted reports whether the guard has halted, and why.
func (g *Guard) IsHalted() (bool, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.haltCause != nil, g.haltCause
}

// Halt stops the guard once and tells Notify.
func (g *Guard) Halt(cause error) {
	g.mu.Lock()
	if g.haltCause != nil {
		g.mu.Unlock()
		return
	}
	g.haltCause = cause
	cb := g.Notify
	g.mu.Unlock()
	if cb != nil {
		cb(cause)
	}
}

// Shut marks the guard closed and lets the calls mid-operation finish, so db.Close finds every connection free.
func (g *Guard) Shut() {
	g.closed.Store(true)
	deadline := time.Now().Add(closeWait)
	for g.inflight.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if n := g.inflight.Load(); n != 0 {
		log.Printf("%s: close: %d call(s) still running after %v", g.Tag, n, closeWait)
	}
}

// Run runs one database operation, retrying contention and halting on anything else.
func (g *Guard) Run(op func() error) error {
	if g.closed.Load() {
		return g.Closed
	}
	if halted, cause := g.IsHalted(); halted {
		return fmt.Errorf("%w: %v", g.Halted, cause)
	}
	run := func() error {
		g.inflight.Add(1)
		defer g.inflight.Add(-1)
		if g.closed.Load() {
			return g.Closed
		}
		return op()
	}
	delay := retryBase
	var err error
	for attempt := 0; attempt < retryAttempts; attempt++ {
		err = run()
		if err == nil {
			return nil
		}
		if errors.Is(err, g.Closed) {
			return err
		}
		// Answers, not failures: a lookup that found nothing, a constraint the schema enforced, anything wrapped by
		// Refuse. Halting on one would turn a caller's mistake into an outage.
		if errors.Is(err, sql.ErrNoRows) || IsConstraint(err) || IsRefusal(err) {
			return err
		}
		// A caller that gave up is not a broken disk (f-001).
		if Abandoned(err) {
			return err
		}
		// Closed while this call was in flight. Late, not broken.
		if g.closed.Load() {
			return g.Closed
		}
		if !Transient(err) {
			g.Halt(err)
			return fmt.Errorf("%w: %v", g.Halted, err)
		}
		time.Sleep(delay)
		if delay < 500*time.Millisecond {
			delay *= 2
		}
	}
	// Contention that never cleared is no longer contention.
	g.Halt(fmt.Errorf("contention did not clear after %d attempts: %w", retryAttempts, err))
	return fmt.Errorf("%w: %v", g.Halted, err)
}

// refusal marks an error a store raised on purpose from inside Run, so it is an answer and not a halt.
type refusal struct{ error }

func (r refusal) Unwrap() error { return r.error }

// Refuse wraps a deliberate answer so Run hands it back instead of halting. Nil stays nil.
func Refuse(err error) error {
	if err == nil {
		return nil
	}
	return refusal{err}
}

// IsRefusal reports whether err was wrapped by Refuse.
func IsRefusal(err error) bool {
	var r refusal
	return errors.As(err, &r)
}

// Transient reports whether an error is mere contention, which clears in milliseconds.
func Transient(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() {
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED,
			sqlite3.SQLITE_BUSY_SNAPSHOT, sqlite3.SQLITE_LOCKED_SHAREDCACHE:
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "database table is locked")
}

// Abandoned reports whether an error is a caller's context ending: cancelled, past its deadline, or the interrupt
// the driver raises for either. The database said nothing about itself.
func Abandoned(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqlite3.SQLITE_INTERRUPT
}

// IsConstraint reports whether a failure is the schema refusing something the caller asked for. The driver does not
// always wrap, so the message is the fallback.
func IsConstraint(err error) bool {
	if err == nil {
		return false
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		// The extended codes all share the primary one in their low byte.
		if se.Code()&0xff == sqlite3.SQLITE_CONSTRAINT {
			return true
		}
	}
	return strings.Contains(strings.ToLower(err.Error()), "constraint failed")
}

// RaceLost is whether an open or a migration failed only because another opener of the same file got there first.
func RaceLost(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "already exists") || strings.Contains(m, "database is locked") ||
		strings.Contains(m, "database schema has changed")
}
