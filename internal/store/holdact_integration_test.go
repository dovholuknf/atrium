//go:build integration

package store

import (
	"testing"
	"time"
)

// A status change in a transaction stamps its activity time while HoldActivity reads cards. The transaction holds the
// store's only connection, so HoldActivity must not hold the hold lock while it waits for that connection, or the
// stamp waits on the lock and neither side ever finishes.
func TestHoldActivityDoesNotDeadlockAStampInsideATransaction(t *testing.T) {
	t.Parallel()
	s, err := Open(t.TempDir() + "/atrium.db")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	task := parkCardFor(t, s)

	const deadline = 5 * time.Second
	held := make(chan error, 1)
	err = s.inTx(func(tx *Tx) error {
		go func() { held <- s.HoldActivity([]string{task.ID}) }()
		time.Sleep(100 * time.Millisecond) // wait: nothing marks HoldActivity reaching its card read; the stamp must follow it
		stamped := make(chan struct{})
		go func() {
			s.activityAt(task.ID)
			close(stamped)
		}()
		select {
		case <-stamped:
		case <-time.After(deadline):
			t.Errorf("activityAt waited %s on the hold lock while HoldActivity waited on the transaction's connection", deadline)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-held:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(deadline):
		t.Fatalf("HoldActivity did not finish within %s after the transaction ended", deadline)
	}
}
