package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

// THE TRASH: terminate on the board puts a card there instead of deleting. A trashed card is a keep close (the session
// stops, the folder, branch and hub branch stay where they are) carrying atrium:trashed:<day>. Nothing moves, so
// restoring is taking the tags off and pausing the card, and the card can be resumed in its own folder.
//
//	POST /v1/tasks/{id}/restore     a trashed card back, paused
//
// The trash empties by itself TrashDays after the day it went in: EmptyTrash runs the usual close that frees the folder
// and branches, and a worktree holding work nowhere else is KEPT, as a reclaim keeps it. "Skip the trash" is a plain
// close and never comes here.

// TrashTagPrefix starts the tag a trashed card wears, followed by the day it went in (2006-01-02).
const TrashTagPrefix = "atrium:trashed:"

// TrashDays is how long a card stays in the trash.
const TrashDays = 7

func trashedOn(tags []string) (time.Time, bool) {
	for _, g := range tags {
		if day, ok := strings.CutPrefix(g, TrashTagPrefix); ok {
			d, err := time.Parse("2006-01-02", day)
			return d, err == nil
		}
	}
	return time.Time{}, false
}

func withoutTrashTag(tags []string) []string {
	return slices.DeleteFunc(slices.Clone(tags), func(g string) bool { return strings.HasPrefix(g, TrashTagPrefix) })
}

// POST /v1/tasks/{id}/restore
func (s *Server) postRestore(w http.ResponseWriter, r *http.Request) {
	t, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if _, ok := trashedOn(t.Tags); !ok {
		prError(w, http.StatusConflict, "not_trashed", "that card is not in the trash", nil)
		return
	}
	tags := slices.DeleteFunc(withoutTrashTag(t.Tags), func(g string) bool { return g == ClosedTag })
	if err := s.st.SetTags(t.ID, tags); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.st.SetStatusBecause(t.ID, store.StatusPaused, "restored from the trash"); err != nil {
		s.fail(w, err)
		return
	}
	if nt, err := s.st.Get(t.ID); err == nil {
		s.PublishTask(nt)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// EmptyTrash closes for real every card that has been in the trash TrashDays.
func (s *Server) EmptyTrash(ctx context.Context) {
	all, err := s.st.List()
	if err != nil {
		log.Printf("[atrium api] trash: %v", err)
		return
	}
	for _, t := range all {
		day, ok := trashedOn(t.Tags)
		if !ok || time.Now().Before(day.AddDate(0, 0, TrashDays)) {
			continue
		}
		if err := s.st.SetTags(t.ID, withoutTrashTag(t.Tags)); err != nil {
			log.Printf("[atrium api] trash %s: %v", logLine(t.ID), err)
			continue
		}
		s.reclaimInventory(ctx, t)
	}
}

// trashedBy is the `by` of the notified event that says what a trash took, who asked and how.
const trashedBy = "card-trashed"

type trashRecord struct {
	By       string `json:"by"`
	Who      string `json:"who"`
	How      string `json:"how"`
	Worktree string `json:"worktree,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Bytes    int64  `json:"bytes"`
	Items    int    `json:"items"`
}

// recordTrashed writes what went to the trash, so the trash view can say what, how and by whom.
func (s *Server) recordTrashed(t *store.Task, pv *closePreview) {
	rec := trashRecord{By: trashedBy, Who: strings.TrimSpace(pv.by), How: "terminate", Worktree: t.Worktree,
		Branch: t.Branch, Bytes: pv.DiskBytes, Items: len(pv.Items)}
	if rec.Who == "" {
		rec.Who = "user"
	}
	if err := s.st.AppendEvent(t.ID, store.EventNotified, rec); err != nil {
		log.Printf("[atrium api] trash %s: the event: %v", logLine(t.ID), err)
	}
}

type trashItem struct {
	Card      string    `json:"card"`
	Title     string    `json:"title"`
	At        time.Time `json:"at"`
	Expires   time.Time `json:"expires"`
	Who       string    `json:"who"`
	How       string    `json:"how"`
	Worktree  string    `json:"worktree,omitempty"`
	Branch    string    `json:"branch,omitempty"`
	Bytes     int64     `json:"bytes"`
	Resources int       `json:"resources"`
}

// GET /v1/trash: the trashed cards, newest first.
func (s *Server) getTrash(w http.ResponseWriter, r *http.Request) {
	all, err := s.st.List()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := []trashItem{}
	for _, t := range all {
		day, ok := trashedOn(t.Tags)
		if !ok {
			continue
		}
		it := trashItem{Card: t.ID, Title: t.DisplayTitle(), At: day, Who: "user", How: "terminate",
			Worktree: t.Worktree, Branch: t.Branch, Bytes: -1}
		if evs, err := s.st.Events(t.ID, 0); err == nil {
			for _, e := range evs {
				var p trashRecord
				if e.Kind == store.EventNotified && json.Unmarshal(e.Payload, &p) == nil && p.By == trashedBy {
					it.At, it.Who, it.How, it.Bytes, it.Resources = e.At, p.Who, p.How, p.Bytes, p.Items
				}
			}
		}
		it.Expires = day.AddDate(0, 0, TrashDays)
		out = append(out, it)
	}
	slices.SortFunc(out, func(a, b trashItem) int { return b.At.Compare(a.At) })
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "days": TrashDays})
}

// POST /v1/trash/{id}/delete: empty one card now, the way the expiry does.
func (s *Server) postTrashDelete(w http.ResponseWriter, r *http.Request) {
	t, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if _, ok := trashedOn(t.Tags); !ok {
		prError(w, http.StatusConflict, "not_trashed", "that card is not in the trash", nil)
		return
	}
	if err := s.st.SetTags(t.ID, withoutTrashTag(t.Tags)); err != nil {
		s.fail(w, err)
		return
	}
	s.reclaimInventory(r.Context(), t)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// EmptyTrashEvery empties the expired trash on a period until ctx ends.
func (s *Server) EmptyTrashEvery(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.EmptyTrash(ctx)
		}
	}
}
