package hubstore

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"
)

// THE JOURNAL: what happened to each card, kept by the hub. A room announces its cards and the hub diffs them against
// the state it last saw, so no room sends anything new. The first announcement of a room only seeds, so turning this
// on does not write a week of history as today.

// Journal entry kinds and card states.
const (
	JournalMade     = "made"
	JournalFinished = "finished"
	JournalClosed   = "closed"
	JournalPaused   = "paused"
	JournalParked   = "parked"
	JournalAsked    = "asked"
	JournalAnswered = "answered"
	JournalMerged   = "merged"
	JournalItemNew  = "item-filed"
	JournalItemDone = "item-done"
	JournalItemDrop = "item-dropped"

	JournalStateOpen = "open"
)

// JournalEntry is one dated thing that happened to a card.
type JournalEntry struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Room  string    `json:"room"`
	Card  string    `json:"card"`
	Kind  string    `json:"kind"`
	Title string    `json:"title"`
	Org   string    `json:"org"`
	Repo  string    `json:"repo"`
	Text  string    `json:"text"`
}

// JournalCard is what the hub last saw of a card, for the rules that look at how long it has sat.
type JournalCard struct {
	Room      string    `json:"room"`
	Card      string    `json:"card"`
	State     string    `json:"state"`
	Status    string    `json:"status"`
	Title     string    `json:"title"`
	Org       string    `json:"org"`
	Repo      string    `json:"repo"`
	Recap     string    `json:"recap"`
	Questions int       `json:"questions"`
	StateAt   time.Time `json:"state_at"`
	ActiveAt  time.Time `json:"active_at"`
	CreatedAt time.Time `json:"created_at"`
}

type journalPayload struct {
	Title      string `json:"title"`
	Status     string `json:"status"`
	Org        string `json:"org"`
	Repo       string `json:"repo"`
	Origin     string `json:"origin"`
	Recap      string `json:"recap"`
	ParkedAt   string `json:"parked_at"`
	ArchivedAt string `json:"archived_at"`
	ReportSHA  string `json:"report_sha"`
	CreatedAt  string `json:"created_at"`
	Activity   string `json:"last_activity_at"`
	Seen       *struct {
		OpenQuestions []string `json:"open_questions"`
	} `json:"seen"`
}

// RepoOwner reads the org and repo from a git remote URL, `git@host:org/repo.git` or `https://host/org/repo`.
func RepoOwner(origin string) (org, repo string) {
	o := strings.TrimSuffix(strings.TrimSpace(origin), "/")
	o = strings.TrimSuffix(o, ".git")
	if i := strings.Index(o, "://"); i >= 0 {
		o = o[i+3:]
		if j := strings.Index(o, "/"); j >= 0 {
			o = o[j+1:]
		}
	} else if i := strings.Index(o, ":"); i >= 0 {
		o = o[i+1:]
	}
	parts := strings.Split(o, "/")
	if len(parts) < 2 {
		return "", ""
	}
	return strings.ToLower(parts[len(parts)-2]), parts[len(parts)-1]
}

func journalView(room, id, status string, raw json.RawMessage) (JournalCard, bool) {
	var p journalPayload
	if json.Unmarshal(raw, &p) != nil {
		return JournalCard{}, false
	}
	c := JournalCard{Room: room, Card: id, Status: status, Title: p.Title, Recap: p.Recap, State: JournalStateOpen}
	if c.Status == "" {
		c.Status = p.Status
	}
	c.Org, c.Repo = RepoOwner(p.Origin)
	if c.Org == "" {
		c.Org = strings.ToLower(p.Org)
	}
	if c.Repo == "" {
		c.Repo = path.Base(strings.ReplaceAll(p.Repo, "\\", "/"))
	}
	if p.Seen != nil {
		c.Questions = len(p.Seen.OpenQuestions)
	}
	switch {
	case c.Status == "done" || p.ReportSHA != "":
		c.State = JournalFinished
	case p.ArchivedAt != "":
		c.State = JournalClosed
	case p.ParkedAt != "":
		c.State = JournalParked
	case c.Status == "paused":
		c.State = JournalPaused
	}
	if t, err := time.Parse(time.RFC3339, p.CreatedAt); err == nil {
		c.CreatedAt = t
	}
	if t, err := time.Parse(time.RFC3339, p.Activity); err == nil {
		c.ActiveAt = t
	}
	return c, true
}

// journalNote adds one entry for something the hub itself did. It is best effort and bypasses `guard` on purpose: a
// journal row that fails to write must never halt the hub or fail the item, merge or ask it describes.
func (s *Store) journalNote(room, card, kind, title, org, repo, text string) {
	_, _ = s.db.Exec(`INSERT INTO journal_entry (id, at, room, card, kind, title, org, repo, text)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, newID(), ts(s.now()), room, card, kind, title, org, repo, text)
}

// JournalObserve diffs a room's announced cards against what the journal last saw and writes an entry per change.
func (s *Store) JournalObserve(room string, cards []Card) error {
	now := s.now()
	return s.tx(func(t *sql.Tx) error {
		had := map[string]string{}
		hadQ := map[string]int{}
		rows, err := t.Query(`SELECT card, state, questions FROM journal_card WHERE room = ?`, room)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, st string
			var q int
			if err := rows.Scan(&id, &st, &q); err != nil {
				rows.Close()
				return err
			}
			had[id], hadQ[id] = st, q
		}
		rows.Close()
		seed := len(had) == 0
		for _, c := range cards {
			v, ok := journalView(room, c.ID, c.Status, c.Payload)
			if !ok {
				continue
			}
			prev, known := had[c.ID]
			if known && !seed && (v.Questions > 0) != (hadQ[c.ID] > 0) {
				kind, text := JournalAsked, fmt.Sprintf("%d open", v.Questions)
				if v.Questions == 0 {
					kind, text = JournalAnswered, ""
				}
				if _, err := t.Exec(`INSERT INTO journal_entry (id, at, room, card, kind, title, org, repo, text)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					newID(), ts(now), room, c.ID, kind, v.Title, v.Org, v.Repo, text); err != nil {
					return err
				}
			}
			if known && prev == v.State {
				if _, err := t.Exec(`UPDATE journal_card SET title = ?, recap = ?, questions = ?, active_at = ?, status = ?
					WHERE room = ? AND card = ?`,
					v.Title, v.Recap, v.Questions, ts(v.ActiveAt), v.Status, room, c.ID); err != nil {
					return err
				}
				continue
			}
			var kind string
			switch {
			case !known && !seed:
				kind = JournalMade
			case v.State != JournalStateOpen:
				kind = v.State
			}
			if kind != "" && prev != JournalFinished {
				text := ""
				if kind == JournalFinished {
					text = v.Recap
				}
				if _, err := t.Exec(`INSERT INTO journal_entry (id, at, room, card, kind, title, org, repo, text)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					newID(), ts(now), room, c.ID, kind, v.Title, v.Org, v.Repo, text); err != nil {
					return err
				}
			}
			if _, err := t.Exec(`INSERT INTO journal_card (room, card, state, status, title, org, repo, recap, questions,
				state_at, active_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (room, card) DO UPDATE SET state = excluded.state, status = excluded.status,
				title = excluded.title, org = excluded.org, repo = excluded.repo, recap = excluded.recap,
				questions = excluded.questions, state_at = excluded.state_at, active_at = excluded.active_at`,
				room, c.ID, v.State, v.Status, v.Title, v.Org, v.Repo, v.Recap, v.Questions, ts(now), ts(v.ActiveAt),
				ts(v.CreatedAt)); err != nil {
				return err
			}
		}
		return nil
	})
}

// JournalEntries is the entries from `from` up to `to`, oldest first.
func (s *Store) JournalEntries(from, to time.Time) ([]JournalEntry, error) {
	var out []JournalEntry
	err := s.guard(func() error {
		out = out[:0]
		rows, err := s.db.Query(`SELECT id, at, room, card, kind, title, org, repo, text FROM journal_entry
			WHERE at >= ? AND at < ? ORDER BY at, id`, ts(from), ts(to))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e JournalEntry
			var at string
			if err := rows.Scan(&e.ID, &at, &e.Room, &e.Card, &e.Kind, &e.Title, &e.Org, &e.Repo, &e.Text); err != nil {
				return err
			}
			if t := parseOrNil(at); t != nil {
				e.At = *t
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

// JournalCards is every card the journal has seen.
func (s *Store) JournalCards() ([]JournalCard, error) {
	var out []JournalCard
	err := s.guard(func() error {
		out = out[:0]
		rows, err := s.db.Query(`SELECT room, card, state, status, title, org, repo, recap, questions, state_at, active_at,
			created_at FROM journal_card ORDER BY room, card`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c JournalCard
			var st, ac, cr string
			if err := rows.Scan(&c.Room, &c.Card, &c.State, &c.Status, &c.Title, &c.Org, &c.Repo, &c.Recap, &c.Questions,
				&st, &ac, &cr); err != nil {
				return err
			}
			for _, x := range []struct {
				s string
				d *time.Time
			}{{st, &c.StateAt}, {ac, &c.ActiveAt}, {cr, &c.CreatedAt}} {
				if t := parseOrNil(x.s); t != nil {
					*x.d = *t
				}
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}
