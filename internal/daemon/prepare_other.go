//go:build !windows

package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/oslog"
	"github.com/dovholuknf/atrium/internal/small"
)

// See prepare_windows.go for what this is for. The mechanism is the same and
// only the shell differs.

const prepareTimeout = 20 * time.Second

// captureEnv runs prepare in a shell and returns the environment afterwards.
//
// An interactive login shell, because the function being run is usually
// defined in a profile that a non-interactive shell never reads.
func captureEnv(prepare, cwd string) (map[string]string, error) {
	if strings.TrimSpace(prepare) == "" {
		return nil, nil
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}

	ctx, cancel := context.WithTimeout(context.Background(), prepareTimeout)
	defer cancel()

	// `set -e` so a prepare command that fails stops here rather than letting
	// the env dump succeed and the runner start without what it needed.
	//
	// `env -0` so a value containing a newline does not read as two variables.
	//
	// The dump is fenced because the profile and the command may both print.
	// See fenced. No newline after either fence: the first variable starts
	// right after the opening one, and the closing one follows the last NUL.
	nonce := envNonce()
	fence := "printf '%s%s%s' '" + envFencePrefix + "' '" + nonce + "' '" + envFenceSuffix + "'"
	script := "set -e\n" + prepare + "\n" + fence + "\nenv -0\n" + fence
	cmd := exec.CommandContext(ctx, shell, "-lc", script)
	cmd.Dir = cwd
	out, err := oslog.Output(cmd, "prepare", false)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("the prepare command did not finish in %s", prepareTimeout)
		}
		var ee *exec.ExitError
		if ok := asExitError(err, &ee); ok && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("the prepare command failed: %s",
				small.FirstLine(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("the prepare command failed: %w", err)
	}

	dump, err := fenced(out, nonce)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for _, entry := range strings.Split(string(dump), "\x00") {
		if k, v, ok := strings.Cut(entry, "="); ok && k != "" {
			env[k] = v
		}
	}
	return env, nil
}
