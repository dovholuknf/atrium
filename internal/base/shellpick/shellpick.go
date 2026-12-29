// Package shellpick answers one question: which shell should atrium open for a person to type in. The daemon's card
// shell and the store's `shell` harness row share it, so they agree.
//
// It is not for running a script: script_windows.go uses `cmd /c`, because PowerShell re-parses its arguments.
package shellpick

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// The order on Windows: `pwsh` is PowerShell 7, a separate install. `powershell` is 5.1 and always present, so it comes
// before `cmd`.
var windowsOrder = []struct {
	cmd  string
	args []string
}{
	// `-NoLogo` because a banner is a screen of text in a pane opened to type
	// one command in.
	{"pwsh.exe", []string{"-NoLogo"}},
	{"powershell.exe", []string{"-NoLogo"}},
}

// Picker resolves the shell once, because that scans every directory on PATH while a person waits. A shell installed
// later is found after a restart. A test builds its own with a `look` of its own.
type Picker struct {
	look func(string) (string, error)
	once sync.Once
	cmd  string
	args []string
}

// std is the one the daemon asks, which looks at the machine.
var std = &Picker{look: exec.LookPath}

// Pick is the shell to open, and the arguments to open it with.
func Pick() (string, []string) { return std.Pick() }

// Pick is the shell this picker resolved, and the arguments to open it with.
func (p *Picker) Pick() (string, []string) {
	p.once.Do(p.resolve)
	return p.cmd, append([]string(nil), p.args...)
}

// Chosen is what Pick decided, for a line in the log at startup. Somebody
// whose board opened the wrong shell needs to know what was found before they
// can say what to use instead.
func Chosen() string {
	cmd, args := Pick()
	if len(args) == 0 {
		return cmd
	}
	return cmd + " " + strings.Join(args, " ")
}

func (p *Picker) resolve() {
	if runtime.GOOS != "windows" {
		if v := strings.TrimSpace(os.Getenv("SHELL")); v != "" {
			p.cmd = v
			return
		}
		p.cmd = "/bin/sh"
		return
	}
	for _, c := range windowsOrder {
		if _, err := p.look(c.cmd); err == nil {
			p.cmd, p.args = c.cmd, c.args
			return
		}
	}
	// The floor. `COMSPEC` before the literal, because a machine that has
	// moved its command shell has said so there.
	if v := strings.TrimSpace(os.Getenv("COMSPEC")); v != "" {
		p.cmd = v
		return
	}
	p.cmd = "cmd.exe"
}
