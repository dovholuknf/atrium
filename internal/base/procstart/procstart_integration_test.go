//go:build integration

package procstart

import (
	"os"
	"testing"
	"time"
)

func TestOwnStartIsRecentAndNotInTheFuture(t *testing.T) {
	at, err := Of(os.Getpid())
	if err != nil {
		t.Skipf("not read here: %v", err)
	}
	if now := time.Now(); at.After(now.Add(time.Second)) || now.Sub(at) > time.Hour {
		t.Fatalf("started %v, now %v", at, now)
	}
}
