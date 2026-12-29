// Package store is atrium's durable state: tasks, their event history, and pending permission requests.
//
// There is no degraded mode. Failures sort into three tiers:
//
//  1. Open or migration failure. Open returns an error and the daemon refuses to start.
//  2. Contention (SQLITE_BUSY, SQLITE_LOCKED). Retried internally and never surfaced.
//  3. Any other failure. The store halts: it records the cause, refuses all further work, and calls OnHalt so the
//     daemon
//     can close the agent-facing listener. An agent's client absorbs connection-refused silently, so every session
//     parks.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dovholuknf/atrium/internal/base/dblock"
	"github.com/dovholuknf/atrium/internal/sqlguard"

	"github.com/google/uuid"

	"github.com/dovholuknf/atrium/internal/base/rules"
)

// TimeFormat is how every timestamp column is written. RFC3339 in UTC with
// milliseconds sorts lexicographically, which is what lets the same column
// work on SQLite and Postgres without a real timestamp type.
const TimeFormat = "2006-01-02T15:04:05.000Z"

// Status values. These are the kanban columns.
const (
	StatusBacklog         = "backlog"
	StatusRunning         = rules.StatusRunning
	StatusNeedsInput      = "needs-input"
	StatusNeedsPermission = rules.StatusNeedsPermission
	StatusDone            = "done"
	StatusPaused          = "paused"
	StatusDead            = "dead"
)

// Why a card is waiting. Empty is the default and means a turn ended.
const (
	// WaitingStarted is a session that has only just come up. It is ready
	// because it has not done anything yet, which is the opposite of the other
	// way into this column and has to read that way.
	WaitingStarted = "started"
	// WaitingAsked is a session that put a question to you. The permission hook sees the asking tool by name before the
	// turn ends.
	WaitingAsked = "asked"
)

// Event kinds.
const (
	EventCreated       = "created"
	EventSubmitted     = "submitted"
	EventPrompted      = "prompted"
	EventPermRequested = "perm-requested"
	EventPermDecided   = "perm-decided"
	EventStatusChanged = "status-changed"
	EventNotified      = "notified"
	EventLaunched      = "launched"
	EventExited        = "exited"
	// EventCompacted is a session about to summarise its conversation: Claude Code's PreCompact hook. What was lost is
	// not recorded.
	EventCompacted = "compacted"
	// ResumeMoved and ResumeRefused are the `by` of a `notified` event recording a
	// conversation id that two cards claimed (the event kinds are a closed set, and
	// a new one is a table rebuild). The payload carries the reason, since nobody
	// reads the daemon log. See Store.ClaimResumeID.
	ResumeMoved   = "resume-moved"
	ResumeRefused = "resume-refused"
	// ResumeFresh is the same `by` for a resume that started a new conversation because the card had none to pick up.
	ResumeFresh = "resume-fresh"
	// InProcessRunner is the `by` of a `notified` event on a card whose runner started in the room's own process
	// although the pty_host setting is on, so it ends with the room. The payload carries the reason.
	InProcessRunner = "pty-host-fallback"
)

// ErrHalted is returned by every store call once the store has halted.
var ErrHalted = errors.New("store is halted")

// ErrClosed is returned by every store call after Close. A call that arrives
// once the daemon has released the store on its way down is late, not a
// failure, and halting over it would report a clean stop as a broken database.
var ErrClosed = errors.New("store is closed")

// Task is one card on the board.
type Task struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Why            string     `json:"why"`
	Repo           string     `json:"repo"`
	Worktree       string     `json:"worktree"`
	Runner         string     `json:"runner"`
	Hostname       string     `json:"hostname"`
	PID            int        `json:"pid"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	LastActivityAt time.Time  `json:"last_activity_at"`
	WaitingSince   *time.Time `json:"waiting_since,omitempty"`
	// WaitingReason is why this card is in a waiting column. Empty means a turn ended.
	WaitingReason string `json:"waiting_reason,omitempty"`
	WireName      string `json:"wire_name"`
	// Alias is the short name the operator mentions this card by, `sa89` or
	// `dotfiles`, accepted wherever a handle is. Empty until one is set, and
	// unique among live cards. See alias.go.
	Alias string `json:"alias,omitempty"`
	// AliasNote says why a card wears no alias when its default was held by
	// another live card. Empty otherwise. See GiveDefaultAlias.
	AliasNote string            `json:"alias_note,omitempty"`
	Overrides map[string]string `json:"overrides"`
	Rank      float64           `json:"rank"`
	// ExternalID ties a card to a session atrium did not start, using the
	// identifier its owner already uses. ResumeID is what the runner needs to
	// pick that conversation back up.
	ExternalID string `json:"external_id,omitempty"`
	ResumeID   string `json:"resume_id,omitempty"`
	// Source names the system ExternalID belongs to, and URL is the way back to the thing itself. Atrium never
	// interprets a source. See docs/runtime/intake-design.md.
	Source string `json:"source,omitempty"`
	URL    string `json:"url,omitempty"`
	// Prompt is the instruction this card was raised with, waiting for a runner. Kept after the start, so a failed
	// start can be repeated.
	Prompt string `json:"prompt,omitempty"`
	// IntakeKey deduplicates work raised by a source. Empty on every card a human made or a script launched, so two
	// launches naming one ticket stay two cards.
	IntakeKey string `json:"intake_key,omitempty"`
	Branch    string `json:"branch,omitempty"`
	// Model is which model this card was launched on, as the operator typed it. Empty means the runner's own default.
	// `reopen.go` replays it after a restart.
	Model string `json:"model,omitempty"`
	// Effort, LaunchArgs and LaunchEnv are the rest of what this card was launched with, replayed the same way Model
	// is. See docs/runtime/launch-options-design.md.
	//
	// The env values never leave the room, because one may be a token. The JSON carries the key names only.
	Effort        string            `json:"effort,omitempty"`
	LaunchArgs    []string          `json:"launch_args,omitempty"`
	LaunchEnv     map[string]string `json:"-"`
	LaunchEnvKeys []string          `json:"launch_env_keys,omitempty"`
	// Lifetime is `work` for a card launched with close_when_done, whose runner atrium exits once its branch
	// merges. Empty for every other card, which atrium never exits.
	Lifetime string `json:"lifetime,omitempty"`
	// LaunchCmd is the exact command line atrium started the runner with, the last time it did. Nil for a card
	// atrium did not launch.
	LaunchCmd *LaunchCmd `json:"launch_cmd,omitempty"`
	// LastCols is how wide this card's terminal was when it was last stopped, so it reopens at that width. Written at
	// the wind-down and never on a resize. Zero for a card that never had a terminal atrium owned.
	LastCols int `json:"last_cols,omitempty"`
	// LastRows is how tall it was, written and read the same way. Without it a
	// reopened terminal came up at the launch height and the first viewer's
	// height arrived as a second resize. Zero when never recorded.
	LastRows int `json:"last_rows,omitempty"`
	// PeerTyping is whether another session may type into this card's terminal, and not only queue for it. On by
	// default. Not omitempty, because the board draws a switch from false.
	PeerTyping bool `json:"peer_typing"`
	// Org and Host tell two repositories of one name apart. Filled in by a launcher that resolved a URL, and otherwise
	// empty.
	Org  string `json:"org,omitempty"`
	Host string `json:"host,omitempty"`
	// WindowName is which pile of work this card belongs to: the board's grouping key. Free text.
	WindowName string `json:"window_name,omitempty"`
	// Gated is whether this session has joined atrium. It is state rather than
	// an environment variable so a running session can opt in or out without
	// being restarted.
	Gated bool `json:"gated"`
	// AutoApprove answers this session's requests with approve, and still records them. It does not override a standing
	// never rule or a paused card.
	AutoApprove bool `json:"auto_approve"`
	// AutoUntil is when auto mode stops for this card, or nil for no deadline. Read when a decision is made and not
	// enforced by a timer, which would not fire across a restart.
	AutoUntil *time.Time `json:"auto_until,omitempty"`
	// Tags are what the operator calls this card. Free text.
	Tags []string `json:"tags"`
	// Throwaway marks a card whose temporary directory, card, and transcripts are removed when the session ends.
	// PromoteTo is a permanent destination instead. The move waits until exit, when the working directory is no longer
	// in use.
	Throwaway bool   `json:"throwaway,omitempty"`
	PromoteTo string `json:"promote_to,omitempty"`
	// Pinned keeps a card at the top of every list and in the terminal switcher, greyed after its runner exits.
	Pinned bool `json:"pinned"`
	// PinOrder is where this card sits among the other pinned ones, smallest
	// first. Set by dragging, and meaningless on a card that is not pinned.
	// Zero on every card until something drags one, which leaves the pinned
	// set tied and falling back to the sort underneath.
	PinOrder int `json:"pin_order"`
	// SpawnedBy is the handle of the session that launched this card, `@human`
	// for the board's own launch dialog, and empty for a session nobody
	// launched. SpawnedByID is that session's card id when it was known at
	// launch. Written once, by `SetLineage`.
	SpawnedBy   string `json:"spawned_by,omitempty"`
	SpawnedByID string `json:"spawned_by_id,omitempty"`
	// SpawnedByDir is where a launcher on ANOTHER room works, as the hub read it from that card. Never a path to
	// read, only one to ask git about.
	SpawnedByDir string `json:"spawned_by_dir,omitempty"`
	// LaunchBranch is the branch the card's checkout was on when an agent launched it. Empty for any other card.
	LaunchBranch string `json:"launch_branch,omitempty"`
	// DoneSkipped and DoneUnverified are what the last done said it left out and did not exercise. SkippedFiled is the
	// backlog item the board filed for the first.
	DoneSkipped    string `json:"done_skipped,omitempty"`
	DoneUnverified string `json:"done_unverified,omitempty"`
	SkippedFiled   string `json:"skipped_filed,omitempty"`
	// Origin is the remote URL the card's checkout came from, read from its git config: `origin`, else `hub`, else the
	// first remote. Empty outside a checkout or in one with no remote. The board groups a card by project from it.
	Origin string `json:"origin,omitempty"`
	// LaunchReplay is set on the card a launch answered from the key it was made under, and not stored: the answer is
	// the card the first attempt filed, and no second session was started. See launchkey.go.
	LaunchReplay bool `json:"launch_replay,omitempty"`
	// BriefPath is where a launch wrote the card's BRIEF.md, not stored: only the launch answer carries it.
	BriefPath string `json:"brief_path,omitempty"`
	// ReportedAt is the last time this card said something to its launcher: a
	// structured report, or a peer message to it. See
	// docs/runtime/a2a-reliability-design.md.
	ReportedAt *time.Time `json:"reported_at,omitempty"`
	// ReportSHA is the commit a `done` report named. ReportUnverified is set
	// when that commit is not in this card's worktree, and the board flags it.
	ReportSHA        string `json:"report_sha,omitempty"`
	ReportUnverified bool   `json:"report_unverified,omitempty"`
	// ReportDirty is how many files a `done` report left uncommitted or untracked in this card's worktree.
	ReportDirty int `json:"report_dirty,omitempty"`
	// ToolHookSeenAt and StopHookSeenAt are when the two hooks that can carry
	// a queued message into the model were first heard from on this card. Nil
	// means a message queued here has no hook known to take it.
	ToolHookSeenAt *time.Time `json:"tool_hook_seen_at,omitempty"`
	StopHookSeenAt *time.Time `json:"stop_hook_seen_at,omitempty"`
	// PromptedAt is when this card was last given something to do: a prompt,
	// a typed message, or a queued one a hook carried in. Stamped wherever a
	// `prompted` event is written.
	PromptedAt *time.Time `json:"prompted_at,omitempty"`
	// OwedAt is the last prompt that made this card owe its launcher a report:
	// its opening prompt or a message from the launcher. See promptOwes.
	OwedAt *time.Time `json:"owed_at,omitempty"`
	// HumanAt is the last moment a person did something to this card and
	// HumanVia what they did (typed, prompt, permission, message, action,
	// enable, resume). Never a machine. Stamped by the daemon's humanTouch.
	HumanAt  *time.Time `json:"human_at,omitempty"`
	HumanVia string     `json:"human_via,omitempty"`
	// ParkedAt is when the card was parked: no process, status and resume id
	// kept. Nil means not parked.
	ParkedAt *time.Time `json:"parked_at,omitempty"`
	// ParkedIdle is how many seconds the card had sat idle when the idle clock parked it. 0 is not parked, or parked by
	// hand. The hub raises a notification from it.
	ParkedIdle int64 `json:"parked_idle_seconds,omitempty"`
	// MovedTo is `room~id` of the card this one became, when it moved to another
	// room, and MovedFrom is the card a moved one came from. A card moved twice
	// is a chain.
	MovedTo   string `json:"moved_to,omitempty"`
	MovedFrom string `json:"moved_from,omitempty"`
	// Theme names the terminal palette this session uses. Held on the card so
	// it survives a restart and follows the session into another browser,
	// which is the point of coloring terminals: telling them apart at a
	// glance, permanently. Empty means the board picks from the project name.
	Theme string `json:"theme"`
	// Sound names the tone this card rings with. Held on the card for the same
	// reason as the theme: telling sessions apart without looking only works
	// if the answer is the same tomorrow and in another browser. Empty means
	// the board-wide default for whichever kind of alert fired.
	Sound string `json:"sound"`
	// Icon is the mark this card wears on a desktop notification: anything that renders in one glyph. Empty means the
	// atrium mark.
	Icon string `json:"icon"`
	// Recap is what the session said it did, in its own words, and RecapAt is when. Bounded on the way in. See
	// recap.go.
	Recap   string     `json:"recap,omitempty"`
	RecapAt *time.Time `json:"recap_at,omitempty"`
	// Ask is what this session needs right now, and AskAt is when it said so. Apart from `Why`, which is what the card
	// is for. Cleared when the ask is answered.
	Ask   string     `json:"ask,omitempty"`
	AskAt *time.Time `json:"ask_at,omitempty"`
	// AskPeer is the session an ask was routed to, or empty when it is on the board for a human.
	AskPeer string `json:"ask_peer,omitempty"`
	// AskVerb and AskStage are the gate the mirrored ask set: the one verb waiting on the human and the stage it waits
	// at. Empty for an ask that set no gate.
	AskVerb  string `json:"ask_verb,omitempty"`
	AskStage string `json:"ask_stage,omitempty"`
	// Note is what you want to say next, not sent until you say. Unlike the message queue, it does not fire on its own.
	Note string `json:"note,omitempty"`
	// AnswerDrafts is the operator's unsent answers to the card's open questions, as JSON the board reads and
	// writes (js/peek.js). Opaque here. Empty when nothing is drafted. See SetAnswerDrafts.
	AnswerDrafts string `json:"answer_drafts,omitempty"`
	// Priority is `high`, empty for normal, or `low`. Nothing sets it any more. See the note in tasks.go.
	Priority string `json:"priority,omitempty"`
	// PriorityAt is when Priority was set.
	PriorityAt *time.Time `json:"priority_at,omitempty"`
	// ArchivedAt is when this card left the board, or nil while it is on it. An archived card keeps its history.
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
}

// Display resolves the observed-versus-overrides rule: an override wins when
// one exists, otherwise the observed value stands. Observed data never
// overwrites an override, which is what lets a hand-picked title survive an
// agent reconnect.
func (t *Task) Display(field, observed string) string {
	if v, ok := t.Overrides[field]; ok && v != "" {
		return v
	}
	return observed
}

// DisplayTitle is the title a client should render.
func (t *Task) DisplayTitle() string { return t.Display("title", t.Title) }

// DisplayRepo is the repository a client should render: the operator's override, then what the launcher recorded, then
// a guess read off the path. The guess is never stored.
func (t *Task) DisplayRepo() string {
	if v, ok := t.Overrides["repo"]; ok && v != "" {
		return v
	}
	if strings.TrimSpace(t.Repo) != "" {
		return t.Repo
	}
	return InferRepo(t.Worktree)
}

// forgeDir matches the directory a checkout tree is kept under: <forge>/<org>/<repo>. A prefix, so `github`,
// `github.com` and `github-enterprise` all match.
var forgeDir = regexp.MustCompile(`(?i)^(github|gitlab|bitbucket|gitea|codeberg)`)

// InferRepo reads a repository name out of a worktree path, for a card launched without `--repo` from a directory below
// the checkout. Empty when the path does not have the shape.
func InferRepo(worktree string) string {
	segs := strings.FieldsFunc(
		strings.ReplaceAll(strings.TrimSpace(worktree), `\`, "/"),
		func(r rune) bool { return r == '/' })
	// The forge, then the org, then the repo. Two segments have to follow it,
	// or what was found is the tail of a path rather than the start of a tree.
	for i, s := range segs {
		if forgeDir.MatchString(s) && i+2 < len(segs) {
			// A folder of worktrees is named for its repo, `<repo>-worktrees`, so
			// every card kept in one is the repo and not a repo called worktrees.
			if r := strings.TrimSuffix(segs[i+2], "-worktrees"); r != "" {
				return r
			}
			return segs[i+2]
		}
	}
	return ""
}

// AutoOn reports whether auto mode is in force for this card right now: the flag is on and its deadline has not passed.
func (t *Task) AutoOn(at time.Time) bool {
	if !t.AutoApprove {
		return false
	}
	return t.AutoUntil == nil || at.Before(*t.AutoUntil)
}

// AutoExpired reports a card whose auto mode has run out but still says it is
// on. The permission chain uses it to turn the flag off when it notices, so
// the badge on the board stops claiming something that stopped being true.
func (t *Task) AutoExpired(at time.Time) bool {
	return t.AutoApprove && t.AutoUntil != nil && !at.Before(*t.AutoUntil)
}

// Observed reports a session atrium can see but cannot talk to: adopted from
// an external source, with no agent connected. These are watchable, and can be
// resumed or opened, but there is nothing to send a prompt to.
func (t *Task) Observed() bool { return t.ExternalID != "" && t.WireName == "" }

// Observed is what a runner reports about itself on registration. Every field
// here is knowable by the agent's own process, so none of it is ever worth a
// model turn to ask for.
type Observed struct {
	WireName string `json:"wire_name"`
	Worktree string `json:"worktree"`
	Repo     string `json:"repo"`
	Runner   string `json:"runner"`
	Hostname string `json:"hostname"`
	PID      int    `json:"pid"`
	// Resume is the conversation the report came from, when the hook says. It is
	// not stored from here (SetResumeID does that) and not in the created event.
	// It only lets a report with no pid tell whether the pid on file belongs to
	// its own session (r-011).
	Resume string `json:"-"`
	// NameSource is "dir" when the hook made WireName up from its working
	// directory, and empty when it was told (ATRIUM_AGENT_NAME or --name). A
	// derived name is a guess, so Register will not let it match a finished card.
	NameSource string `json:"-"`
	// NoCreate makes Register return ErrNoCreate where it would make a card. A card it finds is refreshed as ever.
	NoCreate bool `json:"-"`
}

// NameFromDir is the NameSource of a name a hook derived from its directory.
const NameFromDir = "dir"

// Event is one entry in a task's history.
type Event struct {
	ID      string          `json:"id"`
	TaskID  string          `json:"task_id"`
	At      time.Time       `json:"at"`
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

// Permission is one pending or resolved permission request.
type Permission struct {
	ID          string     `json:"id"`
	TaskID      string     `json:"task_id"`
	Tool        string     `json:"tool"`
	Command     string     `json:"command"`
	RequestedAt time.Time  `json:"requested_at"`
	DecidedAt   *time.Time `json:"decided_at,omitempty"`
	Decision    string     `json:"decision,omitempty"`
	Reason      string     `json:"reason"`
	DedupKey    string     `json:"dedup_key"`
	// DecidedBy is "you" for a hand-made decision, or the pattern of the
	// standing rule that answered it.
	DecidedBy string `json:"decided_by"`
	// RuleCreated is the pattern of the rule this decision established, set
	// when the answer was "always" or "never" rather than a one-off.
	RuleCreated string `json:"rule_created,omitempty"`
	// Details is what is actually changing: the diff for an edit, the content
	// for a write. A path alone says which file, not what happens to it.
	Details string `json:"details,omitempty"`
}

// Store owns the database, and whether it has halted.
type Store struct {
	db *sql.DB
	// clock, when set, replaces the wall clock for this store. A seam for tests.
	clock func() time.Time
	// failpointHook, when set, can fail a change between two of its writes. A seam for tests.
	failpointHook func(step string) error

	// g is the halt and the retry loop. See internal/sqlguard.
	g sqlguard.Guard
	// hubAutoUntil is the hub's board-wide switch lease as unix nanos, memory only so a silent hub lapses it.
	hubAutoUntil atomic.Int64
	memo         readMemo
	holds        actHolds

	// OnHalt is called once, from the goroutine that hit the failure. The
	// daemon uses it to close the agent-facing listener and stop supervised
	// runners. It must not call back into the store.
	OnHalt func(cause error)

	// DefaultReviewsRoot is where PR review run folders go when the
	// `reviews_root` setting is empty. The daemon sets it beside the database.
	DefaultReviewsRoot string

	// OnLedgerChange is called after a change to a work item commits, and
	// OnLedgerNotice after a notice the ledger queued commits. The daemon
	// rewrites the snapshot file and types the notice when it can. Both run
	// after the transaction has released the connection. See ledger.go.
	OnLedgerChange func(taskID string)
	OnLedgerNotice func(n LedgerNotice)
	// RemoteArbiter is where a ledger notice goes when the arbiter is on
	// another room: the relay row to hold for it, or nil. Called inside the
	// transaction, so it must not call back into the store. OnRelayHeld is
	// called after a row it named commits, to send it. See queueNotice.
	RemoteArbiter func(worker *Task, text string) *RelaySpec
	OnRelayHeld   func()
	// HoldNotice says an arbiter reads a notice from `source` when it asks, rather
	// than having it queued. Called inside the transaction, so it must not call back
	// into the store. See queueNotice.
	HoldNotice func(arbiter *Task, source string) bool

	// hot serves Recent and takes every event synchronously, on the halt path.
	// cold are write-only durability sinks fed best-effort. See eventsink.go.
	// Both are wired once at Open from the event_sink setting; the default is
	// the db table alone and no cold sinks, which is byte-for-byte today.
	hot  EventSink
	cold []EventSink

	// coldOnly names the event kinds that skip the hot sink and go to the cold
	// sinks alone, from the event_cold_kinds setting. Empty by default, so every
	// kind lands in the db as before. Set once at Open, read-only after.
	coldOnly map[string]bool

	fresh bool

	// incrementalVacuum is whether this database is in incremental auto_vacuum
	// mode, read back once at Open. Only such a database keeps free pages this
	// store can hand back to disk, so IncrementalVacuum is a no-op otherwise.
	incrementalVacuum bool

	// lock is the hold on the file, nil for a shared open. Released by Close.
	lock *dblock.Lock
}

// Fresh reports whether Open created the database. The caller says so loudly, because opening the wrong path looks the
// same as losing every card.
func (s *Store) Fresh() bool { return s.fresh }

// Open opens the database and applies migrations. On an error the caller is expected to refuse to start.
//
// It also takes the hold on the file (see dblock): a second Open of a file that is open elsewhere is refused with
// dblock.ErrHeld. A command that has to look at a live room's database uses OpenShared.
func Open(path string) (*Store, error) { return openStore(path, true) }

// OpenShared is Open without the hold, for a short lived command run beside the room that owns the file. It must not be
// used to run a room.
func OpenShared(path string) (*Store, error) { return openStore(path, false) }

func openStore(path string, hold bool) (st *Store, err error) {
	var lock *dblock.Lock
	if hold {
		if lock, err = dblock.Acquire(path); err != nil {
			return nil, err
		}
		defer func() {
			if err != nil {
				_ = lock.Release()
			}
		}()
	}
	// Checked before opening, since opening creates the file. See Store.Fresh.
	fresh := false
	if _, err := os.Stat(path); os.IsNotExist(err) {
		fresh = true
	}

	// The file is made owner-only up front, so it is never readable by others
	// even for an instant. SQLite gives -wal and -shm the main file's mode.
	if fresh {
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_ = f.Close()
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := sqlguard.Pragmas(db, fresh); err != nil {
		return nil, err
	}
	// A file that is not a database is refused here, while "refuse to start" is still the answer.
	if err := sqlguard.Integrity(db, "the room"); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Read back the mode that is actually in force. A fresh file is now
	// incremental; an existing one is whatever it was made as. An existing file
	// not in incremental mode is left alone, and said quietly so it is not a
	// mystery that the file never shrinks.
	incremental, err := sqlguard.AutoVacuumIncremental(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("read auto_vacuum: %w", err)
	}
	if !fresh && !incremental {
		log.Printf("store: %s is not in incremental auto_vacuum mode; freed pages will not shrink the file", path)
	}
	s := &Store{db: db, fresh: fresh, incrementalVacuum: incremental, lock: lock}
	s.g = sqlguard.Guard{Halted: ErrHalted, Closed: ErrClosed, Tag: "store", Notify: func(cause error) {
		if cb := s.OnHalt; cb != nil {
			cb(cause)
		}
	}}
	// The default hot sink is the event table, so a store is usable before the
	// setting is read. configureSinks below may add cold sinks; it never
	// replaces this with anything that fails Recent.
	s.hot = newDBSink(db)
	// Another opener of this file may create a table between our check and our CREATE, which SQLite reports as "already
	// exists" even with IF NOT EXISTS. Every migration can run again, so it is retried.
	err = sqlguard.Migrate(s.migrate)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := s.SeedHarnesses(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("seed harnesses: %w", err)
	}
	if err := s.SeedCardActions(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("seed card actions: %w", err)
	}
	// Read the event_sink setting and attach any cold sinks. A bad or unknown
	// setting is logged and skipped rather than fatal: a misconfigured cold
	// trail must never keep the daemon from starting.
	s.configureSinks(path)
	// Tightens an existing database, with its sidecars. It holds the session key, the OIDC secret and launch_env.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Chmod(path+suffix, 0o600); err != nil && !os.IsNotExist(err) {
			log.Printf("store: chmod %s: %v", path+suffix, err)
		}
	}
	return s, nil
}

// Close releases the database, after flushing and closing any cold sinks so a
// buffered file sink writes what it is holding before the process exits.
func (s *Store) Close() error {
	s.g.Shut()
	for _, c := range s.cold {
		if cl, ok := c.(io.Closer); ok {
			if err := cl.Close(); err != nil {
				log.Printf("event sink: close: %v", err)
			}
		}
	}
	return errors.Join(s.db.Close(), s.lock.Release())
}

// NoSync turns off fsync for a store a test throws away, so closing it does not wait on a slow disk's flush.
func (s *Store) NoSync() error {
	_, err := s.db.Exec("PRAGMA synchronous = OFF")
	return err
}

// Halted reports whether the store has halted, and why.
func (s *Store) Halted() (bool, error) { return s.g.IsHalted() }

// guard runs a database operation, retrying contention and halting on anything else. Every store method goes
// through it.
func (s *Store) guard(op func() error) error { return s.g.Run(op) }

func newID() string { return uuid.Must(uuid.NewV7()).String() }

func wallNow() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// now is the store's clock: the wall clock, or the `clock` a test gave this store.
func (s *Store) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return wallNow()
}

func ts(t time.Time) string { return t.UTC().Format(TimeFormat) }

// tsOrEmpty formats an optional timestamp, keeping "never" as the empty string
// the schema stores rather than a zero time that would read as 1970.
func tsOrEmpty(t *time.Time) string {
	if t == nil {
		return ""
	}
	return ts(*t)
}

func parseTS(s string) (time.Time, error) { return time.Parse(TimeFormat, s) }

// IncrementalVacuumPages bounds how many free pages one vacuum tick hands back.
// Small on purpose: the pragma takes the write lock while it runs, and this is
// meant to trim the file gradually rather than block a request with a long
// reclaim. At the default page size this is roughly a megabyte a tick.
const IncrementalVacuumPages = 256

// IncrementalVacuum hands a bounded batch of free pages back to disk. It does nothing on a database not in incremental
// mode, so it is safe on a timer.
func (s *Store) IncrementalVacuum() error {
	if !s.incrementalVacuum {
		return nil
	}
	return s.guard(func() error {
		_, err := s.db.Exec(fmt.Sprintf("PRAGMA incremental_vacuum(%d)", IncrementalVacuumPages))
		return err
	})
}

// IncrementalVacuumOn reports whether this database can hand freed pages back to
// disk. False for an existing database created before incremental mode, whose
// file stays at its high water mark.
func (s *Store) IncrementalVacuumOn() bool { return s.incrementalVacuum }

// constraint reports whether an error is the schema refusing a write.
func constraint(err error) bool { return sqlguard.IsConstraint(err) }

// LaunchCmd is what atrium ran to start a card's runner: the program, every argument in order, and the NAMES of the
// environment variables it set. Values are never kept, and neither is the opening prompt.
type LaunchCmd struct {
	Exe     string   `json:"exe"`
	Args    []string `json:"args"`
	EnvKeys []string `json:"env_keys,omitempty"`
}
