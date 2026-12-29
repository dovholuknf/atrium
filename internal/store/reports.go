package store

import (
	"encoding/json"
	"time"
)

// What a session last said about itself, read back off the event log. It is one query for the whole board, run when a
// person types a command.

// reportWindow is how far back a report is read. It also keeps the scan off the whole history.
const reportWindow = 7 * 24 * time.Hour

// reportScan bounds the rows read, whatever the window holds. Newest first, so the oldest are dropped.
const reportScan = 5000

// Report kinds. These are the `kind` written into the event payload.
const (
	// ReportFinished is `atrium finish`: the work is over and there may be a
	// recap on the card saying what it was.
	ReportFinished = "finished"
	// ReportAsked is `atrium ask`: a question, which the card carries in
	// `why`. Blocked says whether the session stopped to wait for the answer.
	ReportAsked = "asked"
)

// AgentReport is the last thing a session said about itself.
type AgentReport struct {
	// Kind is ReportFinished or ReportAsked.
	Kind string `json:"kind"`
	// Ask is the question, on a ReportAsked. Present on the card as `why` too,
	// and carried here so a reader can tell an agent's question from a `why`
	// the operator typed.
	Ask string `json:"ask,omitempty"`
	// Blocked is whether the session stopped. `atrium ask --continue` is a
	// question from a session that is carrying on, and that is a different
	// amount of hurry.
	Blocked bool `json:"blocked,omitempty"`
	// At is when it was said.
	At time.Time `json:"at"`
}

// eventPayload is the shape both writers use. Fields not on a given kind stay
// at their zero value.
type eventPayload struct {
	By      string `json:"by"`
	Kind    string `json:"kind"`
	Ask     string `json:"ask"`
	Blocked bool   `json:"blocked"`
}

// LatestAgentReports returns the newest report per card, for cards that made one. Events that are not an agent
// reporting, or whose payload does not parse, are skipped.
func (s *Store) LatestAgentReports() (map[string]AgentReport, error) {
	out := map[string]AgentReport{}
	err := s.guard(func() error {
		rows, err := s.db.Query(
			`SELECT task_id, at, payload FROM event
			 WHERE kind = ? AND at >= ?
			 ORDER BY at DESC, id DESC LIMIT ?`,
			EventSubmitted, ts(s.now().Add(-reportWindow)), reportScan)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var taskID, at, pay string
			if err := rows.Scan(&taskID, &at, &pay); err != nil {
				return err
			}
			if _, seen := out[taskID]; seen {
				continue
			}
			var p eventPayload
			if err := json.Unmarshal([]byte(pay), &p); err != nil {
				continue
			}
			if p.By != "agent" {
				continue
			}
			if p.Kind != ReportFinished && p.Kind != ReportAsked {
				continue
			}
			when, err := parseTS(at)
			if err != nil {
				continue
			}
			out[taskID] = AgentReport{
				Kind: p.Kind, Ask: p.Ask, Blocked: p.Blocked, At: when,
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
