package cli

import (
	"strings"
	"time"
)

// `atrium hook --event now`: prints one line, `now: <yyyy-mm-dd ddd HH:MM zone>`, which Claude Code adds to the context
// of a UserPromptSubmit. It is in the `--settings` atrium writes for a lean session (internal/daemon/lean.go), in place
// of the operator's own prompt hook that prints the same line and a long style reminder after it. It is paid on every
// prompt, so it stays one line. It reads no input and cannot fail. `--event prompt` prints the same line.

// nowEvent is the --event value that selects this hook.
const nowEvent = "now"

const nowLayout = "2006-01-02 Mon 15:04"

func nowLine(t time.Time) string { return "now: " + t.Format(nowLayout) + " " + zoneAbbrev(t) }

// zoneAbbrev is the zone's abbreviation, or on Windows the initials of its standard or daylight name.
func zoneAbbrev(t time.Time) string {
	if t.Location() == time.Local {
		if std, dst, ok := localZoneNames(); ok {
			return pickZoneInitials(t.IsDST(), std, dst)
		}
	}
	return t.Format("MST")
}

func pickZoneInitials(dst bool, std, daylight string) string {
	if dst {
		return zoneInitials(daylight)
	}
	return zoneInitials(std)
}

// zoneInitials is the upper-case first letters of the words of a zone name: "Eastern Daylight Time" is "EDT".
func zoneInitials(name string) string {
	var b strings.Builder
	for _, w := range strings.Fields(name) {
		b.WriteString(strings.ToUpper(w[:1]))
	}
	return b.String()
}
