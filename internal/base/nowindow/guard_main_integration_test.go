//go:build integration && windows

package nowindow_test

import (
	"os"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/testguard"
)

// External package: testguard reaches cardproc, which imports nowindow, so an in-package TestMain is a cycle.
// TestMain keeps the git every test here runs off the operator's own git config. See internal/testguard.
func TestMain(m *testing.M) {
	dir := testguard.Git("")
	code := m.Run()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}
