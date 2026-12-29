//go:build integration

package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dovholuknf/atrium/internal/daemon/publish"
	"github.com/dovholuknf/atrium/internal/store"
)

// bug: the text is cut in the middle of a character (owed.go:147)
func TestReproFirstWordsCutsOnRunes(t *testing.T) {
	got := firstWords("a" + strings.Repeat("é", 150))
	if !utf8.ValidString(got) {
		t.Fatalf("firstWords made invalid UTF-8: %q", got[len(got)-4:])
	}
}

// bug: the sign-in redirect check can be passed with a tab (publish/auth_flow.go:204)
func TestReproBackToRefusesControlBytes(t *testing.T) {
	for _, back := range []string{"/\t/evil.example", "/\n/evil.example", "/\r/evil.example"} {
		if got := publish.BackTo(back); got != "/" {
			t.Fatalf("BackTo(%q) = %q, wanted /", back, got)
		}
	}
}

// bug: atrium_need hides a refusal (need.go:99)
func TestReproNeedTellsAChatToolRefusal(t *testing.T) {
	d := testDaemon(t)
	w := peerCard(t, d, "worker")
	if err := d.st.SetTags(w.ID, []string{LeanTag, SuperleanTag}); err != nil {
		t.Fatal(err)
	}
	_, out := postNeed(t, d, w.ID, map[string]any{"needs": []string{"tool:Bash"}, "why": "run a thing"})
	if r, _ := out["refused"].([]any); len(r) == 0 {
		t.Fatalf("a card with no chat tools asked for Bash and the answer says nothing was refused: %v", out)
	}
}

// bug: keep-alive is silently off for newer models, with a reason nobody checked (cycle/keepalive.go:833)
func TestReproKeepaliveSkipReasonIsNotAnEffortClaim(t *testing.T) {
	f := newKAFix(t)
	f.reply(f.now.Add(-56*time.Minute), replyOpt{model: "claude-opus-5-6"})
	f.task, _ = f.st.Get(f.task.ID)
	card, err := f.st.KeepaliveCardOf(f.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v := f.k.Decide(f.task, card); strings.Contains(v.Why, "keys its cache on effort") {
		t.Fatalf("skipped with a reason nobody checked: %q", v.Why)
	}
}

// bug: a failed hold reload keeps the old hold (cycle/roomhold.go:83)
func TestReproFailedHoldReloadClearsTheOldHold(t *testing.T) {
	d, _, _ := heldRoom(t)
	if d.DeployHold() == nil {
		t.Fatal("the room is not held to begin with")
	}
	if err := d.st.Close(); err != nil {
		t.Fatal(err)
	}
	d.LoadHolds()
	if d.DeployHold() != nil {
		t.Fatal("the hold could not be re-read and the old one is still in force")
	}
}

// bug: a move can lose files silently (moveroutes.go:331-377)
func TestReproMoveBundleFailsWhenAFileCannotBeRead(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a, _ := roomDaemon(t)
	wt := t.TempDir()
	gitRepo(t, wt)
	old, _, err := a.st.Register(store.Observed{WireName: "old", Worktree: wt, Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(wt, "BRIEF.md")); err != nil {
		t.Skipf("this machine cannot make a link: %v", err)
	}
	code, out := mv(t, a, "bundle", map[string]any{"id": old.ID, "fresh": true})
	if code == http.StatusOK {
		t.Fatalf("the bundle answered 200 with files %v and BRIEF.md is not one of them", out["files"])
	}
}
