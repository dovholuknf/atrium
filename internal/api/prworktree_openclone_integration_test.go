//go:build integration

package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/forge"
	"github.com/dovholuknf/atrium/internal/gitsync"
)

// An open that fails after cloning must remove the clone it made.
func TestReproFailedOpenLeavesItsClone(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git clones and a database")
	}
	t.Parallel()
	oh := newOpenHarness(t, &fakeForge{pr: forge.PR{HeadRef: "feat/x"}})
	clone := filepath.Join(t.TempDir(), "scm", "github.com", "o", "r")
	oh.srv.SCMClone = func(_ context.Context, url string) (gitsync.SCMResult, error) {
		mkDir(t, filepath.Dir(clone))
		git(t, filepath.Dir(clone), "clone", "-q", oh.up, clone)
		git(t, clone, "config", "atrium.clone", "made")
		return gitsync.SCMResult{Path: filepath.ToSlash(clone), State: "cloned"}, nil
	}
	oh.refuse = errors.New("the launch is refused")
	code, out := oh.open(t, openURL)
	if code == http.StatusCreated {
		t.Fatalf("the open succeeded: %v", out)
	}
	if exists(clone) {
		t.Fatalf("the open failed with %d, and the clone it made is still on disk", code)
	}
}
