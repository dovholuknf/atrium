package api

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dovholuknf/atrium/internal/store"
)

// How much of a session you can scroll back through: bytes the daemon keeps for each runner, and lines the browser
// keeps for each terminal. Whichever runs out first is what you get.
const (
	SettingScrollbackMB    = "scrollback_mb"
	SettingScrollbackLines = "scrollback_lines"
)

// The defaults, and ceilings against a typed extra digit.
const (
	defaultScrollbackMB    = 16
	maxScrollbackMB        = 512
	defaultScrollbackLines = 50000
	maxScrollbackLines     = 1000000
)

// ScrollbackBytes is what the supervisor sizes a runner's ring buffer to. Read at spawn, so a change applies to the
// next runner.
func ScrollbackBytes(st *store.Store) int {
	return scrollbackMB(st) << 20
}

// liveRings is LiveRings, or zero in a build with no supervision.
func liveRings() (runners, shells int) {
	if LiveRings == nil {
		return 0, 0
	}
	return LiveRings()
}

func scrollbackMB(st *store.Store) int {
	return readNum(st, SettingScrollbackMB, defaultScrollbackMB, maxScrollbackMB)
}

func scrollbackLines(st *store.Store) int {
	return readNum(st, SettingScrollbackLines, defaultScrollbackLines, maxScrollbackLines)
}

// readNum answers with the default for anything it cannot use, so a typo does not leave a terminal with no scrollback.
func readNum(st *store.Store, key string, def, max int) int {
	v, err := st.Setting(key)
	if err != nil {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 || n > max {
		return def
	}
	return n
}

// checkNum validates what somebody typed, and says what the limit is rather
// than only refusing.
func checkNum(what, value string, max int) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		// Cleared means back to the default. Stored as empty rather than as
		// today's number, so moving the default later moves this with it.
		return "", nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return "", fmt.Errorf("%s takes a whole number above zero, not %q", what, value)
	}
	if n > max {
		return "", fmt.Errorf("%s is capped at %d, and %d is more than that", what, max, n)
	}
	return strconv.Itoa(n), nil
}
