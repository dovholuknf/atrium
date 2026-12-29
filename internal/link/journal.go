package link

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/journal"
)

// serveJournal answers GET /_hub/journal?mode=yesterday|today|week with the two reports. It is behind the board's
// `journal` experimental flag while new.
func (p *Proxy) serveJournal(w http.ResponseWriter, r *http.Request) {
	st := p.backlogStore()
	if st == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
	}
	if r.Method != http.MethodGet {
		fail(http.StatusMethodNotAllowed, "that has to be a GET")
		return
	}
	raw, err := st.HubSetting(boardflags.Setting)
	if err != nil {
		fail(http.StatusServiceUnavailable, "the hub could not read its store just now")
		return
	}
	if !boardflags.Read(raw).Flags["journal"] {
		fail(http.StatusForbidden, "the journal is experimental: switch on the journal flag in Experimental")
		return
	}
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = journal.Today
	}
	now := time.Now()
	from, to, err := journal.Window(mode, now)
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	entries, err := st.JournalEntries(from, to)
	if err == nil {
		var cards []hubstore.JournalCard
		cards, err = st.JournalCards()
		if err == nil {
			var reports map[string]string
			if reports, err = journal.Build(mode, now, entries, cards); err == nil {
				_ = json.NewEncoder(w).Encode(map[string]any{"mode": mode, "reports": reports, "park": journal.Parks(now, cards)})
				return
			}
		}
	}
	fail(http.StatusServiceUnavailable, "the hub could not build the journal just now")
}
