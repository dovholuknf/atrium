//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

// A new session, so the child gets no SIGHUP when this process's terminal goes away.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
