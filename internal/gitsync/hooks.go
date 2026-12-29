package gitsync

import (
	"context"
	"sync"
	"time"
)

// hubHooks are the seams a test sets on one Hub. A zero value is production: nothing is hooked and the limits take
// their defaults. They are fields and not package variables, so a test's setting cannot reach another test's hub.
type hubHooks struct {
	// maxPush is the most a push may carry, defaultMaxPush when zero. The same figure is receive.maxInputSize.
	maxPush int64
	// ownerAskTotal is how long one push may spend asking owners' rooms, defaultOwnerAskTotal when zero.
	ownerAskTotal time.Duration
	// lockWait is how long a push waits for a repository's lock, defaultLockWait when zero.
	lockWait time.Duration
	// readBound is how long one read of the store may take, readBound when zero.
	readBound time.Duration
	// forgeWait bounds the route's forge refresh, forgeRefreshWait when zero.
	forgeWait time.Duration
	// inStoreWideLock, when set, runs inside the store-wide lock after the case check. Tests widen the window with it.
	inStoreWideLock func()
	// inNameCheck, when set, runs before each `git check-ref-format`. Tests use it to see whether the repository's
	// lock is held at that moment.
	inNameCheck func()
	// onContains is told of each repository whose branches are searched, which is only one that has the object.
	onContains func(dir string)
	// inSweep, when set, runs as a branch sweep starts.
	inSweep func()
	// config is further git config for a push, after the hub's own.
	config [][2]string
}

const (
	defaultMaxPush       int64 = 500 << 20
	defaultOwnerAskTotal       = 10 * time.Second
	defaultLockWait            = 30 * time.Second
)

func (h *Hub) pushLimit() int64 {
	if h.hk.maxPush > 0 {
		return h.hk.maxPush
	}
	return defaultMaxPush
}

func (s *Store) readWithin() time.Duration {
	if s.h.hk.readBound > 0 {
		return s.h.hk.readBound
	}
	return readBound
}

func (s *Store) forgeRefreshWithin() time.Duration {
	if s.h.hk.forgeWait > 0 {
		return s.h.hk.forgeWait
	}
	return forgeRefreshWait
}

func (h *Hub) ownerAskLimit() time.Duration {
	if h.hk.ownerAskTotal > 0 {
		return h.hk.ownerAskTotal
	}
	return defaultOwnerAskTotal
}

// lockWithin takes l, giving up when ctx ends or the push's wait is out, so a pass that holds a repository for long
// is answered with a refusal and never a request that hangs. It waits in l's queue: a poll of TryLock loses every
// time to jobs that block in Lock, since an Unlock hands a starving mutex straight to the next of them (g-013).
func (h *Hub) lockWithin(ctx context.Context, l *sync.Mutex) bool {
	if l.TryLock() {
		return true
	}
	wait := defaultLockWait
	if h.hk.lockWait > 0 {
		wait = h.hk.lockWait
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	start := time.Now()
	got := make(chan struct{})
	go func() {
		l.Lock()
		close(got)
	}()
	select {
	case <-got:
		return true
	case <-ctx.Done():
	case <-deadline.C:
		h.logBusy(l, time.Since(start))
	}
	go func() {
		<-got
		l.Unlock()
	}()
	return false
}
