package cli

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/rolebin"
	"github.com/dovholuknf/atrium/internal/base/testguard"
)

// TestMain keeps every test here off a live atrium: no ATRIUM_* pointer from the
// shell this ran in reaches a test. See internal/testguard.
func TestMain(m *testing.M) {
	dir := testguard.Scrub()
	rolebin.Executable = builtAtrium
	before := testguard.Children()
	code := m.Run()
	if left := testguard.Leftovers(before, 10*time.Second); left != "" {
		fmt.Fprintf(os.Stderr, "FAIL: processes the tests started outlived them, now stopped: %s\n", left)
		code = 1
	}
	code = testguard.Result(dir, code)
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}

func builtAtrium() (string, error) { return testguard.BuiltAtrium() }
