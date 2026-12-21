// Package boardflags is the board's experimental features and feature flags, one JSON object of name to on or off.
// The hub keeps them so every browser and every origin reads the same, and a room keeps its own for a board with no hub.
package boardflags

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// Setting names the key that holds the flags. A row never written is a board that has not set any, which the board
// reads as the cue to bring over what one browser had kept for itself.
const Setting = "board_flags"

const maxFlags = 200

var nameRe = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

// View is what GET /v1/flags answers and what a PUT carries.
type View struct {
	Flags map[string]bool `json:"flags"`
	Set   bool            `json:"set"`
}

// Read is the stored value as the board reads it. A value that will not parse reads as none set.
func Read(raw string) View {
	v := View{Flags: map[string]bool{}}
	if raw == "" {
		return v
	}
	v.Set = true
	_ = json.Unmarshal([]byte(raw), &v.Flags)
	if v.Flags == nil {
		v.Flags = map[string]bool{}
	}
	return v
}

// Encode validates the flags and gives the value to store.
func Encode(m map[string]bool) (string, error) {
	if len(m) > maxFlags {
		return "", fmt.Errorf("at most %d flags", maxFlags)
	}
	for k := range m {
		if !nameRe.MatchString(k) {
			return "", fmt.Errorf("%q is not a flag name", k)
		}
	}
	if m == nil {
		m = map[string]bool{}
	}
	b, err := json.Marshal(m)
	return string(b), err
}

// Pages is what a card's file page needs: the share bar, the mark-up helper and live refresh. Each is on only when set.
func Pages(raw string) (previews, markup, live bool) {
	f := Read(raw).Flags
	return f["previews"], f["markup"], f["previewlive"]
}

// MicOn is whether voice is on. Voice is on unless the flags say it is off.
func MicOn(raw string) bool {
	on, set := Read(raw).Flags["mic"]
	return on || !set
}
