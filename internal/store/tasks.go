package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const taskColumns = `id, title, why, repo, worktree, runner, hostname, pid, status,
	created_at, last_activity_at, waiting_since, wire_name, overrides, rank,
	external_id, resume_id, branch, window_name, gated, auto_approve, tags, pinned, theme, sound,
	archived_at, source, url, prompt, intake_key, auto_until, recap, recap_at, note, waiting_reason,
	icon, priority, priority_at, org, host, ask, ask_at, ask_peer, last_cols, last_rows, peer_typing,
	model, throwaway, promote_to, pin_order, spawned_by, spawned_by_id, reported_at, report_sha,
	report_unverified, tool_hook_seen_at, stop_hook_seen_at, prompted_at, alias,
	effort, launch_args, launch_env, alias_note, owed_at,
	human_at, human_via, parked_at, moved_to, moved_from, launch_cmd, answer_drafts, lifetime, spawned_by_dir, launch_branch, report_dirty,
	done_skipped, done_unverified, skipped_filed, origin, ask_verb, ask_stage, parked_idle`

func scanTask(sc interface{ Scan(...any) error }) (*Task, error) {
	var (
		t            Task
		waiting      sql.NullString
		wire         sql.NullString
		created, act string
		overrides    string
		gated, auto  int
		tags         string
		pinned       int
		archived     string
		autoUntil    string
		recapAt      string
		priorityAt   string
		askAt        string
		peerTyping   int
		throwaway    int
		reportedAt   string
		unverified   int
		toolSeen     string
		stopSeen     string
		promptedAt   string
		launchArgs   string
		launchEnv    string
		launchCmd    string
		owedAt       string
		humanAt      string
		parkedAt     string
	)
	if err := sc.Scan(&t.ID, &t.Title, &t.Why, &t.Repo, &t.Worktree, &t.Runner, &t.Hostname,
		&t.PID, &t.Status, &created, &act, &waiting, &wire, &overrides, &t.Rank,
		&t.ExternalID, &t.ResumeID, &t.Branch, &t.WindowName, &gated, &auto,
		&tags, &pinned, &t.Theme, &t.Sound, &archived, &t.Source, &t.URL,
		&t.Prompt, &t.IntakeKey, &autoUntil, &t.Recap, &recapAt, &t.Note,
		&t.WaitingReason, &t.Icon, &t.Priority, &priorityAt, &t.Org, &t.Host,
		&t.Ask, &askAt, &t.AskPeer, &t.LastCols, &t.LastRows, &peerTyping, &t.Model,
		&throwaway, &t.PromoteTo, &t.PinOrder, &t.SpawnedBy, &t.SpawnedByID,
		&reportedAt, &t.ReportSHA, &unverified, &toolSeen, &stopSeen, &promptedAt, &t.Alias,
		&t.Effort, &launchArgs, &launchEnv, &t.AliasNote, &owedAt,
		&humanAt, &t.HumanVia, &parkedAt, &t.MovedTo, &t.MovedFrom, &launchCmd, &t.AnswerDrafts, &t.Lifetime, &t.SpawnedByDir, &t.LaunchBranch, &t.ReportDirty,
		&t.DoneSkipped, &t.DoneUnverified, &t.SkippedFiled, &t.Origin, &t.AskVerb, &t.AskStage, &t.ParkedIdle); err != nil {
		return nil, err
	}
	if launchCmd != "" {
		var c LaunchCmd
		if err := json.Unmarshal([]byte(launchCmd), &c); err != nil {
			return nil, fmt.Errorf("task %s launch_cmd: %w", t.ID, err)
		}
		t.LaunchCmd = &c
	}
	if err := t.setLaunchExtras(launchArgs, launchEnv); err != nil {
		return nil, err
	}
	t.Throwaway = throwaway != 0
	t.ReportUnverified = unverified != 0
	for _, f := range []struct {
		raw  string
		dst  **time.Time
		name string
	}{
		{reportedAt, &t.ReportedAt, "reported_at"},
		{toolSeen, &t.ToolHookSeenAt, "tool_hook_seen_at"},
		{stopSeen, &t.StopHookSeenAt, "stop_hook_seen_at"},
		{promptedAt, &t.PromptedAt, "prompted_at"},
		{owedAt, &t.OwedAt, "owed_at"},
		{humanAt, &t.HumanAt, "human_at"},
		{parkedAt, &t.ParkedAt, "parked_at"},
	} {
		if f.raw == "" {
			continue
		}
		v, err := parseTS(f.raw)
		if err != nil {
			return nil, fmt.Errorf("task %s %s: %w", t.ID, f.name, err)
		}
		*f.dst = &v
	}
	t.Gated = gated != 0
	t.AutoApprove = auto != 0
	t.PeerTyping = peerTyping != 0
	t.Pinned = pinned != 0
	// Always a list, never nil, so the board can filter without a guard and
	// the JSON carries `[]` rather than `null`.
	t.Tags = []string{}
	if tags != "" {
		if err := json.Unmarshal([]byte(tags), &t.Tags); err != nil {
			return nil, fmt.Errorf("task %s tags: %w", t.ID, err)
		}
	}
	var err error
	if t.CreatedAt, err = parseTS(created); err != nil {
		return nil, fmt.Errorf("task %s created_at: %w", t.ID, err)
	}
	if t.LastActivityAt, err = parseTS(act); err != nil {
		return nil, fmt.Errorf("task %s last_activity_at: %w", t.ID, err)
	}
	if waiting.Valid && waiting.String != "" {
		w, err := parseTS(waiting.String)
		if err != nil {
			return nil, fmt.Errorf("task %s waiting_since: %w", t.ID, err)
		}
		t.WaitingSince = &w
	}
	if archived != "" {
		a, err := parseTS(archived)
		if err != nil {
			return nil, fmt.Errorf("task %s archived_at: %w", t.ID, err)
		}
		t.ArchivedAt = &a
	}
	if autoUntil != "" {
		u, err := parseTS(autoUntil)
		if err != nil {
			return nil, fmt.Errorf("task %s auto_until: %w", t.ID, err)
		}
		t.AutoUntil = &u
	}
	if recapAt != "" {
		r, err := parseTS(recapAt)
		if err != nil {
			return nil, fmt.Errorf("task %s recap_at: %w", t.ID, err)
		}
		t.RecapAt = &r
	}
	if priorityAt != "" {
		p, err := parseTS(priorityAt)
		if err != nil {
			return nil, fmt.Errorf("task %s priority_at: %w", t.ID, err)
		}
		t.PriorityAt = &p
	}
	if askAt != "" {
		a, err := parseTS(askAt)
		if err != nil {
			return nil, fmt.Errorf("task %s ask_at: %w", t.ID, err)
		}
		t.AskAt = &a
	}
	t.WireName = wire.String
	t.Overrides = map[string]string{}
	if overrides != "" {
		if err := json.Unmarshal([]byte(overrides), &t.Overrides); err != nil {
			return nil, fmt.Errorf("task %s overrides: %w", t.ID, err)
		}
	}
	return &t, nil
}

// Register resolves a runner's observed identity to a task, creating one if nothing matches. It returns the stable id
// the runner uses from then on.
//
// It matches the wire name first, then the pid-plus-worktree hint. A pid is never an identity, because it is recycled.
func (s *Store) Register(obs Observed) (*Task, bool, error) {
	// Qualified here, the one place a name off the wire becomes a name in the database, so a session cannot claim
	// another machine's card.
	//
	// The reserved handle is atrium's own. A name told by a session is refused, and one a hook guessed from a folder
	// called `atrium` is renamed.
	if isReserved(obs.WireName) {
		if obs.NameSource != NameFromDir {
			return nil, false, ErrReservedName
		}
		obs.WireName = ReservedDerived
	}
	obs.WireName = s.Qualify(obs.WireName)

	var (
		task     *Task
		created  bool
		stale    bool
		noCreate bool
	)
	err := s.guard(func() error {
		task, created, stale, noCreate = nil, false, false, false
		derived := obs.NameSource == NameFromDir
		if obs.WireName != "" {
			where := `wire_name = ?`
			if derived {
				// A name the hook guessed from its directory never reaches a
				// finished or archived card. Two cards in one checkout share
				// that name, and the old one is the wrong answer.
				where += ` AND status != 'done' AND archived_at = ''`
			}
			t, err := s.getBy(where, obs.WireName)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			// A card that moved to another room is not picked back up by a session using its name.
			if t != nil && t.MovedTo != "" {
				stale = true
				return nil
			}
			task = t
		}
		if task == nil && obs.PID != 0 && obs.Worktree != "" {
			t, err := s.getBy(`pid = ? AND worktree = ? AND status NOT IN ('done','paused','dead')`,
				obs.PID, obs.Worktree)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			task = t
		}
		if task == nil && derived && obs.WireName != "" {
			// wire_name is unique, so creating one under the taken name would
			// fail anyway. Say why instead.
			var n int
			if err := s.db.QueryRow(`SELECT COUNT(*) FROM task WHERE wire_name = ?`,
				obs.WireName).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				stale = true
				return nil
			}
		}
		if task != nil {
			// Found by pid, and the name is a guess. It may be the name of a finished card, which the lookup above
			// skipped, and writing it here would collide with that card. So a guessed name never renames a card.
			if derived && task.WireName != obs.WireName {
				obs.WireName = task.WireName
			}
			return s.refreshObserved(task, obs)
		}
		if obs.NoCreate {
			noCreate = true
			return nil
		}
		t, err := s.create(obs)
		if err != nil {
			return err
		}
		task, created = t, true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if noCreate {
		return nil, false, ErrNoCreate
	}
	if stale {
		return nil, false, ErrStaleName
	}
	return task, created, nil
}

// ErrNoCreate is Register declining to make a card because the caller said not to.
var ErrNoCreate = errors.New("no card was made")

// ErrStaleName is Register declining a directory-derived name that only a
// finished or archived card holds. A hook treats it like any other refusal.
var ErrStaleName = errors.New("a name taken from the directory matches only a finished card")

// SetWorktree moves a card to another directory on purpose. Not "following the
// cd": callers are launch, where atrium or a human chose the directory.
func (s *Store) SetWorktree(id, worktree string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET worktree = ? WHERE id = ?`, worktree, id)
		return err
	})
}

func (s *Store) getBy(where string, args ...any) (*Task, error) {
	return getByOn(s.db, where, args...)
}

func getByOn(q querier, where string, args ...any) (*Task, error) {
	row := q.QueryRow(`SELECT `+taskColumns+` FROM task WHERE `+where+` LIMIT 1`, args...)
	return scanTask(row)
}

// refreshObserved updates only the observed bucket. It never touches overrides, so a hand-picked title survives a
// reconnect.
//
// A card never changes directory. `Worktree` is the launch directory, and a hook reports the session's live cwd. Only a
// card with no worktree takes the first one reported, once. After that it moves only through `SetWorktree` or a claim.
func (s *Store) refreshObserved(t *Task, obs Observed) error {
	return s.refreshObservedAt(t, obs, false)
}

// refreshObservedAt is refreshObserved, with `move` allowing the worktree to
// be replaced. Only a claim passes it.
func (s *Store) refreshObservedAt(t *Task, obs Observed, move bool) error {
	if !move && t.Worktree != "" {
		obs.Worktree = t.Worktree
	}
	// A hook knows no repo, and blanking the launch's took the card's colour on the board until a restart backfilled it.
	if obs.Repo == "" {
		obs.Repo = t.Repo
	}
	// A report with no pid keeps the pid on file, because several hooks send none and the reaper needs it. A nonzero
	// pid replaces it.
	//
	// A report naming a different conversation is from a new process whose pid is not known yet, so the old pid is
	// dropped. Kept, it would have the reaper check the old process and file a live session dead.
	if obs.PID == 0 {
		sameSession := obs.Resume == "" || t.ResumeID == "" || obs.Resume == t.ResumeID
		if sameSession {
			obs.PID = t.PID
		}
	}
	// A name another row holds is never written. wire_name is unique, and the constraint failing would halt the store.
	// It is checked here, in the same guarded op, so no caller can reach the constraint.
	if obs.WireName != "" && obs.WireName != t.WireName {
		var one int
		err := s.db.QueryRow(`SELECT 1 FROM task WHERE wire_name = ? AND id != ? LIMIT 1`,
			obs.WireName, t.ID).Scan(&one)
		if err == nil {
			var other string
			_ = s.db.QueryRow(`SELECT id FROM task WHERE wire_name = ? AND id != ? LIMIT 1`,
				obs.WireName, t.ID).Scan(&other)
			log.Printf("store: card %s keeps name %q, card %s already holds %q",
				t.ID, t.WireName, other, obs.WireName)
			obs.WireName = t.WireName
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	// A card moved to another checkout belongs to that checkout's repo. Read only on a move, off the hot path.
	if obs.Worktree != t.Worktree {
		origin := ReadGitInfo(obs.Worktree).Origin
		if _, err := s.db.Exec(`UPDATE task SET origin = ? WHERE id = ?`, origin, t.ID); err != nil {
			return err
		}
		t.Origin = origin
	}
	n := s.activityAt(t.ID)
	_, err := s.db.Exec(`UPDATE task SET worktree = ?, repo = ?, runner = ?, hostname = ?,
		pid = ?, wire_name = ?, last_activity_at = ? WHERE id = ?`,
		obs.Worktree, obs.Repo, obs.Runner, obs.Hostname, obs.PID,
		nullable(obs.WireName), ts(n), t.ID)
	if err != nil {
		return err
	}
	t.Worktree, t.Repo, t.Runner = obs.Worktree, obs.Repo, obs.Runner
	t.Hostname, t.PID, t.WireName = obs.Hostname, obs.PID, obs.WireName
	t.LastActivityAt = n
	return nil
}

// Observe records an observation against a card that is already known. Unlike `Register`, it never matches and never
// creates a card, so a launched session whose reported name drifts does not get a second card.
//
// A card that has since been deleted is not an error, because the caller is a hook and must never fail a session.
func (s *Store) Observe(taskID string, obs Observed) (*Task, error) {
	obs.WireName = s.Qualify(obs.WireName)
	var out *Task
	err := s.guard(func() error {
		t, err := s.getBy(`id = ?`, taskID)
		if err != nil {
			return err
		}
		// Observed never overwrites with nothing. A hook that did not know the
		// directory is not reporting that there is no directory.
		if obs.Worktree == "" {
			obs.Worktree = t.Worktree
		}
		if obs.Runner == "" {
			obs.Runner = t.Runner
		}
		if obs.WireName == "" {
			obs.WireName = t.WireName
		}
		if obs.Repo == "" {
			obs.Repo = t.Repo
		}
		if obs.Hostname == "" {
			obs.Hostname = t.Hostname
		}
		if err := s.refreshObserved(t, obs); err != nil {
			return err
		}
		out = t
		return nil
	})
	return out, err
}

func (s *Store) create(obs Observed) (*Task, error) {
	n := s.now()
	// What repository this is, asked of the directory rather than guessed from
	// its name. See gitinfo.go: the wire name is the last path segment, which
	// is the subdirectory for a session started inside one and the branch for
	// a worktree.
	git := ReadGitInfo(obs.Worktree)
	repo := obs.Repo
	if repo == "" {
		repo = git.Repo
	}
	title := TitleFor(git, obs.Worktree, LocalName(obs.WireName))

	rank, err := s.topRank(StatusRunning)
	if err != nil {
		return nil, err
	}
	t := &Task{
		ID: newID(), Title: title, Repo: repo, Branch: git.Branch, Worktree: obs.Worktree, Origin: git.Origin,
		Runner: obs.Runner, Hostname: obs.Hostname, PID: obs.PID,
		Status: StatusRunning, CreatedAt: n, LastActivityAt: n,
		WireName: obs.WireName, Overrides: map[string]string{}, Rank: rank,
		Tags: []string{},
	}
	if err := s.insertTask(t); err != nil {
		return nil, err
	}
	if err := s.appendEvent(t.ID, EventCreated, map[string]any{"observed": obs}); err != nil {
		return nil, err
	}
	return t, nil
}

// insertTask writes one new row, for a runner registering itself and for an item offered by a source.
func (s *Store) insertTask(t *Task) error {
	overrides := "{}"
	if len(t.Overrides) > 0 {
		raw, err := json.Marshal(t.Overrides)
		if err != nil {
			return err
		}
		overrides = string(raw)
	}
	tags := "[]"
	if len(t.Tags) > 0 {
		raw, err := json.Marshal(t.Tags)
		if err != nil {
			return err
		}
		tags = string(raw)
	}
	// The placeholder count has to match `taskColumns`. A new card has no priority, ask or recap.
	_, err := s.db.Exec(`INSERT INTO task (`+taskColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,
			?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.Title, t.Why, t.Repo, t.Worktree, t.Runner, t.Hostname, t.PID, t.Status,
		ts(t.CreatedAt), ts(t.LastActivityAt), nil, nullable(t.WireName), overrides, t.Rank,
		t.ExternalID, t.ResumeID, t.Branch, t.WindowName, 0, 0, tags, 0, t.Theme, "", "",
		t.Source, t.URL, t.Prompt, t.IntakeKey, "", "", "", "", "", "", "", "",
		t.Org, t.Host, "", "", "",
		// A new card has never had a terminal, so nothing says how wide it
		// was or how tall. `launchSizeFor` reads zero as "no opinion".
		0, 0,
		// Peers may type into it. The column defaults the same way for every
		// card that existed before it did.
		1,
		// Which model, chosen once at launch. Empty means nobody chose, which
		// is every card, because the box is unticked every time the form
		// opens.
		t.Model,
		// Never temporary at creation. A throwaway is marked by the launch
		// that made its directory, which is the only thing that knows.
		0, "",
		// No place in the pinned bucket, because a new card is not pinned.
		// The first drag after somebody pins it is what gives it one.
		0,
		// No lineage and no report. Lineage is written once by `SetLineage`
		// after the card exists, and a report is something a session says once
		// it has run. No hook has been heard from yet.
		"", "", "", "", 0, "", "", "",
		// No alias. One is set by `SetAlias` once the card exists, so the
		// uniqueness check runs in one place. See alias.go.
		"",
		// No effort and no extras. The launch writes them with
		// `SetLaunchOptions` once the runner is up.
		"", "[]", "{}",
		// Nothing to say about an alias nobody has tried to give it yet.
		"",
		// And nothing owed to a launcher yet.
		"",
		// No human has touched it and it is not parked.
		"", "", "",
		// And it has not moved, here or from anywhere. `SetMovedFrom` writes the second.
		"", "",
		// And no launch command until a launch records it.
		"",
		// And no drafted answers.
		"",
		// And no lifetime until a launch records it with `SetLifetime`.
		"",
		// And no launcher directory until a cross-room launch records it with `SetSpawnedByDir`.
		"",
		// And no launch branch until a launch records it with `SetLaunchBranch`.
		"",
		// And no done report, so nothing left uncommitted at one.
		0,
		// And nothing skipped, unverified or filed until a done says so.
		"", "", "",
		// And no gate waiting, and the idle clock never parked it.
		t.Origin, "", "", 0)
	return err
}

func (s *Store) topRank(status string) (float64, error) {
	var min sql.NullFloat64
	if err := s.db.QueryRow(`SELECT MIN(rank) FROM task WHERE status = ?`, status).Scan(&min); err != nil {
		return 0, err
	}
	if !min.Valid {
		return 0, nil
	}
	return min.Float64 - 1, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Get returns one task by id.
func (s *Store) Get(id string) (*Task, error) {
	var t *Task
	err := s.guard(func() error {
		got, err := s.getBy(`id = ?`, id)
		if err != nil {
			return err
		}
		t = got
		return nil
	})
	return t, err
}

// GetByWireName returns the task a session calling itself name belongs to. The name is qualified on the way in, as
// Register does it. Qualify is idempotent.
func (s *Store) GetByWireName(name string) (*Task, error) {
	name = s.Qualify(name)
	var t *Task
	err := s.guard(func() error {
		got, err := s.getBy(`wire_name = ?`, name)
		if err != nil {
			return err
		}
		t = got
		return nil
	})
	return t, err
}

// GetLiveByPID returns the card with a live session whose runner is this process. A pid is reused, so a finished card's
// is not matched. Zero matches nothing.
func (s *Store) GetLiveByPID(pid int) (*Task, error) {
	if pid <= 0 {
		return nil, sql.ErrNoRows
	}
	var t *Task
	err := s.guard(func() error {
		got, err := s.getBy(`pid = ? AND status NOT IN ('done','paused','dead') AND archived_at = '' AND moved_to = ''`, pid)
		if err != nil {
			return err
		}
		t = got
		return nil
	})
	return t, err
}

// GetByResumeID returns the task whose conversation the harness calls resumeID, which for Claude Code is its session
// id. A statusline is handed that and nothing else. See `docs/runtime/statusline-telemetry.md`.
//
// An empty id matches nothing, because many cards have a blank resume_id.
func (s *Store) GetByResumeID(resumeID string) (*Task, error) {
	resumeID = strings.TrimSpace(resumeID)
	if resumeID == "" {
		return nil, sql.ErrNoRows
	}
	var t *Task
	err := s.guard(func() error {
		got, err := s.getBy(`resume_id = ?`, resumeID)
		if err != nil {
			return err
		}
		t = got
		return nil
	})
	return t, err
}

// List returns tasks, newest activity first within each status, ordered by
// rank. Pass an empty status set for everything.
func (s *Store) List(statuses ...string) ([]*Task, error) {
	var out []*Task
	err := s.guard(func() error {
		out = nil
		// Archived cards are off the board. They are still rows, and
		// ListArchived is how they are read: this is the board's question,
		// which is "what is here now".
		q := `SELECT ` + taskColumns + ` FROM task WHERE archived_at = ''`
		var args []any
		if len(statuses) > 0 {
			q += ` AND status IN (` + placeholders(len(statuses)) + `)`
			for _, st := range statuses {
				args = append(args, NormalizeStatus(st))
			}
		}
		q += ` ORDER BY rank ASC, created_at ASC`
		rows, err := s.db.Query(q, args...)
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

// Waiting returns everything blocked on a human, longest wait first. This is
// the Stack view, and it ignores rank: "who has waited longest"
// is a fact, not a judgement.
func (s *Store) Waiting() ([]*Task, error) {
	var out []*Task
	err := s.guard(func() error {
		out = nil
		// Only work you can actually act on from here. A session adopted from
		// the ledger has no wire name, so atrium can watch it but cannot send
		// it anything. Listing those as "waiting on you" would be a lie about
		// what clicking them does.
		rows, err := s.db.Query(`SELECT ` + taskColumns + ` FROM task
			WHERE status IN ('needs-input','needs-permission')
			  AND wire_name IS NOT NULL AND wire_name != ''
			  AND archived_at = ''
			ORDER BY waiting_since ASC`)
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

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, n*2-1)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}

// SetStatus moves a task between columns and records the transition.
// waiting_since is set on entry to a waiting state and cleared on exit, which
// is what makes the Stack view's ordering meaningful.
func (s *Store) SetStatus(id, status string) error {
	return s.SetStatusBecause(id, status, "")
}

// SetStatusBecause is SetStatus with a note on why. Only entry into a waiting column carries a reason, and it is
// cleared on the way out.
func (s *Store) SetStatusBecause(id, status, reason string) error {
	return s.inTx(func(tx *Tx) error { return s.setStatusOn(tx, id, status, reason) })
}

// RaiseAttention marks a card that stopped waiting on something atrium owed it as asking, so it does not read as idle.
func (s *Store) RaiseAttention(id string) error {
	return s.guard(func() error {
		t, err := s.getBy(`id = ?`, id)
		if err != nil {
			return err
		}
		switch t.Status {
		case StatusRunning:
			return s.setStatusOn(s.db, id, StatusNeedsInput, WaitingAsked)
		case StatusNeedsInput:
			_, err = s.db.Exec(`UPDATE task SET waiting_reason = ? WHERE id = ?`, WaitingAsked, id)
			return err
		}
		return nil
	})
}

// setStatusOn is SetStatusBecause on a given connection, so a report can move
// its card in the same transaction as everything else it records.
func (s *Store) setStatusOn(q querier, id, status, reason string) error {
	status = NormalizeStatus(status)
	prev, err := getByOn(q, `id = ?`, id)
	if err != nil {
		return err
	}
	if prev.Status == status {
		return nil
	}
	n := s.now()
	var waiting any
	why := ""
	if status == StatusNeedsInput || status == StatusNeedsPermission {
		if prev.WaitingSince != nil {
			waiting = ts(*prev.WaitingSince)
		} else if carried, ok := carriedWaitOn(q, id); ok {
			// Back from a deploy or a restart with nothing new said to it.
			waiting = carried
		} else {
			waiting = ts(n)
		}
		why = reason
		// A question already asked survives the turn ending. The Stop hook lands after the asking tool and has no
		// reason to give, so an empty reason does not erase it. A caller with a reason does.
		if why == "" && prev.WaitingReason == WaitingAsked {
			why = WaitingAsked
		}
	}
	// A card that is alive again comes back onto the board. Cleared here, the one place a status changes.
	archived := ""
	if status == StatusDone || status == StatusDead {
		archived = tsOrEmpty(prev.ArchivedAt)
	}
	// Going down while waiting: remember the wait, so a resume can pick it up. See waitcarry.go.
	if (status == StatusDead || status == StatusDone) && prev.WaitingSince != nil {
		if err := carryWaitOn(q, id, *prev.WaitingSince); err != nil {
			return err
		}
	} else if (status == StatusDead || status == StatusDone) && prev.Status == StatusRunning {
		// It was working, not waiting: whatever was carried is stale.
		if _, err := q.Exec(`DELETE FROM waiting_carry WHERE task_id = ?`, id); err != nil {
			return err
		}
	}
	if _, err := q.Exec(
		`UPDATE task SET status = ?, waiting_since = ?, last_activity_at = ?, archived_at = ?,
		 waiting_reason = ? WHERE id = ?`,
		status, waiting, ts(s.activityAt(id)), archived, why, id); err != nil {
		return err
	}
	// A new turn on a card marked for the merged cull takes the mark off: the
	// launcher sent it back, and the next merge marks it again. See merged.go.
	if status == StatusRunning {
		if _, err := clearMarkOn(q, id); err != nil {
			return err
		}
	}
	// A turn ends when a working card starts waiting on its prompt. A resume comes up from done or dead, and a slash
	// command changes nothing, so neither lands here. See 0062_turn_end.
	//
	// Nor does a session starting: it comes up waiting before it has read its opening prompt, which would read as a
	// silent stop.
	if status == StatusNeedsInput && reason != WaitingStarted &&
		(prev.Status == StatusRunning || prev.Status == StatusNeedsPermission) {
		if _, err := q.Exec(`INSERT INTO turn_end (task_id, ended_at) VALUES (?, ?)
			ON CONFLICT(task_id) DO UPDATE SET ended_at = excluded.ended_at`, id, ts(n)); err != nil {
			return err
		}
	}
	_, err = s.appendEventOn(q, id, EventStatusChanged, map[string]any{
		"from": prev.Status, "to": status,
	})
	return err
}

// SetOverrides merges operator-set values. An empty value removes an override,
// which falls the field back to whatever the runner observes.
func (s *Store) SetOverrides(id string, patch map[string]string) error {
	return s.inTx(func(tx *Tx) error {
		t, err := getByOn(tx, `id = ?`, id)
		if err != nil {
			return err
		}
		for k, v := range patch {
			if v == "" {
				delete(t.Overrides, k)
				continue
			}
			t.Overrides[k] = v
		}
		blob, err := json.Marshal(t.Overrides)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE task SET overrides = ?, last_activity_at = ? WHERE id = ?`,
			string(blob), ts(s.now()), id)
		return err
	})
}

// SetWhy records intent. This is the answer to "what was I even doing."
func (s *Store) SetWhy(id, why string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET why = ?, last_activity_at = ? WHERE id = ?`,
			why, ts(s.now()), id)
		return err
	})
}

// BackdateActivity moves a task's last activity into the past. Test support:
// the alternative is a test that sleeps for hours.
func (s *Store) BackdateActivity(id string, by time.Duration) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET last_activity_at = ? WHERE id = ?`,
			ts(s.now().Add(-by)), id)
		return err
	})
}

// SetResumeID records the runner's own id for the conversation, so the card can start it again later. An empty id is
// ignored, because not every harness reports one and a blank would lose a good id.
func (s *Store) SetResumeID(id, resumeID string) error {
	if strings.TrimSpace(resumeID) == "" {
		return nil
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET resume_id = ? WHERE id = ?`, resumeID, id)
		return err
	})
}

// ClearResumeID forgets the card's resume id. `SetResumeID` ignores a blank on
// purpose, so this is the one way to drop an id known to be bad.
func (s *Store) ClearResumeID(id string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET resume_id = '' WHERE id = ?`, id)
		return err
	})
}

// ExitAskedBy is the `by` on the event recording that somebody asked a card's
// runner to exit: a human on the board, a launcher's atrium_exit, a cull.
const ExitAskedBy = "exit-asked"

// ExitAsked reports whether somebody asked a card's runner to exit and nothing has launched it since. The status cannot
// say this, because a daemon winding down moves every card to `done`. A column, which no event setting can route away
// or compact.
func (s *Store) ExitAsked(taskID string) (bool, error) {
	var at string
	err := s.guard(func() error {
		return s.db.QueryRow(`SELECT exit_asked_at FROM task WHERE id = ?`, taskID).Scan(&at)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return at != "", err
}

// SetExitAsked records that somebody asked this card's runner to exit.
func (s *Store) SetExitAsked(taskID string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET exit_asked_at = ? WHERE id = ?`, ts(s.now()), taskID)
		return err
	})
}

// ClearExitAsked is a launch: whatever was asked before, the card runs now.
func (s *Store) ClearExitAsked(taskID string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET exit_asked_at = '' WHERE id = ? AND exit_asked_at != ''`, taskID)
		return err
	})
}

// MarkLive records that a runner started on the card. Set at the start rather than at a stop, since a reboot or a
// crash gives a stop no chance to write.
func (s *Store) MarkLive(taskID string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET live_at = ? WHERE id = ?`, ts(s.now()), taskID)
		return err
	})
}

// ClearLive takes the card off LiveCards: its runner ended on its own, which is a close.
func (s *Store) ClearLive(taskID string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET live_at = '' WHERE id = ?`, taskID)
		return err
	})
}

// LiveCards is every card a runner started on that nobody closed on purpose and that is not archived, oldest start
// first. A card a failure killed is on it, whatever its status.
func (s *Store) LiveCards() ([]string, error) {
	var ids []string
	err := s.guard(func() error {
		ids = nil
		rows, err := s.db.Query(`SELECT id FROM task WHERE live_at != '' AND exit_asked_at = '' AND archived_at = ''
			ORDER BY live_at, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids, err
}

// ResumeHolders is every card other than `except` whose resume id is
// `resumeID`, newest first. All of them, because a newer dead holder must not
// hide an older live one.
func (s *Store) ResumeHolders(resumeID, except string) ([]*Task, error) {
	resumeID = strings.TrimSpace(resumeID)
	if resumeID == "" {
		return nil, nil
	}
	var out []*Task
	err := s.guard(func() error {
		out = nil
		rows, err := s.db.Query(`SELECT id FROM task WHERE resume_id = ? AND id != ? ORDER BY created_at DESC`,
			resumeID, except)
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
			t, err := s.getBy(`id = ?`, id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, t)
		}
		return nil
	})
	return out, err
}

// ResumeClaim is what ClaimResumeID did with a conversation id.
type ResumeClaim struct {
	// Stored is whether the id is now on the card.
	Stored bool
	// Moved are the cards it was cleared from, none of them live.
	Moved []*Task
	// Refused is the live card that holds it, when the claim was turned away.
	Refused *Task
}

// ClaimResumeID stores a conversation id on a card. One conversation belongs to one card.
//
// `byID` says the claim came bound to the card by its task id or by the supervised runner's pid. A claim resolved by a
// name is weaker, because two cards in one checkout can share a name.
//
//   - No other card holds the id: stored.
//   - A bound claim and the other holder is not live (`live` says so): the id moves to this card.
//   - Anything else: refused, and nothing changes. Refused is the live holder.
//
// A nil `live` counts every holder as live, which is the safe answer.
func (s *Store) ClaimResumeID(id, resumeID string, byID bool, live func(*Task) bool) (ResumeClaim, error) {
	var out ResumeClaim
	resumeID = strings.TrimSpace(resumeID)
	if resumeID == "" {
		return out, nil
	}
	err := s.guard(func() error {
		out = ResumeClaim{}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// A claimant that is not there stores nothing and, above all, clears
		// nothing: moving the id onto a card that does not exist loses it.
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM task WHERE id = ?`, id).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		rows, err := tx.Query(`SELECT id FROM task WHERE resume_id = ? AND id != ?`, resumeID, id)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var h string
			if err := rows.Scan(&h); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, h)
		}
		rows.Close()
		var holders []*Task
		for _, h := range ids {
			t, err := getByOn(tx, `id = ?`, h)
			if err != nil {
				return err
			}
			holders = append(holders, t)
		}
		for _, h := range holders {
			if !byID || live == nil || live(h) {
				out.Refused = h
				return nil
			}
		}
		// One holder per conversation: every other holder is cleared and this
		// card set in one transaction, so a retry sees all of it or none.
		for _, h := range holders {
			if _, err := tx.Exec(`UPDATE task SET resume_id = '' WHERE id = ?`, h.ID); err != nil {
				return err
			}
			out.Moved = append(out.Moved, h)
		}
		if _, err := tx.Exec(`UPDATE task SET resume_id = ? WHERE id = ?`, resumeID, id); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		out.Stored = true
		return nil
	})
	return out, err
}

// SetModel records which model this card was launched on, for `reopenSaved` to read back after a restart. Unlike
// `SetResumeID`, an empty value clears it: relaunching without a model means the default.
func (s *Store) SetModel(id, model string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET model = ? WHERE id = ?`,
			strings.TrimSpace(model), id)
		return err
	})
}

// SetLaunchOptions records the effort and the extra argv and environment this
// card was launched with, beside SetModel and with the same rule: an empty value
// clears it, and the launch path passes the card's own value as the fallback so
// a relaunch that named nothing keeps what it started with.
func (s *Store) SetLaunchOptions(id, effort string, args []string, env map[string]string) error {
	a, err := json.Marshal(orEmptySlice(args))
	if err != nil {
		return err
	}
	if env == nil {
		env = map[string]string{}
	}
	e, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET effort = ?, launch_args = ?, launch_env = ? WHERE id = ?`,
			strings.TrimSpace(effort), string(a), string(e), id)
		return err
	})
}

// LifetimeWork is the lifetime of a card launched with close_when_done: parallel work, whose runner atrium
// exits once its branch merges. Any other card has no lifetime and is never exited by atrium.
const LifetimeWork = "work"

// SetLifetime records the lifetime a card was launched with. Only a non-empty value is written, so a relaunch that
// says nothing keeps what the card started with.
func (s *Store) SetLifetime(id, lifetime string) error {
	lifetime = strings.TrimSpace(lifetime)
	if lifetime == "" {
		return nil
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET lifetime = ? WHERE id = ?`, lifetime, id)
		return err
	})
}

// SetLaunchCommand records the command line atrium started this card's runner with, for the card details.
// Written at every spawn, so it is the latest one. Names of env only, never values.
func (s *Store) SetLaunchCommand(id string, c LaunchCmd) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET launch_cmd = ? WHERE id = ?`, string(raw), id)
		return err
	})
}

// setLaunchExtras decodes the two JSON columns and derives the key names the
// card's JSON carries in place of the values.
func (t *Task) setLaunchExtras(args, env string) error {
	if err := json.Unmarshal([]byte(orDefault(args, "[]")), &t.LaunchArgs); err != nil {
		return fmt.Errorf("task %s launch_args: %w", t.ID, err)
	}
	if err := json.Unmarshal([]byte(orDefault(env, "{}")), &t.LaunchEnv); err != nil {
		return fmt.Errorf("task %s launch_env: %w", t.ID, err)
	}
	t.LaunchEnvKeys = nil
	for k := range t.LaunchEnv {
		t.LaunchEnvKeys = append(t.LaunchEnvKeys, k)
	}
	sort.Strings(t.LaunchEnvKeys)
	return nil
}

// ModelsUsed is every model name this board has been asked for, most recently used first. Atrium holds no list of
// models: this is what somebody typed, offered again. Archived cards count.
func (s *Store) ModelsUsed() ([]string, error) {
	out := []string{}
	err := s.guard(func() error {
		out = out[:0]
		rows, err := s.db.Query(`SELECT model, MAX(last_activity_at) AS seen FROM task
			WHERE model <> '' GROUP BY model ORDER BY seen DESC LIMIT 20`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name, seen string
			if err := rows.Scan(&name, &seen); err != nil {
				return err
			}
			out = append(out, name)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetPeerTyping decides whether another session may type into this card's terminal, and not only queue for it. On by
// default.
func (s *Store) SetPeerTyping(id string, on bool) error {
	return s.guard(func() error {
		v := 0
		if on {
			v = 1
		}
		_, err := s.db.Exec(`UPDATE task SET peer_typing = ? WHERE id = ?`, v, id)
		return err
	})
}

// SetLastSize records both sides of a card's terminal at once. Either being zero
// or less is ignored for the same reason as SetLastCols.
func (s *Store) SetLastSize(id string, cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET last_cols = ?, last_rows = ? WHERE id = ?`, cols, rows, id)
		return err
	})
}

// SetLastCols records how wide this card's terminal was, so the next one can open at the same size. Zero or less means
// the size was never known, and is ignored.
func (s *Store) SetLastCols(id string, cols int) error {
	if cols <= 0 {
		return nil
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET last_cols = ? WHERE id = ?`, cols, id)
		return err
	})
}

// SetOrigin records where a card's work came from: which system, that system's own identifier, and the way back to it.
// Empty strings are ignored, so a caller that knows only the url does not blank out an identifier.
func (s *Store) SetOrigin(id, source, externalID, url string) error {
	source = strings.TrimSpace(source)
	externalID = strings.TrimSpace(externalID)
	url = SafeURL(url)
	if source == "" && externalID == "" && url == "" {
		return nil
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET
			source      = CASE WHEN ? = '' THEN source      ELSE ? END,
			external_id = CASE WHEN ? = '' THEN external_id ELSE ? END,
			url         = CASE WHEN ? = '' THEN url         ELSE ? END
			WHERE id = ?`,
			source, source, externalID, externalID, url, url, id)
		return err
	})
}

// Place is where a card's work sits, as a launcher already knows it.
type Place struct {
	Repo, Org, Host, Branch, Window, Theme string
}

// SetPlace records what a launcher knew. An empty field never overwrites, so a launcher that omits the branch does not
// blank the one a session reported. Atrium does not check it against the directory.
func (s *Store) SetPlace(id string, p Place) error {
	p.Repo = strings.TrimSpace(p.Repo)
	p.Org = strings.TrimSpace(p.Org)
	p.Host = strings.TrimSpace(p.Host)
	p.Branch = strings.TrimSpace(p.Branch)
	p.Window = strings.TrimSpace(p.Window)
	p.Theme = strings.TrimSpace(p.Theme)
	if p == (Place{}) {
		return nil
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET
			repo        = CASE WHEN ? = '' THEN repo        ELSE ? END,
			org         = CASE WHEN ? = '' THEN org         ELSE ? END,
			host        = CASE WHEN ? = '' THEN host        ELSE ? END,
			branch      = CASE WHEN ? = '' THEN branch      ELSE ? END,
			window_name = CASE WHEN ? = '' THEN window_name ELSE ? END,
			theme       = CASE WHEN ? = '' THEN theme       ELSE ? END
			WHERE id = ?`,
			p.Repo, p.Repo, p.Org, p.Org, p.Host, p.Host,
			p.Branch, p.Branch, p.Window, p.Window, p.Theme, p.Theme, id)
		return err
	})
}

// BySourceExternal finds the card already raised for an external item, or sql.ErrNoRows. Archived cards count, so an
// item worked and swept does not come back.
func (s *Store) BySourceExternal(source, externalID string) (*Task, error) {
	if strings.TrimSpace(source) == "" || strings.TrimSpace(externalID) == "" {
		return nil, sql.ErrNoRows
	}
	var t *Task
	err := s.guard(func() error {
		got, err := s.getBy(`source = ? AND external_id = ?`, source, externalID)
		if err != nil {
			return err
		}
		t = got
		return nil
	})
	return t, err
}

// PrunableStatuses are the only statuses a sweep will ever delete.
//
// Paused is absent: shelving says the work is coming back, so a sweep that
// took paused cards would discard the ones kept on purpose.
var PrunableStatuses = []string{StatusDone, StatusDead}

// Prune deletes finished cards that have been sitting untouched. Returns how
// many went. An empty statuses list sweeps everything prunable.
func (s *Store) Prune(olderThan time.Duration, statuses ...string) (int, error) {
	want := statuses
	if len(want) == 0 {
		want = PrunableStatuses
	}
	// Anything outside the prunable set is dropped rather than refused, so a
	// caller can pass a column name without knowing the rule.
	var keep []any
	for _, s := range want {
		for _, ok := range PrunableStatuses {
			if s == ok {
				keep = append(keep, s)
			}
		}
	}
	if len(keep) == 0 {
		return 0, nil
	}
	var n int
	err := s.guard(func() error {
		args := append([]any{}, keep...)
		args = append(args, ts(s.now().Add(-olderThan)))
		res, err := s.db.Exec(
			// Inclusive, because timestamps are stored to the second, and a zero age has to take a card that finished
			// this second.
			//
			// A card whose work item is still open is kept: it holds the worktree and the resume id. See ledger.go.
			`DELETE FROM task WHERE status IN (`+placeholders(len(keep))+`)
			 AND last_activity_at <= ?
			 AND id NOT IN (SELECT task_id FROM work_item WHERE state IN `+openStatesSQL+`)`, args...)
		if err != nil {
			return err
		}
		got, err := res.RowsAffected()
		if err != nil {
			return err
		}
		n = int(got)
		_, err = s.db.Exec(`DELETE FROM artifact WHERE task_id NOT IN (SELECT id FROM task)`)
		return err
	})
	return n, err
}

// SetRank places a task at an explicit position within its column. Callers
// compute the midpoint of the two neighbors a card was dropped between, so an
// insert never renumbers the cards around it.
func (s *Store) SetRank(id string, rank float64) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET rank = ? WHERE id = ?`, rank, id)
		return err
	})
}

// SetGated records whether a session has joined atrium, which turns permission gating on. The hook asks the daemon, so
// it takes effect on the next tool call.
func (s *Store) SetGated(id string, on bool) error {
	return s.guard(func() error {
		v := 0
		if on {
			v = 1
		}
		_, err := s.db.Exec(`UPDATE task SET gated = ?, last_activity_at = ? WHERE id = ?`,
			v, ts(s.now()), id)
		return err
	})
}

// SetAutoApprove turns auto mode on or off for one session.
func (s *Store) SetAutoApprove(id string, on bool) error {
	return s.SetAutoApproveUntil(id, on, nil)
}

// SetAutoApproveUntil turns auto mode on for a while, or on with no deadline when until is nil. Turning it off clears
// the deadline.
func (s *Store) SetAutoApproveUntil(id string, on bool, until *time.Time) error {
	return s.guard(func() error {
		v := 0
		if on {
			v = 1
		}
		deadline := ""
		if on && until != nil {
			deadline = ts(*until)
		}
		_, err := s.db.Exec(
			`UPDATE task SET auto_approve = ?, auto_until = ?, last_activity_at = ? WHERE id = ?`,
			v, deadline, ts(s.now()), id)
		return err
	})
}

// SetTags replaces a card's tags. last_activity_at is not touched, because tagging is not the session doing anything.
func (s *Store) SetTags(id string, tags []string) error {
	clean := NormalizeTags(tags)
	body, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET tags = ? WHERE id = ?`, string(body), id)
		return err
	})
}

// SwapTag replaces the tag `from` with `to` on a card and says whether it did. When two callers race for it, exactly
// one gets true: the write is a compare-and-set on the stored tags. A tag set another writer changed in between is read
// again.
func (s *Store) SwapTag(id, from, to string) (bool, error) {
	swapped := false
	err := s.guard(func() error {
		for try := 0; try < 5; try++ {
			var raw string
			if err := s.db.QueryRow(`SELECT tags FROM task WHERE id = ?`, id).Scan(&raw); err != nil {
				return err
			}
			var tags []string
			if raw != "" {
				if err := json.Unmarshal([]byte(raw), &tags); err != nil {
					return err
				}
			}
			next := make([]string, 0, len(tags)+1)
			had := false
			for _, g := range tags {
				if g == from {
					had = true
					continue
				}
				next = append(next, g)
			}
			if !had {
				return nil
			}
			next = NormalizeTags(append(next, to))
			body, err := json.Marshal(next)
			if err != nil {
				return err
			}
			res, err := s.db.Exec(`UPDATE task SET tags = ? WHERE id = ? AND tags = ?`, string(body), id, raw)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				swapped = true
				return nil
			}
		}
		return nil
	})
	return swapped, err
}

// Nothing sets a priority any more. The columns `priority` and `priority_at` stay on `task`, and scanTask still reads
// both.

// SetPinned marks a card as a fixture, or stops.
func (s *Store) SetPinned(id string, on bool) error {
	return s.guard(func() error {
		v := 0
		if on {
			v = 1
		}
		_, err := s.db.Exec(`UPDATE task SET pinned = ? WHERE id = ?`, v, id)
		return err
	})
}

// SetPinOrder writes the pinned bucket's order, given the ids in the order they should appear. The whole list is one
// transaction, because a drag changes the position of every card it passed.
//
// An id that is not pinned, or not there, is skipped. It must not be written, because this also writes `rank`, which
// every view sorts by. The board pins the dragged card before it posts the order.
func (s *Store) SetPinOrder(ids []string) error {
	return s.guard(func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// `rank` is what every view sorts the pinned bucket by. `pin_order` is still written and nothing reads it.
		for i, id := range ids {
			if _, err := tx.Exec(
				`UPDATE task SET pin_order = ?, rank = ? WHERE id = ? AND pinned = 1`,
				i, float64(i), id); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

// NormalizeTags puts a set of tags into one form: lower case, trimmed, no blanks, no duplicates, in order.
func NormalizeTags(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range in {
		t := strings.ToLower(strings.TrimSpace(raw))
		// Commas separate tags everywhere else, so one inside a tag would
		// come back as two after a round trip through any text box.
		t = strings.ReplaceAll(t, ",", " ")
		t = strings.Join(strings.Fields(t), " ")
		if t == "" || seen[t] {
			continue
		}
		// A link: or pr: tag is how a pasted link finds its card again, so it is never cut.
		if len(t) > 40 && !strings.HasPrefix(t, "link:") && !strings.HasPrefix(t, "pr:") {
			n := 40
			for !utf8.RuneStart(t[n]) {
				n--
			}
			t = t[:n]
		}
		seen[t] = true
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// GatedByWireName reports whether the session calling itself name has joined.
// Unknown names are not gated: a session atrium has never heard of has not
// opted in.
func (s *Store) GatedByWireName(name string) (bool, error) {
	name = s.Qualify(name)
	var gated bool
	err := s.guard(func() error {
		gated = false
		t, err := s.getBy(`wire_name = ?`, name)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		// A card put down is not a session to gate. Its requests are refused
		// by the paused rule instead.
		gated = t.Gated && t.Status != StatusDone && t.Status != StatusDead
		return nil
	})
	return gated, err
}

// Touch marks activity without changing status.
func (s *Store) Touch(id string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`UPDATE task SET last_activity_at = ? WHERE id = ?`, ts(s.activityAt(id)), id)
		return err
	})
}

// Forget removes a task and everything hanging off it.
func (s *Store) Forget(id string) error {
	return s.guard(func() error {
		_, err := s.db.Exec(`DELETE FROM task WHERE id = ?`, id)
		return err
	})
}

// AppendEvent records one entry in a task's history. A session starting or ending also moves its work item, in the same
// transaction, so no exit path can forget the ledger. See ledger.go.
func (s *Store) AppendEvent(taskID, kind string, payload any) error {
	if kind == EventExited || kind == EventLaunched {
		return s.inTx(func(tx *Tx) error {
			e, err := s.appendEventOn(tx, taskID, kind, payload)
			if err != nil {
				return err
			}
			return s.ledgerOnSession(tx, taskID, e)
		})
	}
	return s.guard(func() error { return s.appendEvent(taskID, kind, payload) })
}

// appendEvent is the unguarded form, for use inside an existing guard. The id, timestamp and payload are resolved once,
// so every sink records the same row. The hot sink's error is returned. The cold sinks are best-effort and never fail a
// caller.
func (s *Store) appendEvent(taskID, kind string, payload any) error {
	_, err := s.appendEventOn(s.db, taskID, kind, payload)
	return err
}

// appendEventOn is appendEvent on a given connection. Inside a Tx the db sink
// writes in the caller's transaction and the cold sinks are fed after it
// commits, so a rolled back change never reaches a cold trail.
func (s *Store) appendEventOn(q querier, taskID, kind string, payload any) (*Event, error) {
	if strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("an event needs a card: %w", sql.ErrNoRows)
	}
	blob := []byte("{}")
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		blob = b
	}
	e := &Event{ID: newID(), TaskID: taskID, At: s.now(), Kind: kind, Payload: json.RawMessage(blob)}
	// A kind routed cold-only never reaches the db. configureColdKinds only
	// allows that when a cold sink exists, so the event still lands somewhere.
	if !s.coldOnly[kind] {
		var err error
		if db, ok := s.hot.(*dbSink); ok {
			err = db.appendOn(q, taskID, e)
		} else {
			err = s.hot.Append(taskID, e)
		}
		if err != nil {
			// The foreign key refuses an event on a card that is not there. Returned as no rows, because `guard` halts
			// the store on an error it does not know.
			if constraint(err) {
				return nil, fmt.Errorf("no card %q to record %s on: %w", taskID, kind, sql.ErrNoRows)
			}
			return nil, err
		}
	}
	// The last prompt is kept on the card, because the silent-stop check asks
	// for it at every turn end and a long turn pushes it out of any window of
	// recent events. Written here so every path that records a prompt stamps
	// it, including ones written after this.
	if kind == EventPrompted {
		if _, err := q.Exec(`UPDATE task SET prompted_at = ? WHERE id = ?`, ts(e.At), taskID); err != nil {
			return nil, err
		}
		// And the last one that made the card owe its launcher a report, which is
		// a narrower thing. See promptOwes.
		if owes, err := promptOwes(q, s, taskID, blob); err != nil {
			return nil, err
		} else if owes {
			if _, err := q.Exec(`UPDATE task SET owed_at = ? WHERE id = ?`, ts(e.At), taskID); err != nil {
				return nil, err
			}
		}
	}
	fan := func() {
		for _, c := range s.cold {
			// Best effort by contract. A cold sink swallows its own failures and
			// counts a loss rather than returning one, so this ignores the error.
			_ = c.Append(taskID, e)
		}
	}
	if tx, ok := q.(*Tx); ok {
		tx.afterCommit(fan)
	} else {
		fan()
	}
	return e, nil
}

// Events returns the NEWEST `limit` events, oldest first within that window.
//
// Served by the hot sink, which is the db table by default. The windowing and
// ordering rules live in the sink; see dbSink.Recent in eventsink.go.
func (s *Store) Events(taskID string, limit int) ([]*Event, error) {
	if limit <= 0 {
		limit = 200
	}
	var out []*Event
	err := s.guard(func() error {
		got, err := s.hot.Recent(taskID, limit)
		if err != nil {
			return err
		}
		out = got
		return nil
	})
	return out, err
}

// HistoryRolledOff reports whether older events for a card have rolled off the db hot window. A card's `created` event
// is its oldest, so a card with events and no `created` has lost history.
func (s *Store) HistoryRolledOff(taskID string) (bool, error) {
	var rolled bool
	err := s.guard(func() error {
		var total, created int
		if err := s.db.QueryRow(
			`SELECT COUNT(*), COUNT(*) FILTER (WHERE kind = ?) FROM event WHERE task_id = ?`,
			EventCreated, taskID).Scan(&total, &created); err != nil {
			return err
		}
		rolled = total > 0 && created == 0
		return nil
	})
	return rolled, err
}

// ColdOnlyKinds lists, sorted, the event kinds this store writes to its cold
// sinks and never to the db, so the board can say which rows a card's history
// does not hold rather than present what is left as the whole story. Empty
// under the default.
func (s *Store) ColdOnlyKinds() []string {
	out := make([]string, 0, len(s.coldOnly))
	for k := range s.coldOnly {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var _ = time.Time{}

// Archive takes cards off the board without forgetting them. Prune deletes.
//
// It skips a live card nobody closed (see LiveCards), a pinned card, one with a queued restart wake and one with a
// resume id.
func (s *Store) Archive(olderThan time.Duration, statuses ...string) (int, error) {
	want := statuses
	if len(want) == 0 {
		want = PrunableStatuses
	}
	var keep []any
	for _, st := range want {
		for _, ok := range PrunableStatuses {
			if st == ok {
				keep = append(keep, st)
			}
		}
	}
	if len(keep) == 0 {
		return 0, nil
	}
	var n int
	err := s.guard(func() error {
		args := []any{ts(s.now())}
		args = append(args, keep...)
		args = append(args, ts(s.now().Add(-olderThan)))
		res, err := s.db.Exec(
			`UPDATE task SET archived_at = ?
			 WHERE archived_at = ''
			   AND status IN (`+placeholders(len(keep))+`)
			   AND last_activity_at <= ?
			   AND (live_at = '' OR exit_asked_at != '')
			   AND pinned = 0 AND resume_id = ''
			   AND id NOT IN (SELECT task_id FROM restart_wake)`, args...)
		if err != nil {
			return err
		}
		got, err := res.RowsAffected()
		if err != nil {
			return err
		}
		n = int(got)
		return nil
	})
	return n, err
}

// ListArchived is every card that has left the board, newest first.
func (s *Store) ListArchived(limit int) ([]*Task, error) {
	if limit <= 0 {
		limit = 500
	}
	var out []*Task
	err := s.guard(func() error {
		out = nil
		rows, err := s.db.Query(`SELECT `+taskColumns+` FROM task
			WHERE archived_at != '' ORDER BY archived_at DESC LIMIT ?`, limit)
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

// WireNameHeld reports whether any card, archived or done included, already has this wire name. Register matches on it
// at every status, so a launch that hands out a held name gets that card back. A storage failure is returned, because a
// caller that read it as "held" would keep asking forever.
func (s *Store) WireNameHeld(name string) (bool, error) {
	name = s.Qualify(name)
	err := s.guard(func() error {
		var one int
		return s.db.QueryRow(`SELECT 1 FROM task WHERE wire_name = ? LIMIT 1`, name).Scan(&one)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
