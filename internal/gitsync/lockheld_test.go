package gitsync

import (
	"bytes"
	"context"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// g-013: jobs that each hold a repository's lock briefly, but one after another in Lock, kept a push polling TryLock
// out for its whole wait. A push waits in the queue with them.
func TestAPushGetsTheLockBetweenJobsThatQueueForIt(t *testing.T) {
	h := &Hub{}
	h.hk.lockWait = 5 * time.Second
	l := h.lock("store:github/o/r")
	var stop atomic.Bool
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				l.Lock()
				for t0 := time.Now(); time.Since(t0) < time.Millisecond; {
				}
				l.Unlock()
			}
		}()
	}
	start := time.Now()
	got := h.lockWithin(context.Background(), l)
	took := time.Since(start)
	if got {
		l.Unlock()
	}
	stop.Store(true)
	wg.Wait()
	if !got {
		t.Fatalf("the push was refused after %s while no job held the lock for more than a millisecond", took)
	}
}

func TestARefusedPushLogsWhoHeldTheLockAndForHowLong(t *testing.T) {
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	h := &Hub{}
	h.hk.lockWait = 50 * time.Millisecond
	l := h.lock("store:github/o/r")
	l.Lock()
	release := h.holding(l, "stash expiry")
	if h.lockWithin(context.Background(), l) {
		t.Fatal("took a lock that was held")
	}
	release()
	out := buf.String()
	if !strings.Contains(out, "held by stash expiry (store:github/o/r) for ") {
		t.Fatalf("the refusal did not name the holder: %q", out)
	}
	if !h.lockWithin(context.Background(), l) {
		t.Fatal("a lock given back after a refusal could not be taken")
	}
	if got := h.heldBy(l); !strings.Contains(got, "did not name") {
		t.Fatalf("a released lock still names a holder: %s", got)
	}
	l.Unlock()
}
