//go:build !linux && !darwin && !windows

package procstart

import (
	"errors"
	"time"
)

// Of is not known on this system.
func Of(pid int) (time.Time, error) {
	return time.Time{}, errors.New("process start time is not read on this system")
}
