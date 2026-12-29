package claudeconf

import (
	"encoding/json"
	"os"
	"strings"
)

// The models the operator picks between, read from their own Claude Code settings. Atrium holds no list of models:
//
//	"modelPicker": { "options": [ { "model": "...", "label": "..." } ] }
//
// Any other shape yields nothing, which reads as "no picker configured".

// Model is one entry of the operator's picker.
type Model struct {
	// ID is what goes on the command line.
	ID string `json:"model"`
	// Label is what a human calls it. Empty falls back to the id, so a picker
	// written without labels still works.
	Label string `json:"label,omitempty"`
}

// Models reads the operator's model picker. A missing file is normal and not an error.
func Models() []Model {
	path, err := UserSettingsPath()
	if err != nil {
		return nil
	}
	return modelsIn(path)
}

func modelsIn(path string) []Model {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Picker struct {
			Options []Model `json:"options"`
		} `json:"modelPicker"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		// Their file, mid-edit or hand written. Nothing to offer and nothing
		// to complain about: Claude Code will tell them if it is broken, and
		// two programs reporting the same syntax error is noise.
		return nil
	}
	out := make([]Model, 0, len(doc.Picker.Options))
	seen := map[string]bool{}
	for _, m := range doc.Picker.Options {
		m.ID = strings.TrimSpace(m.ID)
		m.Label = strings.TrimSpace(m.Label)
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		out = append(out, m)
	}
	return out
}
