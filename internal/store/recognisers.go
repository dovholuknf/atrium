package store

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/rules"
)

// The recogniser rows. The value, its matching and its filling are in internal/rules, which the hub shares.

const recogniserColumns = `id, label, enabled, rank, pattern, kind, title, tags, cwd,
	prompt, branch, window_name, theme, fetch_cmd, fetch_args, fetch_cwd, notes,
	last_error, failures, last_used_at, created_at, default_repo`

func scanRecogniser(sc interface{ Scan(...any) error }) (*rules.Recogniser, error) {
	var (
		r                 rules.Recogniser
		enabled           int
		args              string
		lastUsed, created string
	)
	if err := sc.Scan(&r.ID, &r.Label, &enabled, &r.Rank, &r.Pattern, &r.Kind, &r.Title,
		&r.Tags, &r.Cwd, &r.Prompt, &r.Branch, &r.Window, &r.Theme, &r.Fetch, &args,
		&r.FetchCwd, &r.Notes, &r.LastError, &r.Failures, &lastUsed, &created, &r.DefaultRepo); err != nil {
		return nil, err
	}
	r.Enabled = enabled != 0
	if err := json.Unmarshal([]byte(orDefault(args, "[]")), &r.FetchArgs); err != nil {
		return nil, err
	}
	if r.FetchArgs == nil {
		r.FetchArgs = []string{}
	}
	if lastUsed != "" {
		t, err := parseTS(lastUsed)
		if err != nil {
			return nil, err
		}
		r.LastUsedAt = &t
	}
	var err error
	if r.CreatedAt, err = parseTS(created); err != nil {
		return nil, err
	}
	return &r, nil
}

// Recognisers lists every row, in the order they are asked: most specific
// first, which is what rank means.
func (st *Store) Recognisers() ([]*rules.Recogniser, error) {
	var out []*rules.Recogniser
	err := st.guard(func() error {
		out = nil
		rows, err := st.db.Query(`SELECT ` + recogniserColumns +
			` FROM recogniser ORDER BY rank ASC, id ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanRecogniser(rows)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// RecogniserByID returns one row.
func (st *Store) RecogniserByID(id string) (*rules.Recogniser, error) {
	var r *rules.Recogniser
	err := st.guard(func() error {
		row := st.db.QueryRow(`SELECT `+recogniserColumns+` FROM recogniser WHERE id = ?`, id)
		got, err := scanRecogniser(row)
		if err != nil {
			return err
		}
		r = got
		return nil
	})
	return r, err
}

// SaveRecogniser creates or replaces a row. A pattern that does not compile is refused here, in front of the person who
// typed it. The failure bookkeeping is observed, so it is not writable.
func (st *Store) SaveRecogniser(r rules.Recogniser) (*rules.Recogniser, error) {
	r, err := rules.CheckRecogniser(r)
	if err != nil {
		return nil, err
	}
	args, err := json.Marshal(orEmptySlice(r.FetchArgs))
	if err != nil {
		return nil, err
	}

	err = st.guard(func() error {
		created := ts(st.now())
		wasEnabled := false
		row := st.db.QueryRow(`SELECT created_at, enabled FROM recogniser WHERE id = ?`, r.ID)
		var enabledNow int
		if err := row.Scan(&created, &enabledNow); err == nil {
			wasEnabled = enabledNow != 0
		}
		enabled := 0
		if r.Enabled {
			enabled = 1
		}
		// Turning one back on is the operator saying they fixed it.
		clear := r.Enabled && !wasEnabled
		_, err := st.db.Exec(`INSERT INTO recogniser
			(id, label, enabled, rank, pattern, kind, title, tags, cwd, prompt, branch,
			 window_name, theme, fetch_cmd, fetch_args, fetch_cwd, notes, created_at, default_repo)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET
				label = excluded.label, enabled = excluded.enabled, rank = excluded.rank,
				pattern = excluded.pattern, kind = excluded.kind, title = excluded.title,
				tags = excluded.tags, cwd = excluded.cwd, prompt = excluded.prompt,
				branch = excluded.branch, window_name = excluded.window_name,
				theme = excluded.theme, fetch_cmd = excluded.fetch_cmd,
				fetch_args = excluded.fetch_args, fetch_cwd = excluded.fetch_cwd,
				notes = excluded.notes, default_repo = excluded.default_repo,
				failures   = CASE WHEN ? THEN 0  ELSE recogniser.failures   END,
				last_error = CASE WHEN ? THEN '' ELSE recogniser.last_error END`,
			r.ID, r.Label, enabled, r.Rank, r.Pattern, r.Kind, r.Title, r.Tags, r.Cwd,
			r.Prompt, r.Branch, r.Window, r.Theme, r.Fetch, string(args), r.FetchCwd,
			r.Notes, created, r.DefaultRepo, clear, clear)
		return err
	})
	if err != nil {
		return nil, err
	}
	return st.RecogniserByID(r.ID)
}

// DeleteRecogniser removes a row. The cards it filled in stay: they are work,
// and deleting the thing that recognised the URL does not make it not work.
func (st *Store) DeleteRecogniser(id string) error {
	return st.guard(func() error {
		_, err := st.db.Exec(`DELETE FROM recogniser WHERE id = ?`, id)
		return err
	})
}

// RecogniserFetched records what a fetch command did. A failed fetch never switches the row off, unlike a source: the
// URL still resolves from its captures, and somebody is watching.
func (st *Store) RecogniserFetched(id string, fetchErr error) error {
	n := ts(st.now())
	if fetchErr == nil {
		return st.guard(func() error {
			_, err := st.db.Exec(`UPDATE recogniser SET
				last_used_at = ?, last_error = '', failures = 0 WHERE id = ?`, n, id)
			return err
		})
	}
	reason := rules.FirstLine(fetchErr.Error())
	return st.guard(func() error {
		_, err := st.db.Exec(`UPDATE recogniser SET
			last_used_at = ?, last_error = ?, failures = failures + 1
			WHERE id = ?`, n, reason, id)
		return err
	})
}

// MatchRecogniser finds the first enabled row, in rank order, whose pattern matches, and returns it with the variables
// its captures produced. The url is trimmed and otherwise matched as given.
func (st *Store) MatchRecogniser(url string) (*rules.Recogniser, map[string]string, error) {
	if strings.TrimSpace(url) == "" {
		return nil, nil, errors.New("no url to recognise")
	}
	rows, err := st.Recognisers()
	if err != nil {
		return nil, nil, err
	}
	return rules.MatchRecogniserIn(rows, url)
}
