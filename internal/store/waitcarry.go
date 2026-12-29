package store

import "time"

// A card that goes dead or done while it waits keeps that wait here, so a deploy or a reopen does not start a new wait
// and ring again. The carried wait stays until a person speaks to the card or a peer sends it work (ClearCarriedWait),
// so the resume turn's own end gets it too.

func carryWaitOn(q querier, id string, since time.Time) error {
	_, err := q.Exec(`INSERT INTO waiting_carry (task_id, since) VALUES (?, ?)
		ON CONFLICT(task_id) DO UPDATE SET since = excluded.since`, id, ts(since))
	return err
}

func carriedWaitOn(q querier, id string) (string, bool) {
	var since string
	if err := q.QueryRow(`SELECT since FROM waiting_carry WHERE task_id = ?`, id).Scan(&since); err != nil || since == "" {
		return "", false
	}
	return since, true
}

// ClearCarriedWait forgets a card's carried wait, because somebody said something to it and its next wait is new.
func (s *Store) ClearCarriedWait(id string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`DELETE FROM waiting_carry WHERE task_id = ?`, id)
		return err
	})
}
