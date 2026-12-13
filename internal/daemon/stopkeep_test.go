package daemon

import (
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

func TestGateBoundLongerOnlyForLaunches(t *testing.T) {
	for _, why := range []string{"a launch in progress (task:a)", "a new-context cycle on c1"} {
		if got := gateBound(why); got != 90*time.Second {
			t.Fatalf("%s held for %s, want 90s", why, got)
		}
	}
	for _, why := range []string{"an injection into t1", "a paste into t1", "2 hook call(s) in flight"} {
		if got := gateBound(why); got != 20*time.Second {
			t.Fatalf("%s held for %s, want 20s", why, got)
		}
	}
}

func TestASweepDoesNotHoldLaunchKeysOnceAStopHasBegun(t *testing.T) {
	d := &Daemon{launching: small.NewKeyedMutex(), stop: newStopper()}
	d.stop.begin()
	if _, ok := d.holdCards([]*store.Task{{ID: "t1", ResumeID: "r1"}}, nil); ok {
		t.Fatal("the sweep took launch keys during a stop, which the stop gate would wait on")
	}
	if key := d.launching.HeldKey(); key != "" {
		t.Fatalf("a key is still held: %s", key)
	}
}
