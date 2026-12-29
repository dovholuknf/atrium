package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// A terminal palette the operator brought. `task.theme` holds the name, and this holds the palette that name refers to,
// on the daemon so it resolves in every browser.
//
// `SaveTermTheme` normalises and refuses, so every route into storage goes through one validator: the editor, the
// Windows Terminal import, and a restored configuration. Only six hex digits behind a `#` reach the database.

// TermTheme is one named palette.
type TermTheme struct {
	Name    string  `json:"name"`
	Palette Palette `json:"palette"`
}

// Palette is what xterm.js is handed, in xterm.js's own field names. Windows Terminal's names are converted on the way
// in.
//
// The five above the ansi block are optional, and an absent one means the board decides.
type Palette struct {
	Background          string `json:"background"`
	Foreground          string `json:"foreground"`
	Cursor              string `json:"cursor,omitempty"`
	SelectionBackground string `json:"selectionBackground,omitempty"`
	SelectionForeground string `json:"selectionForeground,omitempty"`

	Black   string `json:"black"`
	Red     string `json:"red"`
	Green   string `json:"green"`
	Yellow  string `json:"yellow"`
	Blue    string `json:"blue"`
	Magenta string `json:"magenta"`
	Cyan    string `json:"cyan"`
	White   string `json:"white"`

	BrightBlack   string `json:"brightBlack"`
	BrightRed     string `json:"brightRed"`
	BrightGreen   string `json:"brightGreen"`
	BrightYellow  string `json:"brightYellow"`
	BrightBlue    string `json:"brightBlue"`
	BrightMagenta string `json:"brightMagenta"`
	BrightCyan    string `json:"brightCyan"`
	BrightWhite   string `json:"brightWhite"`
}

// slot is one colour in a palette, its name as the operator typed it, and
// whether a theme without it is a theme.
type slot struct {
	name     string
	at       *string
	required bool
}

// slots is every colour, named, in the order the editor draws them. A colour missing here is not validated and not in
// the editor.
func (p *Palette) slots() []slot {
	return []slot{
		{"background", &p.Background, true},
		{"foreground", &p.Foreground, true},
		{"cursor", &p.Cursor, false},
		{"selectionBackground", &p.SelectionBackground, false},
		{"selectionForeground", &p.SelectionForeground, false},

		{"black", &p.Black, true},
		{"red", &p.Red, true},
		{"green", &p.Green, true},
		{"yellow", &p.Yellow, true},
		{"blue", &p.Blue, true},
		{"magenta", &p.Magenta, true},
		{"cyan", &p.Cyan, true},
		{"white", &p.White, true},

		{"brightBlack", &p.BrightBlack, true},
		{"brightRed", &p.BrightRed, true},
		{"brightGreen", &p.BrightGreen, true},
		{"brightYellow", &p.BrightYellow, true},
		{"brightBlue", &p.BrightBlue, true},
		{"brightMagenta", &p.BrightMagenta, true},
		{"brightCyan", &p.BrightCyan, true},
		{"brightWhite", &p.BrightWhite, true},
	}
}

// PaletteSlots is the same list for anything that needs to state it rather
// than validate against it, which is the API describing itself to the editor.
func PaletteSlots() []struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
} {
	var p Palette
	out := make([]struct {
		Name     string `json:"name"`
		Required bool   `json:"required"`
	}, 0, 21)
	for _, s := range p.slots() {
		out = append(out, struct {
			Name     string `json:"name"`
			Required bool   `json:"required"`
		}{s.name, s.required})
	}
	return out
}

// hexColour is the whole of what a colour may be, because the value ends up in `style.setProperty` and in
// `term.options.theme`.
var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// themeName is what a theme may be called: lowercase, digits and hyphens, not starting or ending on a hyphen.
//
// At most 32, because the configuration export refuses itself on forty alphanumeric characters in a row, which look
// like a credential. See `daemon/export.go`.
var themeName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// reservedNames are the names every JavaScript object answers to. The board also guards its own lookup, and refusing
// them here covers a lookup that forgets to.
var reservedNames = map[string]bool{
	"constructor":    true,
	"prototype":      true,
	"proto":          true,
	"tostring":       true,
	"valueof":        true,
	"hasownproperty": true,
}

// Normalise checks a theme and rewrites it into the one form that gets stored.
//
// Called by `SaveTermTheme` rather than by its callers, so there is no route
// into the table that skips it.
func (t *TermTheme) Normalise() error {
	t.Name = strings.ToLower(strings.TrimSpace(t.Name))
	if t.Name == "" {
		return fmt.Errorf("a theme needs a name")
	}
	if !themeName.MatchString(t.Name) {
		return fmt.Errorf("%q is not a theme name. lowercase letters, digits and hyphens, "+
			"up to thirty two of them, the way every theme atrium ships is named", t.Name)
	}
	if reservedNames[t.Name] {
		return fmt.Errorf("%q cannot be a theme name. it is a name every javascript object "+
			"already answers to, so a card wearing it would look up a function instead of "+
			"a palette", t.Name)
	}
	for _, s := range t.Palette.slots() {
		v := strings.ToLower(strings.TrimSpace(*s.at))
		if v == "" {
			if s.required {
				return fmt.Errorf("%s has no %s, and a terminal needs one", t.Name, s.name)
			}
			*s.at = ""
			continue
		}
		if !hexColour.MatchString(v) {
			// The value is echoed because it is a colour the operator typed and
			// there is nothing to leak in it, and because "that is not a
			// colour" without saying which one sends somebody back to twenty
			// one boxes to find it.
			return fmt.Errorf("%s in %s is %q, and a colour here is six hex digits behind a "+
				"hash, like #1a2b3c", s.name, t.Name, v)
		}
		*s.at = v
	}
	return nil
}

// TermThemes is every brought theme, by name.
func (s *Store) TermThemes() ([]TermTheme, error) {
	var out []TermTheme
	err := s.guard(func() error {
		rows, err := s.db.Query(`SELECT name, palette FROM term_theme ORDER BY name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out = nil
		for rows.Next() {
			var name, raw string
			if err := rows.Scan(&name, &raw); err != nil {
				return err
			}
			var p Palette
			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				// A row that will not parse is skipped rather than failing the
				// list. One unreadable palette must not be a board with no
				// themes on it, and the only way a row gets into this state is
				// somebody editing the database by hand.
				continue
			}
			out = append(out, TermTheme{Name: name, Palette: p})
		}
		return rows.Err()
	})
	return out, err
}

// TermThemeByName reads one, answering nil when there is no such theme.
func (s *Store) TermThemeByName(name string) (*TermTheme, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	var out *TermTheme
	err := s.guard(func() error {
		var raw string
		err := s.db.QueryRow(`SELECT palette FROM term_theme WHERE name = ?`, name).Scan(&raw)
		if err == sql.ErrNoRows {
			out = nil
			return nil
		}
		if err != nil {
			return err
		}
		var p Palette
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return err
		}
		out = &TermTheme{Name: name, Palette: p}
		return nil
	})
	return out, err
}

// SaveTermTheme writes one, having checked every colour in it. It stores the marshalled `Palette` and not the caller's
// bytes, so an unknown field cannot ride along.
func (s *Store) SaveTermTheme(t TermTheme) (*TermTheme, error) {
	if err := t.Normalise(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(t.Palette)
	if err != nil {
		return nil, err
	}
	err = s.guard(func() error {
		_, err := s.db.Exec(
			`INSERT INTO term_theme (name, palette, created_at, updated_at)
			 VALUES (?, ?, ?, ?)
			 ON CONFLICT(name) DO UPDATE SET palette = excluded.palette,
			                                 updated_at = excluded.updated_at`,
			t.Name, string(raw), ts(s.now()), ts(s.now()))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// DeleteTermTheme forgets one. Cards wearing it are left alone, and `themeFor` answers the project's own colour for a
// name it does not know. Deleting one that shadows a shipped theme puts the shipped one back.
func (s *Store) DeleteTermTheme(name string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	return s.guard(func() error {
		_, err := s.db.Exec(`DELETE FROM term_theme WHERE name = ?`, name)
		return err
	})
}
