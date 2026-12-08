//go:build integration && git && windows

package gitsync

import (
	"time"

	"golang.org/x/sys/windows"
)

func pidGone(pid int, within time.Duration) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, uint32(within.Milliseconds()))
	return ev == windows.WAIT_OBJECT_0
}
