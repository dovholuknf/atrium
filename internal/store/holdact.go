package store

import (
	"sync"
	"time"
)

// holdActivityFor is how long a hold stands if no real work releases it first.
const holdActivityFor = 5 * time.Minute

type actHold struct {
	at    time.Time
	until time.Time
}

type actHolds struct {
	mu sync.Mutex
	by map[string]actHold
	// released counts the releases so far, so a hold that read its cards across one can tell.
	released uint64
}

// holdReadTries bounds how often HoldActivity re-reads after a release lands in the middle of its read.
const holdReadTries = 3

// HoldActivity pins each card's last_activity_at at its current value against the writes a runner restart makes (the
// exit, the relaunch, the session start). A prompt or a tool call releases it, and a resumed runner's own startup events do not.
//
// The cards are read before holds.mu is taken. A read needs the store's only connection, and a transaction that holds
// it may be waiting on holds.mu in activityAt, so the lock is never held across a database call. A release that lands
// during the read would be undone by the write, so the read repeats; after holdReadTries the hold is written anyway,
// and it ends at its own deadline.
func (s *Store) HoldActivity(ids []string) error {
	return s.guard(func() error {
		var at map[string]time.Time
		for try := 0; ; try++ {
			s.holds.mu.Lock()
			seen := s.holds.released
			s.holds.mu.Unlock()
			at = make(map[string]time.Time, len(ids))
			for _, id := range ids {
				t, err := s.getBy(`id = ?`, id)
				if err != nil {
					continue
				}
				at[id] = t.LastActivityAt
			}
			s.holds.mu.Lock()
			if s.holds.released == seen || try+1 >= holdReadTries {
				if s.holds.by == nil {
					s.holds.by = map[string]actHold{}
				}
				until := s.now().Add(holdActivityFor)
				for id, t := range at {
					s.holds.by[id] = actHold{at: t, until: until}
				}
				s.holds.mu.Unlock()
				return nil
			}
			s.holds.mu.Unlock()
		}
	})
}

// activityAt is the value a write stamps into last_activity_at: now, or the held value while a hold stands.
func (s *Store) activityAt(id string) time.Time {
	s.holds.mu.Lock()
	defer s.holds.mu.Unlock()
	h, ok := s.holds.by[id]
	if ok && s.now().Before(h.until) {
		return h.at
	}
	delete(s.holds.by, id)
	return s.now()
}

// ReleaseActivity ends a card's hold, for real work: a prompt or a tool call.
func (s *Store) ReleaseActivity(id string) {
	s.holds.mu.Lock()
	defer s.holds.mu.Unlock()
	delete(s.holds.by, id)
	s.holds.released++
}
