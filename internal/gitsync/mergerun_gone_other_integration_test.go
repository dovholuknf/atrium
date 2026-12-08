//go:build integration && git && !windows

package gitsync

import (
	"syscall"
	"time"
)

func pidGone(pid int, within time.Duration) bool {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(within)
	for {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
		select {
		case <-tick.C:
		case <-deadline:
			return false
		}
	}
}
