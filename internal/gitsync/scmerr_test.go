package gitsync

import (
	"strings"
	"testing"
)

func TestNoSCMRootNamesARealCommand(t *testing.T) {
	if !strings.Contains(ErrNoSCMRoot.Error(), "atrium room set scm_root") {
		t.Fatalf("%q", ErrNoSCMRoot)
	}
	if strings.Contains(ErrNoSCMRoot.Error(), "~/git") || !strings.Contains(ErrNoSCMRoot.Error(), "projects folder") {
		t.Fatalf("%q points at ~/git or not at the board's setting", ErrNoSCMRoot)
	}
}
