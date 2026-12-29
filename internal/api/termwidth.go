package api

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dovholuknf/atrium/internal/store"
)

// The narrowest a runner's terminal may go. Claude Code reprints its conversation at every width it passes through, so
// a narrow pty leaves an unreadable band for good. A narrower window scrolls sideways. Runners only.
const SettingTerminalMinCols = "terminal_min_cols"

const (
	defaultTerminalMinCols = 120
	minTerminalMinCols     = 40
	maxTerminalMinCols     = 400
)

// TerminalMinCols is the floor in force. Anything unusable reads as the
// default, the same rule `readNum` follows.
func TerminalMinCols(st *store.Store) int {
	v, err := st.Setting(SettingTerminalMinCols)
	if err != nil {
		return defaultTerminalMinCols
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < minTerminalMinCols || n > maxTerminalMinCols {
		return defaultTerminalMinCols
	}
	return n
}

// checkMinCols validates a typed floor. Out of range is refused rather than
// clamped, because a clamped value saves as something nobody typed.
func checkMinCols(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		// Cleared means back to the default, stored as empty so a later
		// default moves this with it.
		return "", nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < minTerminalMinCols || n > maxTerminalMinCols {
		return "", fmt.Errorf("the terminal width floor takes a whole number of columns from %d to %d, not %q",
			minTerminalMinCols, maxTerminalMinCols, value)
	}
	return strconv.Itoa(n), nil
}
