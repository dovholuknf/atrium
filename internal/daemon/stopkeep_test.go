package daemon

import (
	"testing"
	"time"
)

func TestGateGiveUpIsShort(t *testing.T) {
	if defaultGateGiveUp > 30*time.Second {
		t.Fatalf("a launch that never finishes holds a restart for %s", defaultGateGiveUp)
	}
}
