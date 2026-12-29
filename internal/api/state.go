package api

import (
	"net/http"

	"github.com/dovholuknf/atrium/internal/store"
)

// What this room holds, as the hub may remember it: only what the room itself persists. The stored row and seen row are
// sent as they are, not a view with the live fields stripped, so a new live field cannot leak into the hub's cache. See
// docs/runtime/activity-design.md.

// roomState answers with every card this room holds, as stored.
func (s *Server) roomState(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.st.List()
	if err != nil {
		s.fail(w, err)
		return
	}
	// The seen rows are a decoration: a room whose seen table will not read
	// still says what it holds, as withSeen does for the board.
	seen, seenErr := s.st.SeenAll()
	// Never nil: `null` would read as "could not tell", and an empty list as "the board is clear".
	cards := make([]stateCard, 0, len(tasks))
	for _, t := range tasks {
		// Always a seen object, empty for a card that never finished a turn, so the hub can tell it from an older room.
		// `null` only when the seen table could not be read.
		v := seen[t.ID].View()
		if v == nil && seenErr == nil {
			v = &store.SeenView{}
		}
		cards = append(cards, stateCard{Task: t, Seen: v})
	}
	// The stored rows, marshalled as themselves, each with its seen row.
	writeJSON(w, http.StatusOK, map[string]any{"cards": cards})
}

// stateCard is a stored card with its stored seen row, always present. See roomState.
type stateCard struct {
	*store.Task
	Seen *store.SeenView `json:"seen"`
}
