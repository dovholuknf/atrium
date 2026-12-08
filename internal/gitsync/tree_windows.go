//go:build windows

package gitsync

import (
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/dovholuknf/atrium/internal/base/nowindow"
)

// procTree is a job object holding one git child and everything it starts.
//
// WHY A JOB. `git fetch` over http runs `git-remote-http`, which Windows does not end when
// its parent is killed. It kept the bare repository open after Stop, so the directory could
// not be removed, and a stopped runner still had a process talking to a room. Every process
// started inside a job belongs to it, and closing a job made with KILL_ON_JOB_CLOSE ends
// all of them.
//
// The child starts suspended and runs only once it is in the job, so nothing it starts can
// escape. Git for Windows' bin/bash.exe starts usr/bin/bash.exe at once and a merge test
// run left a test tree running after a cancel.
type procTree struct{ job windows.Handle }

// startTree puts a started command into a new job, then lets it run. A failure answers nil,
// and the caller falls back to killing the child alone, which is what happened before.
func startTree(cmd *exec.Cmd) *procTree {
	defer resume(uint32(cmd.Process.Pid))
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return nil
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false,
		uint32(cmd.Process.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return nil
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		windows.CloseHandle(job)
		return nil
	}
	return &procTree{job: job}
}

// kill ends every process in the tree.
func (t *procTree) kill() error { return windows.TerminateJobObject(t.job, 1) }

// close ends whatever is left and releases the job.
func (t *procTree) close() { windows.CloseHandle(t.job) }

// prepareTree starts the child without a console window. The hub and the rooms have no
// console, so without this every git child opens one on the operator's desktop. The job
// is made after Start, while the child is suspended.
func prepareTree(cmd *exec.Cmd) {
	nowindow.Hide(cmd)
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
}

// resume starts every thread of a process created suspended.
func resume(pid uint32) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	te := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snap, &te); err == nil; err = windows.Thread32Next(snap, &te) {
		if te.OwnerProcessID != pid {
			continue
		}
		if th, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID); err == nil {
			_, _ = windows.ResumeThread(th)
			windows.CloseHandle(th)
		}
	}
}
