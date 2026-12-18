//go:build windows

// Package winproc holds the Windows process calls more than one package needs: a kill-on-close job, the console
// hosts under this process, and reads of another process's memory.
package winproc

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// NewJob makes a job object that ends its processes when the last handle closes, and puts pid in it. name may be nil.
func NewJob(pid uint32, name *uint16) (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, name)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// ConsoleHosts is every conhost.exe or OpenConsole.exe that is a child of this process.
func ConsoleHosts() map[uint32]bool {
	out := map[uint32]bool{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	me := uint32(os.Getpid())
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ParentProcessID != me {
			continue
		}
		name := strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))
		if name == "conhost.exe" || name == "openconsole.exe" {
			out[e.ProcessID] = true
		}
	}
	return out
}

// ReadMem reads size bytes at addr in another process, and is false on a nil address or a short read.
func ReadMem(h windows.Handle, addr uintptr, into unsafe.Pointer, size uintptr) bool {
	if addr == 0 {
		return false
	}
	var got uintptr
	return windows.ReadProcessMemory(h, addr, (*byte)(into), size, &got) == nil && got == size
}

// ReadUnicode reads a string out of another process. An empty string is ok, an unreadable one is not.
func ReadUnicode(h windows.Handle, s windows.NTUnicodeString) (string, bool) {
	if s.Length/2 == 0 {
		return "", true
	}
	buf := make([]uint16, s.Length/2)
	if !ReadMem(h, uintptr(unsafe.Pointer(s.Buffer)), unsafe.Pointer(&buf[0]), uintptr(len(buf))*2) {
		return "", false
	}
	return windows.UTF16ToString(buf), true
}
