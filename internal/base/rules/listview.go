package rules

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// SettingListView is the terminal list's sort and grouping, a JSON object of browser setting keys. The hub owns it and
// hands it to every room, so a phone and a desktop show the same list wherever the board is reached.
//
// A grouping EXPRESSION (`by`, `order`) is never stored by a daemon: a browser compiles it with `new Function`, so it
// stays in the localStorage it was typed in.
const SettingListView = "list_view"

// listViewKeys is every key the setting may hold. Anything else is refused rather than kept.
var listViewKeys = map[string]bool{
	"atrium.termSort":          true,
	"atrium.grouping":          true,
	"atrium.grouping.terms":    true,
	"atrium.emptygroups.terms": true,
}

// CheckListView refuses a value that names a key it does not hold, or carries a grouping expression.
func CheckListView(raw json.RawMessage) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("list_view is an object of setting keys: %v", err)
	}
	for k, v := range m {
		if !listViewKeys[k] {
			return fmt.Errorf("list_view holds no key %q", k)
		}
		if bytes.HasPrefix(bytes.TrimSpace(v), []byte("{")) {
			var o map[string]json.RawMessage
			if err := json.Unmarshal(v, &o); err != nil {
				return fmt.Errorf("list_view %q: %v", k, err)
			}
			for _, banned := range []string{"by", "order"} {
				if _, ok := o[banned]; ok {
					return fmt.Errorf("list_view %q carries %q, a grouping expression. it cannot be stored here: "+
						"a browser compiles and runs it, so it stays in that browser's localStorage", k, banned)
				}
			}
		}
	}
	return nil
}
