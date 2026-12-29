package api

import "strings"

// What the board is wearing. A skin colours the board, one for every browser. A terminal theme colours one terminal.

const SettingBoardSkin = "board_skin"

// DefaultSkin is the palette in `:root`. An empty setting means the same.
const DefaultSkin = "harbour"

// Skins is every skin the board can wear, in picker order. Duplicated from the stylesheet: `scripts/check-skins.sh`
// fails if the two disagree.
var Skins = []string{
	DefaultSkin,
	// Harbour's palette plus the docs site's effects: the gradient button, the
	// frosted header and the glow. The one skin that is more than a palette.
	"website",
	// The darks, deepest family first.
	"graphite",
	"glacier",
	"abyss",
	"oxide",
	"moss",
	"plum",
	"ember",
	"vapor",
	"sandstone",
	"noir",
	// Lighter darks. Same idea, less depth, for a room with a window.
	"slate",
	"cobalt",
	"dusk",
	"fern",
	"clay",
	"mint",
	// Light skins carry their own `--lift` and `--hairline`, which are white at low alpha everywhere above.
	"frost",
	"daylight",
	"paper",
	"linen",
}

// KnownSkin says whether a name is one atrium ships. An unknown one would match no rule and fail silently.
func KnownSkin(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return true // means the default, and clearing it is a request
	}
	for _, s := range Skins {
		if s == name {
			return true
		}
	}
	return false
}

// SkinOrDefault reads the stored skin. Unset, or a name no longer shipped, is the default.
func (s *Server) SkinOrDefault() string {
	v, err := s.st.Setting(SettingBoardSkin)
	if err != nil {
		return DefaultSkin
	}
	v = strings.TrimSpace(v)
	if v == "" || !KnownSkin(v) {
		return DefaultSkin
	}
	return v
}
