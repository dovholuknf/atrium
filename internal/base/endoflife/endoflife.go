// Package endoflife is the rule that a launch must say what happens when its work ends.
package endoflife

import "strings"

// KeepOpenTag is the tag that says a card is not closed by a done report and is never reclaimed.
const KeepOpenTag = "atrium:keep-open"

// Said says whether a launch names what happens when its work ends: the work lifetime (close_when_done), or a
// tag that keeps the card open (stay_open, a keep-open, investigation, resident, director or orchestrator tag).
func Said(lifetime string, tags []string) bool {
	if strings.TrimSpace(lifetime) == "work" {
		return true
	}
	for _, t := range tags {
		switch strings.TrimSpace(t) {
		case KeepOpenTag, "atrium:investigation", "atrium:director", "atrium:resident", "atrium:orchestrator":
			return true
		}
	}
	return false
}

// RefusalText is the refusal a launch gets when it says neither.
const RefusalText = "say what happens when this work ends. close_when_done: true closes the card when its " +
	"branch merges or it reports done (parallel work). stay_open: true leaves it open until the human ends it (an " +
	"investigation or a long conversation). Relaunch with one of them"
