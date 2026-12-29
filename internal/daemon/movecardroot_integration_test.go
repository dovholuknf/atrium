//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/store"
)

// A room that keeps agent cards inside its card root takes a moved one: the carried branch lands in a home there, the
// launch is not refused, and the home is the successor's. An undo takes the home and its row away.
func TestAMovedBranchLandsInACardHomeTheLaunchTakes(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, root := homeRoom(t)
	scm := filepath.Join(t.TempDir(), "scm")
	if err := d.st.SetSetting(gitsync.SettingSCMRoot, scm); err != nil {
		t.Fatal(err)
	}
	if !d.st.CardRootRequiredOn() {
		t.Fatal("card_root_required is off, so this proves nothing")
	}
	clone := filepath.Join(scm, "github", "o", "r")
	if err := os.MkdirAll(filepath.Dir(clone), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(homeRepo(t), clone); err != nil {
		t.Fatal(err)
	}
	cullGit(t, clone, "remote", "add", "origin", "https://github.com/o/r.git")
	base := cullGit(t, clone, "rev-parse", "HEAD")
	carry := map[string]any{"repo": "github.com/o/r", "branch": "claude/hub2", "base": base}

	out := mvOK(t, d, "worktree", carry)
	cwd := asString(out["cwd"])
	if want := filepath.Join(root, "github", "o", "r", "hub2"); !sameFolder(cwd, want) || out["created"] != true {
		t.Fatalf("worktree %+v, want it at %s", out, want)
	}
	if got := cullGit(t, cwd, "symbolic-ref", "--short", "HEAD"); got != "claude/hub2" {
		t.Fatalf("branch %q", got)
	}
	mvOK(t, d, "unworktree", map[string]any{"cwd": cwd, "branch": "claude/hub2"})
	if row, _, _ := d.st.CardHomeByPath(cwd); row.State != store.CardHomeRemoved {
		t.Fatalf("the undone home's row is %+v", row)
	}
	if _, err := os.Stat(cwd); !os.IsNotExist(err) {
		t.Fatalf("the undone home is still at %s: %v", cwd, err)
	}

	cwd = asString(mvOK(t, d, "worktree", carry)["cwd"])
	nc, err := d.Launch(shared.LaunchRequest{Harness: slowHarness(t, d), Cwd: cwd, Title: "hub2", Host: "github.com",
		Org: "o", Repo: "r", Branch: "claude/hub2", Tags: []string{OriginAgentTag}, MovedFrom: "room-a~old"})
	if err != nil {
		t.Fatalf("the moved card's launch was refused: %v", err)
	}
	defer func() { _ = d.StopRunner(nc.ID) }()
	if row, ok := d.HomeOf(nc.ID); !ok || row.Path != cwd || row.Branch != "claude/hub2" || !sameFolder(row.Clone, clone) {
		t.Fatalf("the successor's home is %+v %v, want %s", row, ok, cwd)
	}
}
