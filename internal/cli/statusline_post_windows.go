//go:build windows

package cli

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// startPost never goes through WMI: a post does not need to outlive a job kill, so a refused breakaway starts it inside.
func startPost(exe string, args []string) (*os.Process, error) {
	const (
		detachedProcess  = 0x00000008
		breakawayFromJob = 0x01000000
	)
	base := uint32(syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess)
	start := func(flags uint32) (*os.Process, error) {
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return cmd.Process, nil
	}
	p, err := start(base | breakawayFromJob)
	if err != nil && errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return start(base)
	}
	return p, err
}
