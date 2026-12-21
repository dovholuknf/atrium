package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/dovholuknf/atrium/internal/store"
)

// The tags that make a card the operator's to end. Spelled here because
// internal/daemon owns the constants and imports this package.
const (
	exitDirectorTag = "atrium:director"
	exitCeilingTag  = "atrium:context-ceiling"
)

// exitAsk is the body of `POST /v1/tasks/{id}/exit`.
//
// From is the card asking, as a handle, alias or id on THIS room, and it is
// what makes the caller an agent. Empty is the operator: the board's button, a
// person at a shell. Foreign says From is a name on another room, which is
// never this room's card of the same name.
type exitAsk struct {
	From    string `json:"from"`
	Foreign bool   `json:"foreign"`
	Force   bool   `json:"force"`
}

// guardExit decides whether `from` may ask `target` to leave. Nil is yes. The
// second result says the exit goes ahead on a force, and should be recorded.
//
//   - No From: the operator. Anything, directors included.
//   - The caller itself: yes, director or not. A per-item minion is a director
//     and has to be able to end itself once it has landed.
//   - A director (atrium:director or atrium:context-ceiling) that is not the
//     caller: never an agent's to end, force or not. Only the operator.
//   - A card the caller launched: yes.
//   - Any other card: refused unless Force, which is recorded on the card.
//
// THE CALLER IS WHO IT SAYS IT IS. The route is as open as the rest of the
// board, so this stops the mistake and not the attacker: a worker handing an
// id it was given back to atrium_exit, which is how a director once went done.
func (s *Server) guardExit(target *store.Task, in exitAsk) (forced bool, err error) {
	from := strings.TrimSpace(in.From)
	if from == "" {
		return false, nil
	}
	var me *store.Task
	if !in.Foreign {
		me = s.callerCard(from)
	}
	if hasExitTag(target.Tags, exitDirectorTag) || hasExitTag(target.Tags, exitCeilingTag) {
		if me != nil && me.ID == target.ID {
			return false, nil
		}
		return false, fmt.Errorf("%s is a director. an agent cannot exit another's, force or not: only the operator can", target.DisplayTitle())
	}
	if in.Foreign {
		// A cross-room launch records its launcher as `name@room`, the name the
		// asking room gave it, and that is what a foreign `from` is. Matching it
		// is the launched-child rule for a card launched across.
		if target.SpawnedBy != "" && strings.EqualFold(target.SpawnedBy, from) {
			return false, nil
		}
	} else if me != nil {
		if me.ID == target.ID {
			return false, nil
		}
		// THE ID WHEN ONE IS RECORDED, the name only on a row from before there
		// was one. A name can be reused by a later card, so it is the weaker
		// proof and is never consulted once an id is there.
		if target.SpawnedByID != "" {
			if target.SpawnedByID == me.ID {
				return false, nil
			}
		} else if target.SpawnedBy != "" && strings.EqualFold(target.SpawnedBy, me.WireName) {
			return false, nil
		}
	}
	if in.Force {
		return true, nil
	}
	return false, fmt.Errorf("%s is not you or a card you launched, so it was not asked to exit. "+
		"to exit yourself, give no card. a card you do not own needs force, which is recorded on it", target.DisplayTitle())
}

// guardedLeave reads the ask of an exit, a park or a pause and runs guardExit on it. False means it has answered.
func (s *Server) guardedLeave(w http.ResponseWriter, r *http.Request) (exitAsk, bool) {
	// An agent's ask names itself in `from`. See guardExit.
	var in exitAsk
	// NO BODY is the operator's (what the board and the older callers send). A body
	// that does not parse is a 400, never the operator: a truncated one would
	// otherwise lose its `from` and run unguarded.
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("the request is not valid JSON: %w", err))
		return in, false
	}
	if strings.TrimSpace(in.From) != "" {
		t, err := s.st.Get(r.PathValue("id"))
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return in, false
		}
		forced, err := s.guardExit(t, in)
		if err != nil {
			writeErr(w, http.StatusForbidden, err)
			return in, false
		}
		if forced {
			_ = s.st.AppendEvent(t.ID, store.EventNotified, map[string]any{
				"by": strings.TrimSpace(in.From), "forced_exit": true})
		}
	}
	return in, true
}

// pauseCard is `POST /v1/tasks/{id}/pause`: the board's pause, for a caller that names itself.
func (s *Server) pauseCard(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.guardedLeave(w, r); !ok {
		return
	}
	r.Body = io.NopCloser(strings.NewReader(`{"status":"paused"}`))
	s.patchTask(w, r)
}

// callerCard finds the card a sender name means on this room: handle, alias,
// then id. Nil when it names nothing here.
func (s *Server) callerCard(name string) *store.Task {
	if t, err := s.st.GetByWireName(name); err == nil {
		return t
	}
	if t, err := s.st.GetByAlias(name); err == nil {
		return t
	}
	if t, err := s.st.Get(name); err == nil {
		return t
	}
	return nil
}

func hasExitTag(tags []string, want string) bool {
	for _, t := range tags {
		if strings.EqualFold(strings.TrimSpace(t), want) {
			return true
		}
	}
	return false
}
