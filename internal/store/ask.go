package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/text"
)

// A session saying what it needs, and who it asked. An ask is a row, because a card can have several outstanding.
//
// The task columns `ask`, `ask_at` and `ask_peer` mirror the oldest outstanding ask, for the board, fleet.go and
// `atrium peers`. The table is authoritative and only mirrorAsk writes the columns. The oldest, so that answering what
// is drawn brings up the next question.

// MaxAsk bounds what a session may say it needs: a sentence or two.
const MaxAsk = 500

// MaxOpenAsks bounds how many questions one card may have outstanding, against a model that asks in a loop.
const MaxOpenAsks = 10

// askDropped is what an ask retired by the cap says happened to it. The oldest goes, because the session is stopped on
// the newest. The drop is recorded on the row and in the event log.
const askDropped = "dropped: too many questions outstanding on this card"

// askReplaced is what an open gate says happened to it when the card set a newer one.
const askReplaced = "replaced by a newer gate"

// An Ask is one question a session put to somebody, and whether it was
// answered.
type Ask struct {
	ID     string `json:"id"`
	TaskID string `json:"task_id"`
	Text   string `json:"text"`
	// Peer is the session this was routed to, or empty when it is on the board for a human. One card can wait on
	// both, so each question is answered on its own.
	Peer       string     `json:"peer,omitempty"`
	Verb       string     `json:"verb,omitempty"`
	Stage      string     `json:"stage,omitempty"`
	AskedAt    time.Time  `json:"asked_at"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	// AnsweredBy is who settled it: a peer's wire name, "the operator", "the
	// work finished", or the cap saying it threw this one away.
	AnsweredBy string `json:"answered_by,omitempty"`
}

// Outstanding reports whether anybody still owes this question an answer.
func (a *Ask) Outstanding() bool { return a.AnsweredAt == nil }

// AddAsk records a question, and returns the row it wrote. A long one is truncated and not refused, because a refusal
// makes an agent retry. An empty peer means the question is on the board for a human.
func (s *Store) AddAsk(taskID, text, peer string) (*Ask, error) {
	return s.AddGate(taskID, text, peer, "", "")
}

// GateVerbs are the verbs a gate may ask the human for.
var GateVerbs = []string{"answer", "approve", "try", "sign", "unblock"}

// AddGate is AddAsk with the verb waiting on the human and the stage it waits at. A gate replaces the card's earlier
// open gates, because atrium cannot see one that was answered in the terminal.
func (s *Store) AddGate(taskID, text, peer, verb, stage string) (*Ask, error) {
	text = truncateAsk(strings.TrimSpace(text))
	if text == "" {
		// Nothing to record. Refusing here would be the store deciding what an
		// endpoint should have validated, and `handleHelp` already does.
		return nil, fmt.Errorf("an ask needs some text")
	}
	a := &Ask{
		ID: newID(), TaskID: taskID, Text: text,
		Peer: strings.TrimSpace(peer), AskedAt: s.now(),
		Verb: strings.ToLower(strings.TrimSpace(verb)), Stage: truncateStage(strings.TrimSpace(stage)),
	}
	err := s.guard(func() error {
		if a.Verb != "" {
			if _, err := s.db.Exec(
				`UPDATE ask SET answered_at = ?, answered_by = ? WHERE task_id = ? AND answered_at = '' AND verb != ''`,
				ts(a.AskedAt), askReplaced, taskID); err != nil {
				return err
			}
		}
		if err := s.enforceAskCap(taskID); err != nil {
			return err
		}
		if _, err := s.db.Exec(
			`INSERT INTO ask (id, task_id, text, peer, asked_at, answered_at, answered_by, verb, stage)
			 VALUES (?,?,?,?,?,'','',?,?)`,
			a.ID, a.TaskID, a.Text, a.Peer, ts(a.AskedAt), a.Verb, a.Stage); err != nil {
			return err
		}
		if _, err := s.db.Exec(
			`UPDATE task SET last_activity_at = ? WHERE id = ?`, ts(s.now()), taskID); err != nil {
			return err
		}
		return s.mirrorAsk(taskID)
	})
	if err != nil {
		return nil, err
	}
	return a, nil
}

// enforceAskCap retires the oldest outstanding asks until there is room for
// one more. Runs inside AddAsk's guard, so it uses the connection directly.
func (s *Store) enforceAskCap(taskID string) error {
	open, err := s.readAsks(taskID, true)
	if err != nil {
		return err
	}
	for i := 0; i <= len(open)-MaxOpenAsks; i++ {
		if _, err := s.db.Exec(
			`UPDATE ask SET answered_at = ?, answered_by = ? WHERE id = ?`,
			ts(s.now()), askDropped, open[i].ID); err != nil {
			return err
		}
		if err := s.appendEvent(taskID, EventSubmitted, map[string]any{
			"kind": "ask-dropped", "ask": open[i].Text, "peer": open[i].Peer,
			"why": askDropped,
		}); err != nil {
			return err
		}
	}
	return nil
}

// OpenAsks returns the questions nobody has answered, oldest first.
//
// Oldest first because that is the order they should be answered in, and
// because the first element is what the mirrored columns hold.
func (s *Store) OpenAsks(taskID string) ([]*Ask, error) {
	var out []*Ask
	err := s.guard(func() error {
		var err error
		out, err = s.readAsks(taskID, true)
		return err
	})
	return out, err
}

// AllAsks returns every question this card ever asked, oldest first, answered
// ones included. What the board needs to show a history rather than a state.
func (s *Store) AllAsks(taskID string) ([]*Ask, error) {
	var out []*Ask
	err := s.guard(func() error {
		var err error
		out, err = s.readAsks(taskID, false)
		return err
	})
	return out, err
}

func (s *Store) readAsks(taskID string, openOnly bool) ([]*Ask, error) {
	q := `SELECT id, task_id, text, peer, asked_at, answered_at, answered_by, verb, stage
	      FROM ask WHERE task_id = ?`
	if openOnly {
		q += ` AND answered_at = ''`
	}
	// Ordered by id as well as time, because `now()` is truncated to the
	// millisecond and two asks in the same tick would otherwise come back in
	// whatever order sqlite felt like. The ids are UUIDv7, so they order the
	// same way the clock does.
	q += ` ORDER BY asked_at ASC, id ASC`
	rows, err := s.db.Query(q, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Ask
	for rows.Next() {
		var (
			a               Ask
			asked, answered string
		)
		if err := rows.Scan(&a.ID, &a.TaskID, &a.Text, &a.Peer, &asked, &answered,
			&a.AnsweredBy, &a.Verb, &a.Stage); err != nil {
			return nil, err
		}
		if a.AskedAt, err = parseTS(asked); err != nil {
			return nil, fmt.Errorf("ask %s asked_at: %w", a.ID, err)
		}
		if answered != "" {
			at, err := parseTS(answered)
			if err != nil {
				return nil, fmt.Errorf("ask %s answered_at: %w", a.ID, err)
			}
			a.AnsweredAt = &at
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// OpenAskCounts returns how many questions are outstanding per card, so the
// board can draw a count without a query per card. Shaped like
// UndeliveredCounts, which answers the same question for messages.
func (s *Store) OpenAskCounts() (map[string]int, error) {
	out := map[string]int{}
	err := s.guard(func() error {
		rows, err := s.db.Query(
			`SELECT task_id, COUNT(*) FROM ask WHERE answered_at = '' GROUP BY task_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id string
				n  int
			)
			if err := rows.Scan(&id, &n); err != nil {
				return err
			}
			out[id] = n
		}
		return rows.Err()
	})
	return out, err
}

// AnswerAsksFrom settles the questions a card routed to one named peer, and returns what it settled. Questions for a
// human stay open.
func (s *Store) AnswerAsksFrom(taskID, peer, by string) ([]*Ask, error) {
	return s.answerMatching(taskID, by, func(a *Ask) bool { return a.Peer == peer })
}

// ClearGates settles the card's open gates and nothing else, for a session that saw the human answer in the terminal.
func (s *Store) ClearGates(taskID, by string) ([]*Ask, error) {
	return s.answerMatching(taskID, by, func(a *Ask) bool { return a.Verb != "" })
}

// AnswerAllAsks settles everything outstanding on a card: the operator said something to it, or the session declared
// its work over.
func (s *Store) AnswerAllAsks(taskID, by string) ([]*Ask, error) {
	return s.answerMatching(taskID, by, func(*Ask) bool { return true })
}

func (s *Store) answerMatching(taskID, by string, match func(*Ask) bool) ([]*Ask, error) {
	var settled []*Ask
	err := s.guard(func() error {
		settled = nil
		open, err := s.readAsks(taskID, true)
		if err != nil {
			return err
		}
		at := ts(s.now())
		for _, a := range open {
			if !match(a) {
				continue
			}
			if _, err := s.db.Exec(
				`UPDATE ask SET answered_at = ?, answered_by = ? WHERE id = ?`,
				at, by, a.ID); err != nil {
				return err
			}
			settled = append(settled, a)
		}
		if len(settled) == 0 {
			return nil
		}
		return s.mirrorAsk(taskID)
	})
	return settled, err
}

// mirrorAsk rewrites the `ask`, `ask_at` and `ask_peer` columns from the table. Everything that changes an ask calls it
// inside a guard, and nothing else writes those columns. An open gate is drawn ahead of an older plain ask.
func (s *Store) mirrorAsk(taskID string) error {
	var text, at, peer, verb, stage string
	err := s.db.QueryRow(
		`SELECT text, asked_at, peer, verb, stage FROM ask
		 WHERE task_id = ? AND answered_at = '' ORDER BY verb = '', asked_at ASC, id ASC LIMIT 1`,
		taskID).Scan(&text, &at, &peer, &verb, &stage)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == sql.ErrNoRows {
		// Nothing outstanding means nobody owes it an answer, so the peer goes
		// too. Leaving it behind is how a card ends up naming a session that
		// answered it an hour ago.
		text, at, peer, verb, stage = "", "", "", "", ""
	}
	_, err = s.db.Exec(
		`UPDATE task SET ask = ?, ask_at = ?, ask_peer = ?, ask_verb = ?, ask_stage = ? WHERE id = ?`,
		text, at, peer, verb, stage, taskID)
	return err
}

// truncateStage bounds a gate's stage name, which is a word or two.
func truncateStage(stage string) string {
	return text.CutBytes(stage, 40)
}

// truncateAsk cuts on a rune boundary, so truncating never leaves invalid
// UTF-8 in a field the board renders.
func truncateAsk(ask string) string { return truncateAt(ask, MaxAsk) }

// truncateQuestion is truncateAsk for an open question, which is longer.
func truncateQuestion(q string) string { return truncateAt(q, MaxQuestion) }

func truncateAt(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return strings.TrimSpace(text.CutBytes(s, max)) + "..."
}

// Asking reports whether this card has a question nobody has answered.
func (t *Task) Asking() bool { return strings.TrimSpace(t.Ask) != "" }

// AskedAPeer reports whether the question the card draws went to another session and not to a human.
func (t *Task) AskedAPeer() bool { return t.Asking() && t.AskPeer != "" }

// OpenAskCount is OpenAskCounts for ONE card, for the event that publishes it.
func (s *Store) OpenAskCount(taskID string) (int, error) {
	n := 0
	err := s.guard(func() error {
		return s.db.QueryRow(`SELECT COUNT(*) FROM ask WHERE answered_at = '' AND task_id = ?`, taskID).Scan(&n)
	})
	return n, err
}
