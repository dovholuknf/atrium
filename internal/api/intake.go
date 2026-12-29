package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/dovholuknf/atrium/internal/store"
)

// The inbox atrium owns and does not fill. Any script or poller posts the same item shape. See
// docs/runtime/intake-design.md.

// maxIntakeBody bounds one post.
const maxIntakeBody = 4 << 20

// intake records one item or an array of them, told apart by the first non-space byte.
func (s *Server) intake(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxIntakeBody))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	items, err := decodeIntake(raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(items) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("no items were posted"))
		return
	}

	// Each item answers for itself, so one malformed entry does not discard the rest of the batch.
	type result struct {
		ExternalID string `json:"external_id"`
		TaskID     string `json:"task_id,omitempty"`
		Created    bool   `json:"created"`
		Error      string `json:"error,omitempty"`
	}
	out := make([]result, 0, len(items))
	created := 0
	for _, item := range items {
		task, isNew, err := s.st.Offer(item)
		if err != nil {
			out = append(out, result{ExternalID: item.ExternalID, Error: err.Error()})
			continue
		}
		if isNew {
			created++
			s.PublishTask(task)
		}
		out = append(out, result{
			ExternalID: item.ExternalID, TaskID: task.ID, Created: isNew,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"offered": len(items), "created": created, "items": out,
	})
}

// decodeIntake reads either one item or an array of them.
func decodeIntake(raw []byte) ([]store.IntakeItem, error) {
	for _, b := range raw {
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		case '[':
			var items []store.IntakeItem
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, err
			}
			return items, nil
		default:
			var item store.IntakeItem
			if err := json.Unmarshal(raw, &item); err != nil {
				return nil, err
			}
			return []store.IntakeItem{item}, nil
		}
	}
	return nil, fmt.Errorf("the body was empty")
}

// listOffered returns the inbox.
func (s *Server) listOffered(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.st.Offered()
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": s.toViews(tasks)})
}

// history answers with every card ever created, archived or not, paged.
func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	tasks, total, err := s.st.EverRun(store.HistoryQuery{
		Recap:  q.Get("recap"),
		Search: q.Get("q"),
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks": s.toViews(tasks), "total": total, "offset": offset,
	})
}

// The sources: commands atrium runs on a timer to find work, as the daemon's user with its environment.

func (s *Server) listSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.st.Sources()
	if err != nil {
		s.fail(w, err)
		return
	}
	if sources == nil {
		sources = []*store.Source{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources})
}

func (s *Server) saveSource(w http.ResponseWriter, r *http.Request) {
	var src store.Source
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&src); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	src.ID = r.PathValue("id")
	saved, err := s.st.SaveSource(src)
	if err != nil {
		if halted, _ := s.st.Halted(); halted {
			s.fail(w, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.Broadcast("sources", saved)
	writeJSON(w, http.StatusOK, saved)
}

// deleteSource removes a source. The cards it raised stay, because they are
// work, and deleting the thing that found it does not make it not work.
func (s *Server) deleteSource(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteSource(r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.Broadcast("sources", map[string]string{"removed": r.PathValue("id")})
	w.WriteHeader(http.StatusNoContent)
}

// runSourceNow runs one without waiting for its interval, and answers whether it found nothing or could not start.
func (s *Server) runSourceNow(w http.ResponseWriter, r *http.Request) {
	if s.RunSource == nil {
		writeErr(w, http.StatusNotImplemented, fmt.Errorf("no scheduler wired"))
		return
	}
	created, runErr := s.RunSource(r.PathValue("id"))
	src, err := s.st.SourceByID(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Broadcast("sources", src)
	out := map[string]any{"created": created, "source": src}
	if runErr != nil {
		out["error"] = runErr.Error()
	}
	writeJSON(w, http.StatusOK, out)
}
