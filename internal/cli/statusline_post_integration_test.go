//go:build integration

package cli

import (
	"os"
	"testing"
)

func TestStartPostStartsAChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPost(exe, []string{"-test.run=^$"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = p.Wait()
}
