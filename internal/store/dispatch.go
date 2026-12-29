package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/rules"
)

// Work handed to another machine. The hub never dials a room: a queued launch waits here until the room it names checks
// in, and goes back in the reply.
//
// Two `atrium room` processes can share one name, so a claim is one conditional update from `queued` to `claimed`. The
// claimant gets a token, and only its holder may report a result.
//
// Once a room reports that it started the item, this row is finished. The card is then in that room's own check-in, and
// is never copied here.

// The states a queued launch moves through. `running` is terminal here: the room started it and tracks it from then on.
const (
	DispatchQueued    = "queued"
	DispatchClaimed   = "claimed"
	DispatchRunning   = "running"
	DispatchFailed    = "failed"
	DispatchCancelled = "cancelled"
)

// MaxDispatchPrompt bounds the instruction a queued launch may carry, which is the whole brief for the session.
const MaxDispatchPrompt = 16000

// MaxOpenPerRoom is how many unfinished items one room may have. It bounds the reply to a check-in.
const MaxOpenPerRoom = 50

// MaxHandout is how many items one check-in may carry away, so a room that was offline does not start its whole queue
// at once.
//
// It is tied to DispatchLease. A room runs its handout one item at a time and bounds each launch at a minute. If the
// lease were shorter than a full batch, the hub would take back an item the room is still starting.
const MaxHandout = 3

// DispatchLease is how long a claim is good for before the hub takes it back, for a room that lost power. It must be
// longer than a full handout takes to run. See MaxHandout.
const DispatchLease = 5 * time.Minute

// MaxDispatchAttempts is how many times one item may be handed out: the first try and one retry. After that the item
// itself is broken, such as a harness that room does not have.
const MaxDispatchAttempts = 2

// Dispatch is one launch queued for another machine.
type Dispatch struct {
	ID string `json:"id"`
	// Room is the name that room reports itself under. It is the whole of the
	// addressing: an item is only ever offered to the room named here.
	Room string `json:"room"`
	// Harness is the runner id as that room knows it. Not checked here, because this hub cannot see that room's rows.
	Harness string `json:"harness"`
	// Cwd is a directory on that room. Usually empty, and the room's own harness row then answers. See
	// docs/fabric/remote-launch.md.
	Cwd    string   `json:"cwd,omitempty"`
	Title  string   `json:"title,omitempty"`
	Prompt string   `json:"prompt,omitempty"`
	Why    string   `json:"why,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	Window string   `json:"window,omitempty"`

	State string `json:"state"`
	// Token is what the claiming room must send back with a result. Never
	// rendered on the board and never returned by `Dispatches`.
	Token    string `json:"-"`
	Attempts int    `json:"attempts"`
	// CardID and CardURL are what the room said it made. A pointer, not a copy:
	// the card lives there.
	CardID  string `json:"card_id,omitempty"`
	CardURL string `json:"card_url,omitempty"`
	// Error is why it did not start, in the room's own words. This is the field
	// the whole refusal path exists to fill in.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// Pointers, so an item that has not been claimed or settled carries no
	// timestamp at all. `omitempty` does nothing for a zero `time.Time`, and a
	// row that says it was claimed on the first of January year one is worse
	// than a row that says nothing.
	ClaimedAt *time.Time `json:"claimed_at,omitempty"`
	SettledAt *time.Time `json:"settled_at,omitempty"`
}

// Open reports whether this item is still going somewhere.
func (d *Dispatch) Open() bool {
	return d.State == DispatchQueued || d.State == DispatchClaimed
}

const dispatchColumns = `id, room, harness, cwd, title, prompt, why, tags, window_name,
	state, token, attempts, card_id, card_url, error, created_at, claimed_at, settled_at`

func scanDispatch(sc interface{ Scan(...any) error }) (*Dispatch, error) {
	var (
		d                         Dispatch
		tags                      string
		created, claimed, settled string
	)
	if err := sc.Scan(&d.ID, &d.Room, &d.Harness, &d.Cwd, &d.Title, &d.Prompt, &d.Why,
		&tags, &d.Window, &d.State, &d.Token, &d.Attempts, &d.CardID, &d.CardURL,
		&d.Error, &created, &claimed, &settled); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(tags, "[]")), &d.Tags); err != nil {
		return nil, err
	}
	var err error
	if d.CreatedAt, err = parseTS(created); err != nil {
		return nil, err
	}
	if strings.TrimSpace(claimed) != "" {
		if at, err := parseTS(claimed); err == nil {
			d.ClaimedAt = &at
		}
	}
	if strings.TrimSpace(settled) != "" {
		if at, err := parseTS(settled); err == nil {
			d.SettledAt = &at
		}
	}
	return &d, nil
}

// QueueDispatch files a launch for another machine.
func (s *Store) QueueDispatch(d Dispatch) (*Dispatch, error) {
	d.Room = strings.TrimSpace(d.Room)
	d.Harness = strings.TrimSpace(d.Harness)
	if d.Room == "" {
		return nil, errors.New("say which room this is for")
	}
	if len(d.Prompt) > MaxDispatchPrompt {
		return nil, fmt.Errorf("that instruction is %d characters and the limit is %d",
			len(d.Prompt), MaxDispatchPrompt)
	}
	tags, err := json.Marshal(orEmptySlice(d.Tags))
	if err != nil {
		return nil, err
	}

	d.ID = newID()
	d.State = DispatchQueued
	// guard halts the store on any error that is not contention. So the full queue is reported through a variable, and
	// the closure returns only what sqlite said.
	open := 0
	err = s.guard(func() error {
		open = 0
		if err := s.db.QueryRow(
			`SELECT COUNT(*) FROM dispatch WHERE room = ? AND state IN (?, ?)`,
			d.Room, DispatchQueued, DispatchClaimed).Scan(&open); err != nil {
			return err
		}
		if open >= MaxOpenPerRoom {
			return nil
		}
		_, err := s.db.Exec(`INSERT INTO dispatch (`+dispatchColumns+`)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			d.ID, d.Room, d.Harness, d.Cwd, d.Title, d.Prompt, d.Why, string(tags),
			d.Window, d.State, "", 0, "", "", "", ts(s.now()), "", "")
		return err
	})
	if err != nil {
		return nil, err
	}
	if open >= MaxOpenPerRoom {
		return nil, fmt.Errorf("%s already has %d items waiting on it. "+
			"clear some before queueing more", d.Room, open)
	}
	return s.Dispatch(d.ID)
}

// Dispatch returns one queued launch.
func (s *Store) Dispatch(id string) (*Dispatch, error) {
	var d *Dispatch
	err := s.guard(func() error {
		row := s.db.QueryRow(`SELECT `+dispatchColumns+` FROM dispatch WHERE id = ?`, id)
		got, err := scanDispatch(row)
		if err != nil {
			return err
		}
		d = got
		return nil
	})
	return d, err
}

// Dispatches lists the queue, newest first.
//
// Tokens are blanked. Nothing above this layer has a reason to see one, and the
// board draws this list.
func (s *Store) Dispatches(room string) ([]*Dispatch, error) {
	var out []*Dispatch
	err := s.guard(func() error {
		out = nil
		q := `SELECT ` + dispatchColumns + ` FROM dispatch`
		args := []any{}
		if strings.TrimSpace(room) != "" {
			q += ` WHERE room = ?`
			args = append(args, strings.TrimSpace(room))
		}
		q += ` ORDER BY created_at DESC`
		rows, err := s.db.Query(q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			d, err := scanDispatch(rows)
			if err != nil {
				return err
			}
			d.Token = ""
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// ClaimDispatches hands the next few items to a room and marks them taken.
//
// The `state = 'queued'` predicate on the update is the exclusion: when two callers read one row, the second update
// changes nothing and the item is left out of that handout.
//
// Each claim gets a fresh token, so the old holder of a reclaimed item can no longer report a result.
func (s *Store) ClaimDispatches(room string, max int) ([]*Dispatch, error) {
	room = strings.TrimSpace(room)
	if room == "" {
		return nil, errors.New("no room to hand work to")
	}
	if max <= 0 || max > MaxHandout {
		max = MaxHandout
	}
	var out []*Dispatch
	err := s.guard(func() error {
		out = nil
		rows, err := s.db.Query(
			`SELECT id FROM dispatch WHERE room = ? AND state = ? ORDER BY created_at ASC LIMIT ?`,
			room, DispatchQueued, max)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, id := range ids {
			token := newID()
			res, err := s.db.Exec(
				`UPDATE dispatch SET state = ?, token = ?, attempts = attempts + 1,
					claimed_at = ? WHERE id = ? AND state = ?`,
				DispatchClaimed, token, ts(s.now()), id, DispatchQueued)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				// Somebody claimed it between the select and here. Not an
				// error, and not this caller's item.
				continue
			}
			row := s.db.QueryRow(`SELECT `+dispatchColumns+` FROM dispatch WHERE id = ?`, id)
			d, err := scanDispatch(row)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return nil
	})
	return out, err
}

// SettleDispatch records what the room did with an item. The token and the `claimed` state are both in the WHERE
// clause, so a result is refused from anybody but the current holder, and for an item that has already finished.
func (s *Store) SettleDispatch(id, token, state, cardID, cardURL, why string) (*Dispatch, error) {
	switch state {
	case DispatchRunning, DispatchFailed:
	default:
		return nil, fmt.Errorf("a room may only report running or failed, not %q", state)
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("a result has to carry the token it was handed")
	}
	var d *Dispatch
	// Refused OUT HERE rather than from inside the closure. See the note in
	// `QueueDispatch`: an error returned to `guard` halts the store, and a
	// result arriving with a stale token is an ordinary thing that happens
	// whenever a claim was taken back.
	took := false
	err := s.guard(func() error {
		took = false
		res, err := s.db.Exec(
			`UPDATE dispatch SET state = ?, card_id = ?, card_url = ?, error = ?,
				settled_at = ?, token = '' WHERE id = ? AND token = ? AND state = ?`,
			state, cardID, cardURL, rules.FirstLine(why), ts(s.now()), id, token, DispatchClaimed)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		took = true
		row := s.db.QueryRow(`SELECT `+dispatchColumns+` FROM dispatch WHERE id = ?`, id)
		got, err := scanDispatch(row)
		if err != nil {
			return err
		}
		got.Token = ""
		d = got
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !took {
		return nil, fmt.Errorf("%s is not yours to report on any more", id)
	}
	return d, nil
}

// CancelDispatch withdraws an item that has not been taken yet. A claimed one is refused, because the hub cannot stop a
// room that is already starting it.
func (s *Store) CancelDispatch(id string) error {
	// Refused out here, not from inside the closure. See `QueueDispatch`.
	took := false
	err := s.guard(func() error {
		took = false
		res, err := s.db.Exec(
			`UPDATE dispatch SET state = ?, settled_at = ?, token = '' WHERE id = ? AND state = ?`,
			DispatchCancelled, ts(s.now()), id, DispatchQueued)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		took = n > 0
		return nil
	})
	if err != nil {
		return err
	}
	if !took {
		return errors.New("that item has already been handed to its room. " +
			"stop it on that machine, not from here")
	}
	return nil
}

// ExpireDispatchClaims takes back items whose room went quiet, and gives up on the ones that have had their retry. It
// returns how many rows moved.
func (s *Store) ExpireDispatchClaims(lease time.Duration) (int, error) {
	if lease <= 0 {
		lease = DispatchLease
	}
	cutoff := ts(s.now().Add(-lease))
	moved := 0
	err := s.guard(func() error {
		moved = 0
		// Back to the queue, once. A new token is minted on the next claim, so
		// the previous holder cannot report on it any more.
		res, err := s.db.Exec(
			`UPDATE dispatch SET state = ?, token = '', claimed_at = ''
				WHERE state = ? AND claimed_at != '' AND claimed_at < ? AND attempts < ?`,
			DispatchQueued, DispatchClaimed, cutoff, MaxDispatchAttempts)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		moved += int(n)

		res, err = s.db.Exec(
			`UPDATE dispatch SET state = ?, token = '', settled_at = ?, error = ?
				WHERE state = ? AND claimed_at != '' AND claimed_at < ? AND attempts >= ?`,
			DispatchFailed, ts(s.now()),
			"handed over twice and never heard back. that room took it and said nothing",
			DispatchClaimed, cutoff, MaxDispatchAttempts)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		moved += int(n)
		return nil
	})
	return moved, err
}

// SweepDispatch deletes settled items older than an age.
//
// Only settled ones. An open item is a promise and ages out through the lease,
// never through here.
func (s *Store) SweepDispatch(age time.Duration) (int, error) {
	if age <= 0 {
		return 0, nil
	}
	n := 0
	err := s.guard(func() error {
		n = 0
		res, err := s.db.Exec(
			`DELETE FROM dispatch WHERE state NOT IN (?, ?) AND settled_at != '' AND settled_at < ?`,
			DispatchQueued, DispatchClaimed, ts(s.now().Add(-age)))
		if err != nil {
			return err
		}
		got, _ := res.RowsAffected()
		n = int(got)
		return nil
	})
	return n, err
}
