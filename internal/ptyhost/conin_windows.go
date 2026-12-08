//go:build windows

package ptyhost

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const filePipeLocalInformation = 24

// filePipeLocalInfo is FILE_PIPE_LOCAL_INFORMATION.
type filePipeLocalInfo struct {
	NamedPipeType, NamedPipeConfiguration, MaximumInstances, CurrentInstances uint32
	InboundQuota, ReadDataAvailable, OutboundQuota, WriteQuotaAvailable       uint32
	NamedPipeState, NamedPipeEnd                                              uint32
}

// waitConInRead waits, up to a second, until conhost has read every byte already in the pipe, so the next write
// starts a read of its own.
func waitConInRead(f *os.File) {
	deadline := time.Now().Add(time.Second)
	for !conInDrained(f) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
}

// conInDrained says whether the write end holds nothing unread. A pipe that cannot be asked counts as drained. A
// pending read is taken off WriteQuotaAvailable, so conhost waiting on its 4096-byte read shows 0, not the full quota.
func conInDrained(f *os.File) bool {
	var i filePipeLocalInfo
	var iosb windows.IO_STATUS_BLOCK
	if err := windows.NtQueryInformationFile(windows.Handle(f.Fd()), &iosb, (*byte)(unsafe.Pointer(&i)),
		uint32(unsafe.Sizeof(i)), filePipeLocalInformation); err != nil {
		return true
	}
	return i.WriteQuotaAvailable == 0 || i.WriteQuotaAvailable >= i.OutboundQuota
}
