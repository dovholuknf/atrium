//go:build windows

package cli

import (
	"os/exec"
	"syscall"
)

// DETACHED_PROCESS gives the child no console, or it would die with this one's. CREATE_NEW_PROCESS_GROUP keeps this
// group's ctrl-c from reaching it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x00000008, // DETACHED_PROCESS
	}
}
