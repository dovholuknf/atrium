// Package journal turns the hub's journal rows into the two daily reports, with no model call. See hubstore/journal.go.
package journal

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

// Modes.
const (
	Yesterday = "yesterday"
	Today     = "today"
	Week      = "week"
)

// The groups a report is split into, by the owner in the git remote.
const (
	GroupOpenziti   = "openziti"
	GroupDovholuknf = "dovholuknf"
)

const (
	pausedLost  = 14 * 24 * time.Hour
	waitingLost = 3 * 24 * time.Hour
)

// Window is the span a mode covers, in the machine's local days.
func Window(mode string, now time.Time) (from, to time.Time, err error) {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch mode {
	case Yesterday:
		return day.AddDate(0, 0, -1), day, nil
	case Today:
		return day, now.Add(time.Minute), nil
	case Week:
		return day.AddDate(0, 0, -6), now.Add(time.Minute), nil
	}
	return from, to, fmt.Errorf("%q is not yesterday, today or week", mode)
}

// Group is which report a card belongs in. An org that is not openziti is his own playground.
func Group(org string) string {
	if strings.EqualFold(org, "openziti") {
		return GroupOpenziti
	}
	return GroupDovholuknf
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "..."
	}
	return s
}

func label(title, repo string) string {
	if title == "" {
		title = "(untitled)"
	}
	if repo != "" {
		return repo + ": " + title
	}
	return title
}

// Lost says why a card counts as lost, or "". It is rules only: no recap, no model.
func Lost(c hubstore.JournalCard, now time.Time) string {
	r := strings.ToLower(c.Recap)
	switch {
	case c.State == hubstore.JournalClosed:
		return "closed without a finish"
	case c.State == hubstore.JournalFinished && (strings.Contains(r, "needs:") || strings.Contains(r, "not done")):
		return "finished with work left in its recap"
	case c.State == hubstore.JournalPaused && !c.StateAt.IsZero() && now.Sub(c.StateAt) > pausedLost:
		return "paused over 14 days"
	case c.State == hubstore.JournalStateOpen && c.Status == "needs-input" && !c.ActiveAt.IsZero() &&
		now.Sub(c.ActiveAt) > waitingLost:
		return "waiting on you over 3 days"
	}
	return ""
}

func quietDays(c hubstore.JournalCard, now time.Time) (int, bool) {
	open := c.State == hubstore.JournalStateOpen || c.State == hubstore.JournalPaused
	if !open || c.ActiveAt.IsZero() || now.Sub(c.ActiveAt) <= waitingLost {
		return 0, false
	}
	return int(now.Sub(c.ActiveAt).Hours() / 24), true
}

// Park is a card worth parking, for the one-click park. Card is the board's `room~id`.
type Park struct {
	Card  string `json:"card"`
	Name  string `json:"name"`
	Days  int    `json:"days"`
	Group string `json:"group"`
}

// Parks are the park candidates of every group.
func Parks(now time.Time, cards []hubstore.JournalCard) []Park {
	out := []Park{}
	for _, c := range cards {
		if d, ok := quietDays(c, now); ok {
			out = append(out, Park{Card: c.Room + "~" + c.Card, Name: label(c.Title, c.Repo), Days: d, Group: Group(c.Org)})
		}
	}
	return out
}

// Build gives one markdown report per group, both always present.
func Build(mode string, now time.Time, entries []hubstore.JournalEntry, cards []hubstore.JournalCard) (map[string]string, error) {
	from, to, err := Window(mode, now)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, g := range []string{GroupDovholuknf, GroupOpenziti} {
		out[g] = build(g, mode, from, to, now, entries, cards)
	}
	return out, nil
}

func build(group, mode string, from, to, now time.Time, entries []hubstore.JournalEntry, cards []hubstore.JournalCard) string {
	var shipped, dropped, ideas, waiting, park []string
	made := map[string]bool{}
	for _, e := range entries {
		if Group(e.Org) != group {
			continue
		}
		line := "- " + label(e.Title, e.Repo)
		switch e.Kind {
		case hubstore.JournalFinished:
			if e.Text != "" {
				line += ": " + oneLine(e.Text, 160)
			}
			shipped = append(shipped, line)
		case hubstore.JournalMerged:
			shipped = append(shipped, line+" merged")
		case hubstore.JournalItemDone:
			shipped = append(shipped, "- item done: "+oneLine(e.Title, 100))
		case hubstore.JournalItemDrop:
			dropped = append(dropped, "- item dropped: "+oneLine(e.Title, 100))
		case hubstore.JournalItemNew:
			ideas = append(ideas, "- item filed: "+oneLine(e.Title, 100))
		case hubstore.JournalAnswered:
			shipped = append(shipped, "- answered the questions of "+label(e.Title, e.Repo))
		case hubstore.JournalClosed:
			dropped = append(dropped, line+" (closed without a finish)")
		case hubstore.JournalMade:
			made[e.Room+"~"+e.Card] = true
		}
	}
	type q struct {
		name string
		n    int
	}
	var qs []q
	total := 0
	for _, c := range cards {
		if Group(c.Org) != group {
			continue
		}
		name := label(c.Title, c.Repo)
		if why := Lost(c, now); why != "" && c.State != hubstore.JournalClosed {
			dropped = append(dropped, "- "+name+" ("+why+")")
		}
		open := c.State == hubstore.JournalStateOpen || c.State == hubstore.JournalPaused || c.State == hubstore.JournalParked
		if c.Questions > 0 && open {
			qs = append(qs, q{c.Repo + ": " + c.Title, c.Questions})
			total += c.Questions
		}
		if open && c.Status == "needs-input" {
			waiting = append(waiting, "- "+name+" waits on you")
		}
		if open && (made[c.Room+"~"+c.Card] || c.State == hubstore.JournalParked) {
			ideas = append(ideas, "- "+name+" ("+c.State+")")
		}
		if d, ok := quietDays(c, now); ok {
			park = append(park, "- "+name+": quiet for "+fmt.Sprint(d)+" days, park it?")
		}
	}
	sort.Slice(qs, func(i, j int) bool { return qs[i].n > qs[j].n })
	var b strings.Builder
	fmt.Fprintf(&b, "# %s, %s (%s to %s)\n", group, mode, from.Format("2006-01-02"), to.Add(-time.Minute).Format("2006-01-02"))
	section := func(title string, lines []string) {
		fmt.Fprintf(&b, "\n## %s\n\n", title)
		if len(lines) == 0 {
			b.WriteString("- nothing\n")
			return
		}
		sort.Strings(lines)
		b.WriteString(strings.Join(lines, "\n") + "\n")
	}
	section("Shipped", shipped)
	section("Dropped or lost", dropped)
	b.WriteString("\n## Waiting on you\n\n")
	if total == 0 {
		b.WriteString("- no open questions\n")
	}
	for _, x := range qs {
		fmt.Fprintf(&b, "- %s: %d open\n", x.name, x.n)
	}
	if total > 0 {
		fmt.Fprintf(&b, "- Total: %d open\n", total)
	}
	if len(waiting) > 0 {
		sort.Strings(waiting)
		b.WriteString("\n" + strings.Join(waiting, "\n") + "\n")
	}
	section("Ideas still open", ideas)
	section("Park candidates", park)
	return b.String()
}
