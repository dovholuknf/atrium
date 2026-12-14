//go:build darwin

package procstart

import (
	"time"

	"golang.org/x/sys/unix"
)

// Of is when pid started, from the kernel's process table.
func Of(pid int) (time.Time, error) {
	ki, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return time.Time{}, err
	}
	t := ki.Proc.P_starttime
	return time.Unix(int64(t.Sec), int64(t.Usec)*1000), nil
}
