package oslog

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Started logs one line as a child process starts: its exe, its op, its pid and who started it. It answers the time
// Exited measures from. Only a process that ran Setup logs it, so a hook or a CLI command prints nothing.
func Started(cmd *exec.Cmd, by string) time.Time {
	procLine("[proc] start exe=%s op=%q pid=%d by=%s", exeName(cmd), procOp(cmd), procPid(cmd), by)
	return time.Now()
}

// Exited logs one line as a child process ends: its exit code and how many ms it ran.
func Exited(cmd *exec.Cmd, by string, since time.Time) {
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	procLine("[proc] exit exe=%s op=%q pid=%d code=%d ms=%d by=%s", exeName(cmd), procOp(cmd), procPid(cmd), code,
		time.Since(since).Milliseconds(), by)
}

// Run is cmd.Run with a Started and an Exited line.
func Run(cmd *exec.Cmd, by string) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	t := Started(cmd, by)
	err := cmd.Wait()
	Exited(cmd, by, t)
	return err
}

// Output is cmd.Output, or cmd.CombinedOutput when combined, with a Started and an Exited line.
func Output(cmd *exec.Cmd, by string, combined bool) ([]byte, error) {
	if cmd.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	own := false
	switch {
	case combined:
		cmd.Stderr = &out
	case cmd.Stderr == nil:
		cmd.Stderr, own = &stderr, true
	}
	err := Run(cmd, by)
	var ee *exec.ExitError
	if own && errors.As(err, &ee) {
		ee.Stderr = stderr.Bytes()
	}
	return out.Bytes(), err
}

func procLine(format string, args ...any) {
	if o := cur.Load(); o != nil {
		o.emit(time.Now(), slog.LevelInfo, fmt.Sprintf(format, args...), false)
	}
}

func exeName(cmd *exec.Cmd) string {
	return strings.TrimSuffix(filepath.Base(cmd.Path), ".exe")
}

// procOp is the first argument that is not a flag, after git's -c and -C values: git's subcommand, or what another
// exe was asked to run. Nothing after it, which can hold a URL or a secret.
func procOp(cmd *exec.Cmd) string {
	args := cmd.Args
	if len(args) > 0 {
		args = args[1:]
	}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c" || a == "-C":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return filepath.Base(a)
		}
	}
	return ""
}

func procPid(cmd *exec.Cmd) int {
	if cmd.Process == nil {
		return 0
	}
	return cmd.Process.Pid
}
