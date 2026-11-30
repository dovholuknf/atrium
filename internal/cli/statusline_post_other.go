//go:build !windows

package cli

import (
	"os"

	basedetach "github.com/dovholuknf/atrium/internal/base/detach"
)

func startPost(exe string, args []string) (*os.Process, error) {
	return basedetach.Start(exe, args, "")
}
