package shellpick

import (
	"errors"
	"os/exec"
	"runtime"
	"testing"
)

// found builds a stand-in for `exec.LookPath` that knows about exactly these
// commands. The real one answers about the machine running the test, which
// would make this a test of the build agent.
func found(names ...string) func(string) (string, error) {
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	return func(name string) (string, error) {
		if have[name] {
			return `C:\fake\` + name, nil
		}
		return "", errors.New("not found")
	}
}

func pickWith(t *testing.T, look func(string) (string, error)) (*Picker, string, []string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("the order under test is the Windows one")
	}
	p := &Picker{look: look}
	cmd, args := p.Pick()
	return p, cmd, args
}

func TestPowerShell7IsPreferredWhenItIsThere(t *testing.T) {
	_, cmd, args := pickWith(t, found("pwsh.exe", "powershell.exe"))
	if cmd != "pwsh.exe" {
		t.Fatalf("opened %q with both installed", cmd)
	}
	if len(args) == 0 || args[0] != "-NoLogo" {
		t.Fatalf("no -NoLogo, so a pane opens onto a banner: %v", args)
	}
}

// `pwsh` is a separate install. Without it the answer is 5.1, not cmd.
func TestWindowsPowerShellIsUsedWhenSevenIsMissing(t *testing.T) {
	_, cmd, _ := pickWith(t, found("powershell.exe"))
	if cmd != "powershell.exe" {
		t.Fatalf("skipped 5.1 and opened %q", cmd)
	}
}

// The floor, and it has to exist or a shell that cannot start is reported with
// nothing to report.
func TestTheCommandShellIsTheFloor(t *testing.T) {
	t.Setenv("COMSPEC", `C:\Windows\System32\cmd.exe`)
	_, cmd, _ := pickWith(t, found())
	if cmd != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("with no PowerShell at all it chose %q", cmd)
	}
}

// A shell that is not installed is not chosen, even on Windows.
func TestAPwshThatIsNotInstalledIsNotChosen(t *testing.T) {
	_, cmd, _ := pickWith(t, found("powershell.exe"))
	if cmd == "pwsh.exe" {
		t.Fatal("chose a shell that is not on this machine")
	}
}

// Resolved once, because it is a scan of every directory on PATH and it sits
// on the path a person is waiting on.
func TestTheAnswerIsResolvedOnce(t *testing.T) {
	calls := 0
	counting := func(name string) (string, error) {
		calls++
		return exec.LookPath(name)
	}
	p, _, _ := pickWith(t, counting)
	first := calls
	p.Pick()
	p.Pick()
	if calls != first {
		t.Fatalf("looked at PATH again on later calls: %d then %d", first, calls)
	}
}

// The arguments are copied out, so a caller that appends to what it was given
// cannot reach into the cached answer and change what everybody else gets.
func TestTheCallerCannotEditTheCachedAnswer(t *testing.T) {
	p, _, args := pickWith(t, found("pwsh.exe"))
	if len(args) == 0 {
		t.Skip("nothing to scribble on")
	}
	args[0] = "-Command"
	_, again := p.Pick()
	if again[0] != "-NoLogo" {
		t.Fatalf("a caller changed the shared answer to %v", again)
	}
}
