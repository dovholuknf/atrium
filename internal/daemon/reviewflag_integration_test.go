//go:build integration

package daemon

import (
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/store"
)

func reviewSwitch(t testing.TB, d *Daemon, on bool) {
	t.Helper()
	v := `{"walk":false}`
	if on {
		v = `{"walk":true}`
	}
	if err := d.st.SetSetting(boardflags.Setting, v); err != nil {
		t.Fatal(err)
	}
}

// A session is told to print review links only while the review switch is on, and never in the word walk.
func TestSessionTextMentionsReviewLinksOnlyWhenTheSwitchIsOn(t *testing.T) {
	d := testDaemon(t)
	d.opts.HumanAddr = "127.0.0.1:7781"
	d.opts.Room = "r1"
	task := &store.Task{ID: "c1"}
	got := d.walkLinkLine(task)
	if strings.Contains(got, "&walk=") || strings.Contains(got, "review link") || !strings.Contains(got, "atrium_link with card") {
		t.Fatalf("off by default: %q", got)
	}
	reviewSwitch(t, d, true)
	got = d.walkLinkLine(task)
	if !strings.Contains(got, "print the review link on its own line") || !strings.Contains(got, "&walk=") ||
		strings.Contains(strings.ReplaceAll(got, "&walk=", ""), "walk") {
		t.Fatalf("on: %q", got)
	}
	reviewSwitch(t, d, false)
	if got = d.walkLinkLine(task); strings.Contains(got, "&walk=") {
		t.Fatalf("off again: %q", got)
	}
}
