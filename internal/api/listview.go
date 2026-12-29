package api

import (
	"encoding/json"

	"github.com/dovholuknf/atrium/internal/base/rules"
)

// The terminal list's sort and grouping, kept by the daemon so a phone and a desktop show the same list.
//
// What is stored is a JSON object of browser setting keys and their values. The page reads and writes the keys
// through localStorage as it always did, and js/shared-view.js carries them to and from here.
//
// A grouping EXPRESSION is never stored here (see AGENTS.md): `by` and `order` hold code the browser compiles with
// `new Function`. They are refused wherever they appear, and the page leaves them out of what it sends.

const SettingListView = rules.SettingListView

// checkListView is the one rule, shared with the hub: see rules.CheckListView.
func checkListView(raw json.RawMessage) error { return rules.CheckListView(raw) }

// listViewOf is what is stored, as an object. Empty and damaged both read as an empty object.
func (s *Server) listViewOf() json.RawMessage {
	v, err := s.st.Setting(SettingListView)
	if err != nil || len(v) == 0 || !json.Valid([]byte(v)) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(v)
}
