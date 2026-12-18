//go:build windows

package dictate

import (
	"os/exec"

	"golang.org/x/sys/windows"

	"github.com/dovholuknf/atrium/internal/base/winproc"
)

// procTree is a job made with KILL_ON_JOB_CLOSE, so the server and its GPU memory go when the room does, even on a
// crash. The handle is held for the server's life.
type procTree struct{ job windows.Handle }

func startTree(cmd *exec.Cmd) *procTree {
	job, err := winproc.NewJob(uint32(cmd.Process.Pid), nil)
	if err != nil {
		return nil
	}
	return &procTree{job: job}
}

func (t *procTree) kill() error { return windows.TerminateJobObject(t.job, 1) }

func (t *procTree) close() { _ = windows.CloseHandle(t.job) }
