package link

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"sync"
)

// themesMerged answers the board's `/v1/themes` with the brought terminal themes of every attached room, by name.
//
// Themes are the user's and not a machine's, so the answer must not depend on which room sorts or joined first. A
// name two rooms both hold is taken from the room `firstRoom` would pick, then the rest by name.
func (p *Proxy) themesMerged(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || r.URL.Path != "/v1/themes" {
		return false
	}
	rooms := p.hub.Rooms()
	if len(rooms) == 0 {
		return false
	}
	first := p.firstRoom()
	names := make([]string, 0, len(rooms))
	for _, a := range rooms {
		names = append(names, a.Name)
	}
	sort.Strings(names)
	names = slices.DeleteFunc(names, func(n string) bool { return n == first })
	names = append([]string{first}, names...)

	bodies := make([]map[string]any, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func(i int, n string) {
			defer wg.Done()
			bodies[i] = p.askRoomBody(r, n)
		}(i, n)
	}
	wg.Wait()

	themes := []any{}
	seen := map[string]bool{}
	var slots any
	for _, b := range bodies {
		if b == nil {
			continue
		}
		if slots == nil {
			slots = b["slots"]
		}
		rows, _ := b["themes"].([]any)
		for _, row := range rows {
			obj, ok := row.(map[string]any)
			name, _ := obj["name"].(string)
			if !ok || seen[name] {
				continue
			}
			seen[name] = true
			themes = append(themes, obj)
		}
	}
	if slots == nil {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"themes": themes, "slots": slots})
	return true
}
