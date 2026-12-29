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

// exitAsk is the body of `POST /v1/tasks/{id}/exit`. From is the card asking, empty for the operator. Foreign says From
// is on another room.
type exitAsk struct {
	From    string `json:"from"`
	Foreign bool   `json:"foreign"`
	Force   bool   `json:"force"`
}

// guardExit decides whether `from` may ask `target` to leave. Nil is yes. The operator and the caller itself may, a
// launcher may end its child, nobody else may end a director, and any other card needs Force. It stops mistakes, not
// attackers.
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
		// A cross-room launch records its launcher as `name@room`, which is what a foreign `from` is.
		if target.SpawnedBy != "" && strings.EqualFold(target.SpawnedBy, from) {
			return false, nil
		}
	} else if me != nil {
		if me.ID == target.ID {
			return false, nil
		}
		// The id when one is recorded, because a later card can reuse a name.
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
	// No body is the operator's. One that does not parse is a 400, or a truncated one would lose its `from` and run
	// unguarded.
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
