package journal

import (
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

func TestBuildSplitsByOwnerAndOrdersSections(t *testing.T) {
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.Local)
	at := now.Add(-time.Hour)
	entries := []hubstore.JournalEntry{
		{At: at, Kind: "finished", Title: "mc plugin", Org: "dovholuknf", Repo: "openziti-mc", Text: "shipped it"},
		{At: at, Kind: "closed", Title: "ztna", Org: "openziti", Repo: "ziti"},
	}
	cards := []hubstore.JournalCard{
		{Card: "a", State: "open", Status: "needs-input", Title: "dispatch", Org: "openziti", Repo: "ziti-dispatch",
			Questions: 22, ActiveAt: now.Add(-5 * 24 * time.Hour)},
		{Card: "b", State: "paused", Title: "old", Org: "dovholuknf", Repo: "dotfiles", StateAt: now.Add(-20 * 24 * time.Hour)},
	}
	r, err := Build(Today, now, entries, cards)
	if err != nil {
		t.Fatal(err)
	}
	mine, work := r[GroupDovholuknf], r[GroupOpenziti]
	if !strings.Contains(mine, "openziti-mc: mc plugin: shipped it") || strings.Contains(mine, "ziti-dispatch") {
		t.Fatalf("playground report wrong:\n%s", mine)
	}
	if !strings.Contains(mine, "paused over 14 days") {
		t.Fatalf("a long pause is not lost:\n%s", mine)
	}
	for _, want := range []string{"ziti-dispatch: dispatch: 22 open", "Total: 22 open", "closed without a finish", "quiet for 5 days"} {
		if !strings.Contains(work, want) {
			t.Fatalf("missing %q:\n%s", want, work)
		}
	}
	order := []string{"## Shipped", "## Dropped or lost", "## Waiting on you", "## Ideas still open", "## Park candidates"}
	last := -1
	for _, h := range order {
		i := strings.Index(work, h)
		if i <= last {
			t.Fatalf("%s out of order:\n%s", h, work)
		}
		last = i
	}
}

func TestWindowRefusesAnUnknownMode(t *testing.T) {
	if _, _, err := Window("month", time.Now()); err == nil {
		t.Fatal("month is not a mode")
	}
}
