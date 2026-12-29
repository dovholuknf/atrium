package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"strings"
)

// The inbox: work that has no session yet, as a card in `backlog`. Whoever posts an item did the reading, and atrium
// never interprets a `source`. See docs/runtime/intake-design.md.

// IntakeItem is one piece of work somebody found, normalized.
//
// Everything here is a fact about the item. Nothing here is a fact about
// atrium, which is what keeps a source from having to know how a card works.
type IntakeItem struct {
	// Source is the system this came from. Required, lowercased.
	Source string `json:"source"`
	// ExternalID is that system's own identifier. Required.
	ExternalID string `json:"external_id"`
	// URL is the way back to the thing itself.
	URL string `json:"url"`
	// Title is what to call the card. Falls back to source and identifier.
	Title string `json:"title"`
	// Why is the one line a human reads later. For a support case it must say nothing a customer said, because the
	// database is not encrypted. See docs/runtime/intake-design.md.
	Why string `json:"why"`
	// Tags are what to call this work. The link between a support case and the
	// engineering cards it spawns is a shared tag and nothing else.
	Tags []string `json:"tags"`
	// SuggestedCwd is where the work would happen. It may not exist yet, and
	// for a support case there may be no answer at all, which is precisely why
	// an offered card can exist without one.
	SuggestedCwd string `json:"suggested_cwd"`
	// Prompt is the first instruction whoever starts this should get.
	Prompt string `json:"prompt"`
	// Runner names the harness to start, if the source has an opinion.
	Runner string `json:"runner"`
}

// SafeURL keeps an `http` or `https` link and answers empty for anything else, and the card then shows the identifier
// as text. The url comes from a source's script, and HTML escaping does not stop a `javascript:` one.
func SafeURL(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	u, err := neturl.Parse(value)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return value
	}
	return ""
}

// IntakeKey is the canonical deduplication key for an item. The source folds case. The identifier does not, because in
// some trackers `AbC` and `abc` are different tickets.
//
// The unit separator cannot occur in either half, so `a` + `b:c` and `a:b` + `c` cannot collide.
func IntakeKey(source, externalID string) string {
	source = strings.ToLower(strings.TrimSpace(source))
	externalID = strings.TrimSpace(externalID)
	if source == "" || externalID == "" {
		return ""
	}
	return source + "\x1f" + externalID
}

// Normalize trims an item and reports whether it can be keyed. Both halves of the key are required, or a source would
// raise the same work on every tick.
func (it *IntakeItem) Normalize() error {
	it.Source = strings.ToLower(strings.TrimSpace(it.Source))
	it.ExternalID = strings.TrimSpace(it.ExternalID)
	it.URL = SafeURL(it.URL)
	it.Title = strings.TrimSpace(it.Title)
	it.Why = strings.TrimSpace(it.Why)
	it.SuggestedCwd = strings.TrimSpace(it.SuggestedCwd)
	it.Prompt = strings.TrimSpace(it.Prompt)
	it.Runner = strings.TrimSpace(it.Runner)

	if it.Source == "" {
		return errors.New("an intake item needs a source, so it can be told apart from another tracker's")
	}
	if it.ExternalID == "" {
		return errors.New("an intake item needs the identifier its own system uses, " +
			"or the same work arrives again on every tick")
	}
	if it.Title == "" {
		it.Title = it.Source + " " + it.ExternalID
	}
	it.Tags = NormalizeTags(it.Tags)
	return nil
}

// Offer records an item as a card with no runner, or returns the card that already carries it. The second return value
// is whether this call created it, so a source can post everything it sees on every tick.
//
// A card already started, finished or archived also answers as known, so swept work does not come back.
func (s *Store) Offer(item IntakeItem) (*Task, bool, error) {
	if err := item.Normalize(); err != nil {
		return nil, false, err
	}
	key := IntakeKey(item.Source, item.ExternalID)

	var (
		task    *Task
		created bool
	)
	err := s.guard(func() error {
		task, created = nil, false

		// Checked and inserted inside one guarded call. The store holds a
		// single connection, so this is serialized against every other writer
		// and two ticks arriving together cannot both find nothing.
		existing, err := s.getBy(`intake_key = ?`, key)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if existing != nil {
			task = existing
			// An item that has changed rewrites the card it already has, and only while that card is in the inbox. A
			// started card is one the operator is working in.
			if existing.Status == StatusBacklog {
				if err := s.refreshOffered(existing, item); err != nil {
					return err
				}
			}
			return nil
		}

		rank, err := s.topRank(StatusBacklog)
		if err != nil {
			return err
		}
		n := s.now()
		t := &Task{
			ID: newID(), Title: item.Title, Why: item.Why,
			Worktree: item.SuggestedCwd, Runner: item.Runner,
			Status: StatusBacklog, CreatedAt: n, LastActivityAt: n,
			Overrides: map[string]string{}, Rank: rank, Tags: item.Tags,
			ExternalID: item.ExternalID, Source: item.Source, URL: item.URL,
			Prompt: item.Prompt, IntakeKey: key,
		}
		if err := s.insertTask(t); err != nil {
			return err
		}
		if err := s.appendEvent(t.ID, EventCreated, map[string]any{
			"offered": map[string]any{
				"source": item.Source, "external_id": item.ExternalID, "url": item.URL,
			},
		}); err != nil {
			return err
		}
		task, created = t, true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return task, created, nil
}

// refreshOffered brings a card in the inbox up to date with the item that raised it. It runs inside `Offer`'s guarded
// block, so it uses the connection directly.
//
// An empty incoming field leaves what was there, because the operator may have edited the prompt (`SetPrompt`).
func (s *Store) refreshOffered(t *Task, item IntakeItem) error {
	title := orKeep(item.Title, t.Title)
	why := orKeep(item.Why, t.Why)
	prompt := orKeep(item.Prompt, t.Prompt)
	url := orKeep(item.URL, t.URL)
	ext := orKeep(item.ExternalID, t.ExternalID)
	tags := t.Tags
	if len(item.Tags) > 0 {
		tags = item.Tags
	}
	raw, err := json.Marshal(orEmptyTags(tags))
	if err != nil {
		return err
	}
	// Nothing to say is the common case: a source posts everything it can see
	// on every tick and almost all of it is unchanged. A write here would
	// touch `last_activity_at` on every card in the inbox on every tick, which
	// is the age the board sorts and draws.
	if title == t.Title && why == t.Why && prompt == t.Prompt &&
		url == t.URL && ext == t.ExternalID && sameTags(tags, t.Tags) {
		return nil
	}
	if _, err := s.db.Exec(`UPDATE task SET title = ?, why = ?, prompt = ?, url = ?,
		external_id = ?, tags = ?, last_activity_at = ? WHERE id = ?`,
		title, why, prompt, url, ext, string(raw), ts(s.now()), t.ID); err != nil {
		return err
	}
	t.Title, t.Why, t.Prompt, t.URL, t.ExternalID, t.Tags = title, why, prompt, url, ext, tags
	return nil
}

// ByIntakeKey is the card carrying a deduplication key, or nil when none does.
func (s *Store) ByIntakeKey(key string) (*Task, error) {
	if key == "" {
		return nil, nil
	}
	var t *Task
	err := s.guard(func() error {
		t = nil
		got, err := s.getBy(`intake_key = ?`, key)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		t = got
		return nil
	})
	return t, err
}

// ReleaseIntakeKey stops one card holding its deduplication key, so the next `Offer` of the same item inserts a fresh
// card. A runner update needs this, because the work is new every release.
func (s *Store) ReleaseIntakeKey(taskID string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET intake_key = '' WHERE id = ?`, taskID)
		return err
	})
}

// WithdrawOffered archives a card that is still in the inbox because what it offered has been overtaken, records why,
// and releases its key. Returns whether it acted.
//
// Only a `backlog` card that is not archived. The key is released in the same write, or the next `Offer` would refresh
// the archived card and the next release would never reach the inbox.
func (s *Store) WithdrawOffered(taskID, reason string) (bool, error) {
	var done bool
	err := s.guard(func() error {
		done = false
		t, err := s.getBy(`id = ?`, taskID)
		if err != nil {
			return err
		}
		if t.Status != StatusBacklog || t.ArchivedAt != nil {
			return nil
		}
		n := s.now()
		if _, err := s.db.Exec(`UPDATE task SET archived_at = ?, intake_key = '', last_activity_at = ?
			WHERE id = ?`, ts(n), ts(n), taskID); err != nil {
			return err
		}
		done = true
		return s.appendEvent(taskID, EventStatusChanged, map[string]any{
			"from": StatusBacklog, "to": StatusBacklog, "withdrawn": true, "reason": reason,
		})
	})
	return done, err
}

// orKeep prefers what arrived and falls back to what is already there.
func orKeep(incoming, have string) string {
	if strings.TrimSpace(incoming) == "" {
		return have
	}
	return incoming
}

func orEmptyTags(t []string) []string {
	if t == nil {
		return []string{}
	}
	return t
}

func sameTags(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Offered lists the inbox, newest first.
//
// Archived items are excluded for the same reason every other list excludes
// them: this answers what wants attention now.
func (s *Store) Offered() ([]*Task, error) {
	var out []*Task
	err := s.guard(func() error {
		out = nil
		rows, err := s.db.Query(`SELECT ` + taskColumns + ` FROM task
			WHERE status = 'backlog' AND archived_at = ''
			ORDER BY rank ASC, created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTask(rows)
			if err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}

// Claim gives an existing card a wire name and the rest of what a runner reports about itself, which is how an offered
// card becomes a started one. Register would find nothing to match and create a second card.
//
// Refused when the card already has a wire name, because that would rename a live session.
func (s *Store) Claim(taskID string, obs Observed) (*Task, error) {
	obs.WireName = s.Qualify(obs.WireName)
	if strings.TrimSpace(obs.WireName) == "" {
		return nil, errors.New("a card cannot be claimed without a name to claim it under")
	}
	var out *Task
	err := s.guard(func() error {
		t, err := s.getBy(`id = ?`, taskID)
		if err != nil {
			return err
		}
		if t.WireName != "" {
			return fmt.Errorf("card %s already answers to %s", taskID, t.WireName)
		}
		// Whatever the item suggested stands unless the runner reported
		// something, which is the same observed-versus-stored rule as
		// everywhere else. A suggested directory is a guess by a source; the
		// directory the runner actually started in is a fact.
		if obs.Worktree == "" {
			obs.Worktree = t.Worktree
		}
		if obs.Runner == "" {
			obs.Runner = t.Runner
		}
		// A claim is atrium starting the card, so the directory it started in
		// replaces the suggested one. That is not following a cd.
		if err := s.refreshObservedAt(t, obs, true); err != nil {
			return err
		}
		out = t
		return nil
	})
	return out, err
}

// SetPrompt replaces the instruction a card carries, so an offered item can be edited before it is started.
func (s *Store) SetPrompt(id, prompt string) error {
	return s.guard(func() error {
		res, err := s.db.Exec(`UPDATE task SET prompt = ? WHERE id = ?`,
			strings.TrimSpace(prompt), id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return fmt.Errorf("no card %s", id)
		}
		return nil
	})
}
