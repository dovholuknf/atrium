//go:build windows

package cli

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// shellNames are the shells a window-mode launch starts in its terminal window.
var shellNames = map[string]bool{"cmd": true, "powershell": true, "pwsh": true, "bash": true}

// Finding the runner this hook descends from, so liveness is a question for the operating system. One snapshot of every
// process, walked in memory.

// runnerPID walks up from this process's parent and returns the first ancestor that looks like a runner, or 0.
func runnerPID() int {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)

	type entry struct {
		name   string
		parent uint32
	}
	procs := map[uint32]entry{}

	var e windows.ProcessEntry32
	// Size has to be set before the first call or the API refuses it.
	e.Size = uint32(unsafe.Sizeof(e))
	if err := windows.Process32First(snap, &e); err != nil {
		return 0
	}
	for {
		procs[e.ProcessID] = entry{name: windows.UTF16ToString(e.ExeFile[:]), parent: e.ParentProcessID}
		if err := windows.Process32Next(snap, &e); err != nil {
			break
		}
	}

	// A launched card's window shell stands in when no runner is named, so terminate has a tree to kill.
	launched := os.Getenv("ATRIUM_TASK_ID") != ""
	shell := 0
	walk := uint32(windows.GetCurrentProcessId())
	for i := 0; i < maxHops && walk != 0; i++ {
		p, ok := procs[walk]
		if !ok {
			break
		}
		if i > 0 && runnerNames[baseName(p.name)] {
			// qwen and gemini relaunch themselves as a child node, and the card holds the outermost.
			for j := 0; j < maxHops; j++ {
				up, ok := procs[p.parent]
				if !ok || !runnerNames[baseName(up.name)] {
					break
				}
				walk, p = p.parent, up
			}
			return int(walk)
		}
		if i > 0 && shell == 0 && launched && shellNames[baseName(p.name)] {
			shell = int(walk)
		}
		walk = p.parent
	}
	return shell
}

// baseName strips the extension and lowercases, so claude.exe and claude both
// match the same entry.
func baseName(exe string) string {
	n := strings.ToLower(exe)
	if i := strings.LastIndex(n, "."); i > 0 {
		n = n[:i]
	}
	return n
}
