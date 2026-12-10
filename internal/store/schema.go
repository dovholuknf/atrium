package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// migrations are applied in order and recorded by name. Everything here is
// written to run unchanged on Postgres: text ULID-ish keys instead of
// AUTOINCREMENT, RFC3339 text instead of a native timestamp type, CHECK
// constraints instead of enums, and TEXT instead of JSONB.
var migrations = []struct {
	name  string
	stmts []string
	// fn runs after stmts inside the same transaction, for a step SQL text cannot say.
	fn func(tx *sql.Tx) error
}{
	{
		name: "0001_initial",
		stmts: []string{
			`CREATE TABLE task (
				id               TEXT PRIMARY KEY,
				title            TEXT NOT NULL,
				why              TEXT NOT NULL DEFAULT '',
				repo             TEXT NOT NULL DEFAULT '',
				worktree         TEXT NOT NULL DEFAULT '',
				runner           TEXT NOT NULL,
				hostname         TEXT NOT NULL DEFAULT '',
				pid              INTEGER NOT NULL DEFAULT 0,
				status           TEXT NOT NULL
				                   CHECK (status IN ('backlog','running','needs-input',
				                                     'needs-permission','done','shelved','dead')),
				created_at       TEXT NOT NULL,
				last_activity_at TEXT NOT NULL,
				waiting_since    TEXT,
				wire_name        TEXT,
				overrides        TEXT NOT NULL DEFAULT '{}',
				rank             REAL NOT NULL,
				UNIQUE (wire_name)
			)`,
			`CREATE INDEX task_status_rank ON task (status, rank)`,
			`CREATE TABLE event (
				id      TEXT PRIMARY KEY,
				task_id TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE,
				at      TEXT NOT NULL,
				kind    TEXT NOT NULL
				          CHECK (kind IN ('created','submitted','prompted','perm-requested','perm-decided',
				                          'status-changed','output','notified','launched','exited')),
				payload TEXT NOT NULL DEFAULT '{}'
			)`,
			`CREATE INDEX event_task_at ON event (task_id, at)`,
			`CREATE TABLE permission (
				id           TEXT PRIMARY KEY,
				task_id      TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE,
				tool         TEXT NOT NULL,
				command      TEXT NOT NULL,
				requested_at TEXT NOT NULL,
				decided_at   TEXT,
				decision     TEXT CHECK (decision IS NULL OR decision IN ('approve','block')),
				reason       TEXT NOT NULL DEFAULT '',
				dedup_key    TEXT,
				UNIQUE (dedup_key)
			)`,
			`CREATE INDEX permission_pending ON permission (decided_at, requested_at)`,
			`CREATE TABLE perm_rule (
				id         TEXT PRIMARY KEY,
				tool       TEXT NOT NULL,
				prefix     TEXT NOT NULL,
				decision   TEXT NOT NULL CHECK (decision IN ('approve','block')),
				reason     TEXT NOT NULL DEFAULT '',
				scope      TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				hits       INTEGER NOT NULL DEFAULT 0,
				UNIQUE (tool, prefix, scope)
			)`,
			`CREATE TABLE launch_spec (
				task_id    TEXT PRIMARY KEY REFERENCES task(id) ON DELETE CASCADE,
				cmd        TEXT NOT NULL,
				args       TEXT NOT NULL DEFAULT '[]',
				cwd        TEXT NOT NULL,
				env        TEXT NOT NULL DEFAULT '{}',
				pid        INTEGER,
				started_at TEXT,
				exited_at  TEXT,
				exit_code  INTEGER
			)`,
		},
	},
	{
		// perm_rule also appears in 0001 for the benefit of fresh databases.
		// A database created before standing rules existed already has 0001
		// recorded, so it would never see that statement and would fail at
		// runtime the first time a rule was looked up. IF NOT EXISTS makes
		// this safe to run against both.
		name: "0002_perm_rule",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS perm_rule (
				id         TEXT PRIMARY KEY,
				tool       TEXT NOT NULL,
				prefix     TEXT NOT NULL,
				decision   TEXT NOT NULL CHECK (decision IN ('approve','block')),
				reason     TEXT NOT NULL DEFAULT '',
				scope      TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				hits       INTEGER NOT NULL DEFAULT 0,
				UNIQUE (tool, prefix, scope)
			)`,
		},
	},
	{
		// Lets the decision log say who answered: you, or the standing rule
		// that matched.
		name: "0003_permission_decided_by",
		stmts: []string{
			`ALTER TABLE permission ADD COLUMN decided_by TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Without this the audit log cannot tell "approve once" from "always":
		// both look like a hand decision, and the rule they created is
		// invisible at the point it was agreed to.
		name: "0004_permission_rule_created",
		stmts: []string{
			`ALTER TABLE permission ADD COLUMN rule_created TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Lets a card be tied to a session that atrium did not start: the gwt
		// ledger's own id, and the id claude needs to resume that conversation.
		name: "0005_external_session",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN external_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN resume_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN branch TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN window_name TEXT NOT NULL DEFAULT ''`,
			// The ADD COLUMNs above are tolerated when already present, so this
			// has to be too, or a partially applied migration can never finish.
			`CREATE INDEX IF NOT EXISTS task_external ON task (external_id)`,
		},
	},
	{
		// Runners are rows, not code. Adding claude, codex, ollama or anything
		// else is configuration.
		name: "0006_harness",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS harness (
				id           TEXT PRIMARY KEY,
				label        TEXT NOT NULL DEFAULT '',
				enabled      INTEGER NOT NULL DEFAULT 0,
				cmd          TEXT NOT NULL,
				args         TEXT NOT NULL DEFAULT '[]',
				cwd          TEXT NOT NULL DEFAULT '',
				env          TEXT NOT NULL DEFAULT '{}',
				launch_mode  TEXT NOT NULL DEFAULT 'window'
				               CHECK (launch_mode IN ('window','pty')),
				resume_args  TEXT NOT NULL DEFAULT '[]',
				rules_source TEXT NOT NULL DEFAULT '',
				notes        TEXT NOT NULL DEFAULT '',
				sort         INTEGER NOT NULL DEFAULT 100,
				created_at   TEXT NOT NULL
			)`,
			`ALTER TABLE task ADD COLUMN harness TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Adopting from the gwt session ledger is gone. It filled the board
		// with hundreds of sessions atrium could watch but never talk to, and
		// the hook already brings a session in the moment it does something.
		// The columns stay: resume_id is worth keeping for when a card can
		// relaunch its own runner.
		name: "0007_drop_adopted",
		stmts: []string{
			`DELETE FROM task WHERE external_id != '' AND (wire_name IS NULL OR wire_name = '')`,
		},
	},
	{
		// The seeded note still pointed at the gwt ledger, which no longer
		// feeds anything. A seeded row is only inserted once, so fixing the
		// default is not enough for a database that already has it.
		name: "0008_harness_note",
		stmts: []string{
			`UPDATE harness SET notes =
				'resume needs a session id, which only a runner that reports one can supply'
			 WHERE id = 'claude' AND notes LIKE '%gwt ledger%'`,
		},
	},
	{
		// A path tells you which file, not what is changing. The diff is what
		// a decision actually rests on.
		name: "0009_permission_details",
		stmts: []string{
			`ALTER TABLE permission ADD COLUMN details TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// The dedup key was unique across the whole table. That is wrong the
		// moment two agents derive keys the same way, say from a hash of the
		// command: agent B's identical request would collide with agent A's
		// row and be handed A's answer. The key only ever means "this agent's
		// same request", so scope it to the task.
		//
		// SQLite cannot drop a UNIQUE declared in CREATE TABLE, so the table is
		// rebuilt. Done inside the migration's transaction, so a failure part
		// way through leaves the original in place.
		name: "0010_dedup_key_per_task",
		stmts: []string{
			`CREATE TABLE permission_rebuilt (
				id           TEXT PRIMARY KEY,
				task_id      TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE,
				tool         TEXT NOT NULL,
				command      TEXT NOT NULL,
				requested_at TEXT NOT NULL,
				decided_at   TEXT,
				decision     TEXT CHECK (decision IS NULL OR decision IN ('approve','block')),
				reason       TEXT NOT NULL DEFAULT '',
				dedup_key    TEXT,
				decided_by   TEXT NOT NULL DEFAULT '',
				rule_created TEXT NOT NULL DEFAULT '',
				details      TEXT NOT NULL DEFAULT '',
				UNIQUE (task_id, dedup_key)
			)`,
			`INSERT INTO permission_rebuilt
				(id, task_id, tool, command, requested_at, decided_at, decision, reason,
				 dedup_key, decided_by, rule_created, details)
			 SELECT id, task_id, tool, command, requested_at, decided_at, decision, reason,
				 dedup_key, decided_by, rule_created, details FROM permission`,
			`DROP TABLE permission`,
			`ALTER TABLE permission_rebuilt RENAME TO permission`,
			`CREATE INDEX IF NOT EXISTS permission_pending ON permission (decided_at, requested_at)`,
		},
	},
	{
		// Whether a session has joined atrium. Until now gating was decided
		// once, when the session started, from its environment, so a session
		// that was not gated stayed ungated for its whole life. This lets a
		// session opt in or out while it is running, which means the gate has
		// to be state rather than an environment variable.
		name: "0011_task_gated",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN gated INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// Things to say to a running session. There is no channel into a
		// claude session from outside, so a message waits here until a hook
		// fires and can carry it back to the model.
		name: "0012_message",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS message (
				id           TEXT PRIMARY KEY,
				task_id      TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE,
				text         TEXT NOT NULL,
				created_at   TEXT NOT NULL,
				delivered_at TEXT,
				via          TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS message_pending ON message (task_id, delivered_at)`,
		},
	},
	{
		// Auto mode: approve without asking, still routed through atrium so
		// everything is written down.
		//
		// Per task, so one session is trusted for a stretch while the others
		// are not. Durable: losing it on a restart would start interrupting
		// again with no sign of why.
		name: "0013_task_auto_approve",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN auto_approve INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// Rules can now cover a directory instead of a command shape.
		//
		// "Let it work anywhere under this folder" was possible before only by
		// hand-writing a glob that also had to account for the quoting around
		// the path, which nobody gets right. A path rule says what it means.
		//
		// Existing rules default to command, which is what they all were.
		// Rules can cover a directory instead of a command shape, so the
		// uniqueness constraint has to include the kind: the same text is both
		// a valid command pattern and a valid directory, answering different
		// requests, and one must not overwrite the other.
		//
		// A rebuild rather than an ALTER: SQLite cannot change a UNIQUE
		// constraint in place. Same as 0010.
		//
		// The column add is a separate statement so a database that ran it in
		// an earlier build is not asked twice. The runner tolerates a duplicate
		// column.
		name: "0014_rule_kind",
		stmts: []string{
			`ALTER TABLE perm_rule ADD COLUMN kind TEXT NOT NULL DEFAULT 'command'`,
			`CREATE TABLE perm_rule_rebuilt (
				id         TEXT PRIMARY KEY,
				tool       TEXT NOT NULL,
				prefix     TEXT NOT NULL,
				decision   TEXT NOT NULL CHECK (decision IN ('approve','block')),
				reason     TEXT NOT NULL DEFAULT '',
				scope      TEXT NOT NULL DEFAULT '',
				kind       TEXT NOT NULL DEFAULT 'command'
				             CHECK (kind IN ('command','path')),
				created_at TEXT NOT NULL,
				hits       INTEGER NOT NULL DEFAULT 0,
				UNIQUE (tool, prefix, scope, kind)
			)`,
			`INSERT INTO perm_rule_rebuilt
				(id, tool, prefix, decision, reason, scope, kind, created_at, hits)
			 SELECT id, tool, prefix, decision, reason, scope,
				CASE WHEN kind = '' THEN 'command' ELSE kind END, created_at, hits
			 FROM perm_rule`,
			`DROP TABLE perm_rule`,
			`ALTER TABLE perm_rule_rebuilt RENAME TO perm_rule`,
		},
	},
	{
		// Atrium owns every runner it starts.
		//
		// Window mode hands the session to a terminal that then owns itself,
		// which costs attach, terminate and liveness: atrium never learns the
		// runner's process id, so the card cannot be stopped, watched or
		// checked. It was the seeded default before pty mode worked, so rows
		// created then are still on it.
		//
		// The column stays, and a row can be set back by hand for a runner
		// that insists on its own window.
		name: "0015_pty_by_default",
		stmts: []string{
			`UPDATE harness SET launch_mode = 'pty' WHERE launch_mode = 'window'`,
		},
	},
	{
		// How to ask a runner to exit, per runner.
		//
		// There is no common answer. A shell takes `exit` and a newline. Claude
		// takes control-d twice. Ollama and codex take it once. Sending the
		// wrong one leaves the process sitting there until the terminal is
		// closed underneath it, which is the thing an exit button exists to
		// avoid.
		//
		// Stored as tokens rather than bytes so the field is writable by hand:
		// `ctrl-d`, `enter`, or any literal text to type.
		name: "0016_harness_exit_keys",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN exit_keys TEXT NOT NULL DEFAULT '[]'`,
			`UPDATE harness SET exit_keys = '["ctrl-d","ctrl-d"]' WHERE id = 'claude'`,
			`UPDATE harness SET exit_keys = '["ctrl-d"]' WHERE id IN ('ollama','codex')`,
			`UPDATE harness SET exit_keys = '["exit","enter"]' WHERE id = 'shell'`,
		},
	},
	{
		// A command to run before the runner, whose environment the runner
		// inherits.
		//
		// The habit this replaces: open a terminal, run a shell function that
		// puts some toolchain on PATH, then start an agent from that shell so
		// it can see them. That works and cannot be done from a board.
		name: "0017_harness_prepare",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN prepare TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Settings that belong to the daemon rather than to any one card.
		//
		// A table rather than a column somewhere, because the first of these
		// is global auto mode and there will be more. Keys are strings and so
		// are values: nothing here is worth a schema change to add.
		name: "0018_setting",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS setting (
				key        TEXT PRIMARY KEY,
				value      TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
		},
	},
	{
		// What the operator calls a card, and whether it is a fixture.
		//
		// Tags are a JSON array in a text column rather than a table. The
		// board already holds every card in memory to group and sort them, so
		// a join would buy nothing, and this keeps the shape Postgres portable
		// the same way `overrides` already is.
		name: "0019_task_tags_pinned",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN tags TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE task ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// Terminals that come up with the daemon.
		//
		// A row per fixture rather than a JSON blob in settings, because these
		// are ordered, individually enabled, and edited one at a time. `sort`
		// is what "the dotfiles one is always first" means.
		//
		// task_id is a soft reference on purpose, with no foreign key. A
		// fixture describes what to start; the card it started last time may
		// have been swept, and that must not delete the fixture.
		name: "0020_fixture",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS fixture (
				id         TEXT PRIMARY KEY,
				label      TEXT NOT NULL DEFAULT '',
				harness    TEXT NOT NULL,
				cwd        TEXT NOT NULL DEFAULT '',
				resume     INTEGER NOT NULL DEFAULT 1,
				enabled    INTEGER NOT NULL DEFAULT 1,
				sort       REAL NOT NULL DEFAULT 0,
				theme      TEXT NOT NULL DEFAULT '',
				task_id    TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL
			)`,
		},
	},
	{
		// What a terminal looks like. Held on the card so a session keeps its
		// colors across a restart, which is the whole reason the operator
		// colors terminals in the first place: telling them apart at a
		// glance, permanently.
		name: "0021_task_theme",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN theme TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Which tone this card rings with. Stored on the card rather than in
		// the browser for the same reason its theme is: a session you know by
		// its sound has to sound the same in another browser and after a
		// restart, and the whole point is telling agents apart without
		// looking. Empty means the board-wide default for that kind of alert.
		name: "0022_task_sound",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN sound TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Off the board, still on the record.
		//
		// A dead card is swept so the finished column does not fill up all
		// day. Deleting it is the obvious way to do that and the wrong one:
		// the card and its whole audit log are the only account of what that
		// session ran and what it was allowed to do, and a board that throws
		// that away a minute after a session ends cannot answer "what have I
		// had running this week".
		//
		// Archiving separates the two questions. The board asks "what wants my
		// attention", and archived cards are not that. The history asks "what
		// has ever run here", and nothing has been lost to answer it.
		//
		// Indexed because every list query now excludes archived rows, which
		// on a machine that has been running for months is most of them.
		name: "0023_task_archived",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN archived_at TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS idx_task_archived ON task(archived_at)`,
		},
	},
	{
		// Where this work came from, when it came from somewhere.
		//
		// `external_id` has existed since 0005 and is written by nothing. It
		// survived the abandoned ledger adoption and it is exactly the right
		// column for "the identifier the system this came from already uses",
		// so it gets used rather than replaced.
		//
		// `source` is what that identifier means to whoever issued it, and
		// atrium never interprets it: `github`, `zendesk`, `ci` are strings
		// that become a badge. `url` is the way back to the thing itself,
		// which is the entire reverse direction worth building. See
		// docs/runtime/intake-design.md.
		//
		// The index is on the pair, because the pair is what deduplicates: the
		// same issue number means different work in two different trackers.
		//
		// `prompt_args` is on the harness for the same reason `resume_args`
		// is. There is no common way to hand a runner an opening instruction:
		// claude and codex take it as a bare argument and a shell would
		// try to execute it. A runner with nothing here cannot be given one,
		// and says so instead of being started with a prompt it will not read.
		name: "0024_intake_origin",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN source TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN url TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS idx_task_source_external ON task(source, external_id)`,
			`ALTER TABLE harness ADD COLUMN prompt_args TEXT NOT NULL DEFAULT '[]'`,
			// Seeding only reaches a row that does not exist yet, so an
			// existing database would keep an empty list forever. Guarded on
			// the empty list so an operator who has already written their own
			// is not overwritten by a later run.
			`UPDATE harness SET prompt_args = '["{prompt}"]'
			   WHERE id IN ('claude','codex') AND (prompt_args = '[]' OR prompt_args = '')`,
		},
	},
	{
		// An inbox: work that is real and has no session yet.
		//
		// No new status. `backlog` has been in the CHECK since 0001, has a
		// constant, and nothing has ever created a card in it, which is what
		// the board says in the comment above COLUMNS. An offered item is
		// exactly what that status was named for: on the board, not started.
		//
		// docs/runtime/intake-design.md argued for a new `offered` status and
		// enumerated the six it was not, skipping this one. Following that
		// would have meant rebuilding `task` to change a CHECK constraint, and
		// `task` is the parent of four ON DELETE CASCADE relationships. With
		// foreign keys on, DROP TABLE performs the implicit delete and fires
		// those cascades, so the rebuild pattern 0010 and 0014 use on child
		// tables would have taken every event, permission, message and launch
		// spec in the database with it. An unused status that already exists
		// is a better answer than a correct-looking migration with that in it.
		//
		// `prompt` is the instruction the card was raised with, held until
		// somebody presses start, because an offered card has no runner to
		// hand it to yet. Kept after the start rather than cleared: it is what
		// this card is for, and a start that failed should be repeatable.
		// `worktree` carries the suggested directory, which may not exist yet.
		//
		// `intake_key` is the deduplication key, and it is a separate column
		// rather than a unique index over (source, external_id) so that
		// uniqueness applies to intake and not to launching. Two deliberate
		// launches naming the same ticket are two pieces of work a human asked
		// for twice; two poll ticks reporting the same ticket are one. Only
		// intake writes this. Same shape and same reason as
		// permission.dedup_key, which 0001 already has.
		//
		// Partial so that everything not raised by intake shares the empty
		// string without colliding. SQLite and Postgres both take a partial
		// unique index, which the header of this file asks of every migration.
		name: "0025_intake",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN prompt TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN intake_key TEXT NOT NULL DEFAULT ''`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_task_intake_key
			   ON task(intake_key) WHERE intake_key <> ''`,
		},
	},
	{
		// A source is a command on a timer whose stdout is intake items.
		//
		// Shaped like `harness` on purpose, and for the same reason. A harness
		// row says how to start a runner without atrium knowing what claude
		// is. A source row says how to find work without atrium knowing what
		// GitHub is. Atrium holds an argv and an interval; `gh` holds the
		// token, in the keyring it already uses.
		//
		// That is the rule docs/runtime/intake-design.md states and this is what
		// enforces it: there is nowhere in this table to put a credential.
		//
		// The failure bookkeeping is three columns rather than a log, because
		// what the operator needs is on the row: when it last ran, what it
		// said when it broke, and how many times in a row. A source that has
		// failed three times running is switched off with the reason still
		// attached, since a source retrying forever against a script somebody
		// deleted is a daemon spawning a process every fifteen minutes to
		// produce the same error nobody is reading.
		name: "0026_source",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS source (
				id            TEXT PRIMARY KEY,
				label         TEXT NOT NULL DEFAULT '',
				enabled       INTEGER NOT NULL DEFAULT 0,
				cmd           TEXT NOT NULL,
				args          TEXT NOT NULL DEFAULT '[]',
				cwd           TEXT NOT NULL DEFAULT '',
				interval_secs INTEGER NOT NULL DEFAULT 900,
				last_run_at   TEXT NOT NULL DEFAULT '',
				last_error    TEXT NOT NULL DEFAULT '',
				last_count    INTEGER NOT NULL DEFAULT 0,
				failures      INTEGER NOT NULL DEFAULT 0,
				notes         TEXT NOT NULL DEFAULT '',
				created_at    TEXT NOT NULL
			)`,
		},
	},
	{
		// A session compacting is a thing that happened to it.
		//
		// Compaction is the moment a session forgets, and nothing on a card
		// recorded it. It answers a question that comes up by itself: why did
		// this agent stop knowing something it clearly knew an hour ago.
		//
		// A timeline event and not a status. It is a moment rather than a
		// state, so there is nothing for a card to sit in and nothing for a
		// lane to hold.
		//
		// This means rebuilding `event` to widen a CHECK, which SQLite cannot
		// alter in place. Safe here in a way it would not be on `task`:
		// `event` is a CHILD, nothing references it, so DROP TABLE cascades to
		// nothing. Same pattern and same reasoning as 0010.
		//
		// Worth knowing before adding the next kind: this constraint guards
		// against a typo in atrium's own code, since no caller ever supplies a
		// kind, and extending it costs a rebuild of the largest table in the
		// database. That is a fair price once and a bad habit.
		name: "0027_event_compacted",
		stmts: []string{
			`CREATE TABLE event_rebuilt (
				id      TEXT PRIMARY KEY,
				task_id TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE,
				at      TEXT NOT NULL,
				kind    TEXT NOT NULL
				          CHECK (kind IN ('created','submitted','prompted','perm-requested','perm-decided',
				                          'status-changed','output','notified','launched','exited',
				                          'compacted')),
				payload TEXT NOT NULL DEFAULT '{}'
			)`,
			`INSERT INTO event_rebuilt (id, task_id, at, kind, payload)
			 SELECT id, task_id, at, kind, payload FROM event`,
			`DROP TABLE event`,
			`ALTER TABLE event_rebuilt RENAME TO event`,
			`CREATE INDEX IF NOT EXISTS event_task_at ON event (task_id, at)`,
		},
	},
	{
		// Auto mode until a time, rather than until somebody remembers.
		//
		// "For the next hour" is the shape a temporary switch wants, and the
		// only reminder it had was a badge on a card.
		//
		// The deadline is checked when the permission chain runs and not by a
		// timer that turns it off. A timer that has to fire is a timer that
		// does not fire across a restart, and auto mode surviving a restart it
		// should not have survived is the failure that matters here. Reading
		// the clock at the moment of the decision cannot get that wrong.
		//
		// Empty means the switch has no deadline, which is what it did before
		// and still the default for turning it on by hand.
		name: "0028_auto_until",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN auto_until TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// What the session says it did, in its own words.
		//
		// This closes the largest hole in what atrium does. Everything an
		// agent reported landed in `needs-input`, so the board could not tell
		// "finished, go and look at the result" from "stuck, answer me", and
		// only a human moving a card by hand ever produced `done`. Sorting
		// those two apart afterwards means reading each one, which is the
		// thing a board exists to avoid.
		//
		// A recap is not a transcript and must not become one. It is the two
		// or three sentences a session would say if you asked it what it just
		// did, written once at the end, by the only party that knows.
		//
		// Bounded when it is written rather than here, because a TEXT column
		// with no limit is how a card ends up holding a diff.
		name: "0029_task_recap",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN recap TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN recap_at TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Things you say to an agent often enough to have got tired of typing.
		//
		// A card can be terminated, shelved, attached to and messaged, and all
		// of those are things ATRIUM does. None of them is the thing the
		// operator does repeatedly, which is send the same instruction to
		// whichever agent is in front of them: run the tests, write it up,
		// commit what you have.
		//
		// `after` is why this is not a saved snippet. `keep` leaves the
		// session up for whatever comes next; `exit` sends the prompt and then
		// the harness's own exit keys, which is the "write it up and go away"
		// case and the reason this needed building at all.
		//
		// Stored daemon side, which makes it the first operator-authored
		// content atrium keeps and hands back. The grouping-expression entry
		// in docs/backlog.md is about what that costs, and the answer here is
		// that these are different in kind: a grouping expression is CODE
		// evaluated in a browser with full page scope, and an action is TEXT
		// delivered to a runner. Storing the second one centrally does not
		// create the stored-XSS shape the first one would.
		name: "0030_card_action",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS card_action (
				id         TEXT PRIMARY KEY,
				label      TEXT NOT NULL,
				prompt     TEXT NOT NULL,
				after      TEXT NOT NULL DEFAULT 'keep'
				             CHECK (after IN ('keep','exit')),
				tag        TEXT NOT NULL DEFAULT '',
				runner     TEXT NOT NULL DEFAULT '',
				enabled    INTEGER NOT NULL DEFAULT 1,
				sort       INTEGER NOT NULL DEFAULT 0,
				created_at TEXT NOT NULL
			)`,
		},
	},
	{
		// A note is for YOU. Sending it is a second, separate act.
		//
		// The message queue already exists and does the opposite thing: it
		// fires as soon as there is anything to deliver, reaching the session
		// on its next tool call. A note is written now and sent when you say.
		//
		// What that buys is ordering. Three things thought of during a long
		// turn, sent as one instruction at the end, rather than three
		// interruptions in the middle. Claude Code takes input while it is
		// thinking, so the send is less urgent than it once was, and the
		// ordering is the part that still matters.
		//
		// One column rather than a note table, because the thing being asked
		// for is a scratch pad per card and not a list with its own lifecycle.
		// It accumulates while you type and empties when you send.
		name: "0031_task_note",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN note TEXT NOT NULL DEFAULT ''`,
			// Who a message is from.
			//
			// Empty means the operator, which is what every message written
			// before this was, and what `messageBanner` still says by default.
			//
			// Added HERE rather than when the peer bus needs it, because both
			// touch this one table and shipping two migrations against it two
			// patches apart is how a column ends up meaning slightly different
			// things depending on when the row was written.
			//
			// The banner has to be able to say who, and it has to say that it
			// was not the human, or a model reads a peer's request as an
			// instruction from you and acts on it with that authority.
			`ALTER TABLE message ADD COLUMN from_peer TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Why a card is waiting, which is not the same question as how long.
		//
		// `needs-input` is reached two ways and they mean opposite things. A
		// session that has just started is ready because it has done nothing
		// yet; a session that has finished a turn is ready because it has
		// done what you asked. The board said "finished its turn and wants
		// your next instruction" for both, so starting a session announced
		// that it had completed work it had not begun.
		//
		// A column rather than a read of the event log. The waiting list is
		// polled every five seconds and the answer is one fact per card, so
		// asking `event` for the last thing that happened before each status
		// change is a query per card per poll to learn something the status
		// change already knew.
		//
		// Empty means a turn ended, which is what every row written before
		// this was, and what the board still says by default.
		name: "0032_task_waiting_reason",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN waiting_reason TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// The mark a card wears on a desktop notification.
		//
		// Same argument as `theme` and `sound`, and it belongs beside them:
		// telling sessions apart without reading only works if the answer is
		// the same tomorrow and in another browser. A notification arrives
		// with the operating system's own chrome around it and one small
		// image, and until now every one of them carried the same A.
		//
		// Free text rather than a name from a list, holding whatever renders
		// in one glyph: a letter, a digit, an emoji. A fixed set would be
		// atrium deciding what a project can look like, which is the same
		// mistake `tags` already refuses to make. Bounded on the way in, and
		// drawn to a canvas, so nothing here is ever interpreted as markup.
		//
		// Empty means the atrium mark, which is what every card has until it
		// is given one.
		name: "0033_task_icon",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN icon TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// What happened the last time a fixture was asked to start.
		//
		// Fixtures start in the background so a slow runner cannot hold the
		// board up, which means a failure had nowhere to go but the daemon's
		// log. A fixture pointing at a directory that no longer exists was
		// therefore silent: the terminal you expect every morning is simply
		// not there, and finding out why meant reading stdout of a process
		// you did not start in a window you do not have.
		//
		// The same shape `source` already uses for the same reason: the row
		// that failed carries its own reason, so the page listing them is
		// also the page that answers why one is missing.
		name: "0034_fixture_last_run",
		stmts: []string{
			`ALTER TABLE fixture ADD COLUMN last_error TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE fixture ADD COLUMN last_run_at TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// WHICH conversation a fixture resumes, as opposed to whether it does.
		//
		// `resume` is a boolean and answered the wrong question. On means "the
		// id recorded on the card I started last time", which is a specific
		// conversation, and a fixture does not want a specific conversation.
		// It wants the terminal it had, and that id goes stale the moment
		// anything else starts a session in the directory, and points at
		// nothing once that transcript is deleted. Both fail the same silent
		// way: a fresh conversation, no error, and it repeats every restart.
		//
		// Three values. Empty means `latest`, which is what an existing
		// fixture with `resume` on should have been doing:
		//
		//   latest  the newest conversation in that directory
		//   card    the id recorded on the card, the old behavior
		//   (resume off is still the boolean, and means always fresh)
		name: "0035_fixture_resume_mode",
		stmts: []string{
			`ALTER TABLE fixture ADD COLUMN resume_mode TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// How much a card matters, which is the only judgement on this board.
		//
		// Every other axis is a FACT about the card: what it is doing, how long
		// it has waited, which status somebody filed it under, what repository
		// it is in. None of those can say "this one matters more than that one",
		// and some work cannot be got rid of and has to stay top of mind.
		//
		// `pinned` is the closest thing and is not this. Pinned is a boolean, so
		// five pinned cards are five equals, and it means "always show me this"
		// rather than "this outranks that". Bolting an ordering onto it would
		// quietly turn pinned into priority-1 and lose the fixture case.
		//
		// THREE VALUES AND NO NUMBER. Empty is normal, which is what every
		// existing row is and what most cards should stay:
		//
		//   high  say it out loud
		//   ''    normal, the default
		//   low   worth keeping, not worth looking at
		//
		// A number is more expressive and is a trap: it turns into a thing to
		// fiddle with, it needs tie-breaking, and nobody can tell 6 from 7 a
		// week later. Three levels never need a tie break and read at a glance.
		//
		// NO CHECK CONSTRAINT. This file uses CHECK only inside CREATE TABLE
		// (see `task.status` in 0001), and SQLite cannot add one by ALTER, so a
		// CHECK here would mean rebuilding the table the way 0010 and 0014 do,
		// to buy a guard the two writers already apply.
		//
		// `priority_at` is in the SAME migration on purpose. It is when the
		// judgement was made, and it is what lets the board fade a priority set
		// a month ago and forgotten: something marked high and untouched since
		// is not high any more. Shipping it later would be a second migration
		// against this table, which is how a column ends up meaning different
		// things depending on when the row was written. Read at display time
		// and never written back: nothing acts on priority, so there is no
		// moment for a sweep to expire it and no third timer in sweep.go.
		name: "0036_task_priority",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN priority TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN priority_at TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A card's share, so it survives the process that made it.
		//
		// One row per card, which is why `task_id` is the key rather than a
		// column: two addresses reaching one terminal is two things to
		// remember to stop, and the second one is the one you forget.
		//
		// NO FOREIGN KEY to task, deliberately. The row has to outlive the
		// card: a pruned card leaves a NAME reserved on somebody's zrok
		// account, and a cascade would delete the only record of a name that
		// nothing is ever going to ask for again. `StaleCardShares` is the
		// join that finds them, and it only works because the row is still
		// there to find.
		//
		// `wanted` is the whole feature. A shutdown releases the share and
		// leaves this set, so the next start puts it back. Stopping a share
		// clears it. Those two used to be the same operation, which is why a
		// restart took every share with it.
		name: "0037_card_share",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS card_share (
				task_id    TEXT PRIMARY KEY,
				kind       TEXT NOT NULL DEFAULT 'zrok',
				mode       TEXT NOT NULL CHECK (mode IN ('public','private')),
				namespace  TEXT NOT NULL DEFAULT '',
				name       TEXT NOT NULL DEFAULT '',
				token      TEXT NOT NULL DEFAULT '',
				address    TEXT NOT NULL DEFAULT '',
				wanted     INTEGER NOT NULL DEFAULT 1,
				created_at TEXT NOT NULL,
				bound_at   TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS idx_card_share_wanted ON card_share(wanted)`,
		},
	},
	{
		// Where a card's work came from, above the repo.
		//
		// `repo` and `branch` were already here and answer most of it. What
		// they cannot answer is WHICH `zrok`: two forks, or an internal mirror
		// beside the public one, are the same repo name under different orgs
		// on different hosts, and a board that groups by name alone puts them
		// in one pile.
		//
		// Filled in by whoever knows. A launcher that resolved a URL knows all
		// three; a session that joined on its own knows none of them and stays
		// empty, which is the same posture every other observed field takes.
		name: "0038_task_origin",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN org TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN host TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// What a URL means, as a row rather than as code.
		//
		// Every column but `pattern` is a template, and the templates are the
		// whole of atrium's knowledge of GitHub, Bitbucket, Jira or anything
		// else: there is none in the binary, and this table ships empty.
		//
		// `window_name` rather than `window` for the same reason the task table
		// spells it that way: WINDOW is a reserved word in SQL, and SQLite
		// forgives it while Postgres does not.
		name: "0039_recogniser",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS recogniser (
				id           TEXT PRIMARY KEY,
				label        TEXT NOT NULL DEFAULT '',
				enabled      INTEGER NOT NULL DEFAULT 0,
				rank         INTEGER NOT NULL DEFAULT 100,
				pattern      TEXT NOT NULL,
				kind         TEXT NOT NULL DEFAULT '',
				title        TEXT NOT NULL DEFAULT '',
				tags         TEXT NOT NULL DEFAULT '',
				cwd          TEXT NOT NULL DEFAULT '',
				prompt       TEXT NOT NULL DEFAULT '',
				branch       TEXT NOT NULL DEFAULT '',
				window_name  TEXT NOT NULL DEFAULT '',
				theme        TEXT NOT NULL DEFAULT '',
				fetch_cmd    TEXT NOT NULL DEFAULT '',
				fetch_args   TEXT NOT NULL DEFAULT '[]',
				fetch_cwd    TEXT NOT NULL DEFAULT '',
				notes        TEXT NOT NULL DEFAULT '',
				last_error   TEXT NOT NULL DEFAULT '',
				failures     INTEGER NOT NULL DEFAULT 0,
				last_used_at TEXT NOT NULL DEFAULT '',
				created_at   TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_recogniser_rank ON recogniser (rank)`,
		},
	},
	{
		// Codex can be resumed, and the row said it could not.
		//
		// The seed shipped codex with an empty `resume_args` and a note saying
		// to confirm the flag before enabling. It is `codex resume
		// <SESSION_ID>`, and the id is the same uuid codex hands every hook in
		// `session_id`, which is the one a card already records. So a codex
		// card has been carrying a usable resume id and refusing to use it.
		//
		// Seeding only reaches a row that does not exist, so an existing
		// database would keep the empty list forever. Guarded on the empty
		// list, the same way 0024 guarded `prompt_args`, so an operator who
		// has already written their own is not overwritten.
		//
		// NUMBERED 0040 rather than the 0039 it was written as. Five agents
		// each wrote a migration on top of 0038 at once, so five of them said
		// 0039. Nothing breaks either way, because a migration is recorded by
		// NAME and these names differ, but a list where the numbers stop
		// counting is a list that stops being read.
		name: "0040_codex_resume",
		stmts: []string{
			`UPDATE harness SET resume_args = '["resume","{resume}"]'
			   WHERE id = 'codex' AND (resume_args = '[]' OR resume_args = '')`,
		},
	},
	{
		// A terminal palette somebody brought with them.
		//
		// `task.theme` has held the NAME since `0021_task_theme`, and the
		// palette that name refers to was a table baked into the board's own
		// page. So the only way to have the colours you have used for years was
		// to edit the source, and the fifty two that shipped are one person's.
		//
		// A table rather than a settings key holding a blob, for the reason
		// every other keyed row here is a table: they are added, edited and
		// deleted one at a time, and a blob makes two people editing different
		// themes into one write that loses one of them.
		//
		// `palette` is JSON rather than twenty one columns because a palette is
		// read and written whole and never queried by colour. It is written by
		// the validator in `termtheme.go` rather than by a caller, so what is
		// in it is always twenty one hex strings and nothing else.
		//
		// NUMBERED 0041 rather than the 0039 it was written as, for the same
		// reason 0040_codex_resume above was renumbered.
		name: "0041_term_theme",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS term_theme (
				name       TEXT PRIMARY KEY,
				palette    TEXT NOT NULL,
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
		},
	},
	{
		// What a session needs right now, kept apart from what its card is for.
		//
		// An ask used to land in `why`, which is the field the operator writes
		// once and reads in a week. So a session asking a question destroyed
		// the standing answer to "what was I even doing", and the board drew
		// both in the same quiet italic line with nothing saying which it was
		// looking at.
		//
		// `ask_peer` is the session it was routed to, empty when it is on the
		// board for a human. That is what lets a card stopped on another
		// session read differently from one stopped on you.
		//
		// NUMBERED 0042 rather than the 0039 it was written as, for the same
		// reason 0040 and 0041 above were renumbered.
		name: "0042_task_ask",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN ask TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN ask_at TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN ask_peer TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Work queued for another machine. See `internal/store/dispatch.go`.
		//
		// Durable, unlike the room list beside it, and the difference is whose
		// fact it is. A room's cards belong to that room's database and a copy
		// here would be a second source of truth. A queued launch is THIS
		// machine's own record of something it asked for, and a promise that
		// evaporates when the hub restarts is not a queue.
		//
		// `token` is what makes a claim exclusive: minted on handout, cleared
		// on settle, and required on the way back. `attempts` is what stops a
		// permanently broken item being handed out forever.
		//
		// NUMBERED 0043 rather than the 0039 it was written as, for the same
		// reason 0040 through 0042 above were renumbered.
		name: "0043_dispatch",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS dispatch (
				id          TEXT PRIMARY KEY,
				room        TEXT NOT NULL,
				harness     TEXT NOT NULL,
				cwd         TEXT NOT NULL DEFAULT '',
				title       TEXT NOT NULL DEFAULT '',
				prompt      TEXT NOT NULL DEFAULT '',
				why         TEXT NOT NULL DEFAULT '',
				tags        TEXT NOT NULL DEFAULT '[]',
				window_name TEXT NOT NULL DEFAULT '',
				state       TEXT NOT NULL
				              CHECK (state IN ('queued','claimed','running','failed','cancelled')),
				token       TEXT NOT NULL DEFAULT '',
				attempts    INTEGER NOT NULL DEFAULT 0,
				card_id     TEXT NOT NULL DEFAULT '',
				card_url    TEXT NOT NULL DEFAULT '',
				error       TEXT NOT NULL DEFAULT '',
				created_at  TEXT NOT NULL,
				claimed_at  TEXT NOT NULL DEFAULT '',
				settled_at  TEXT NOT NULL DEFAULT ''
			)`,
			// The handout query, which runs on every check-in from every room.
			`CREATE INDEX IF NOT EXISTS idx_dispatch_room_state ON dispatch(room, state, created_at)`,
		},
	},
	{
		// A card's questions, one row each. See `internal/store/ask.go`.
		//
		// 0042 gave the ask three COLUMNS on the task row, which fixed it
		// destroying `why` and left it destroying the previous ASK instead: a
		// session that asked two things had the first overwritten, with
		// nothing anywhere recording that it had been asked. One column holds
		// one value and questions arrive one at a time, so this is a table,
		// keyed by card, the way `message` and `event` already are.
		//
		// `answered_at` is '' rather than NULL while the question stands, the
		// same choice `dispatch.settled_at` makes: one empty test everywhere
		// instead of a nullable column every reader has to remember.
		//
		// `peer` is per row because that is the whole point. A card can be
		// waiting on a peer for one thing and on a human for another, and an
		// answer settles the questions it was addressed to, not the card.
		//
		// The columns from 0042 STAY, as a mirror of the OLDEST outstanding
		// ask. The board, `fleet.go` and `atrium peers` read them today.
		// Nothing outside `ask.go` writes them, so they cannot disagree with
		// the table that feeds them.
		name: "0044_ask_table",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS ask (
				id          TEXT PRIMARY KEY,
				task_id     TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE,
				text        TEXT NOT NULL,
				peer        TEXT NOT NULL DEFAULT '',
				asked_at    TEXT NOT NULL,
				answered_at TEXT NOT NULL DEFAULT '',
				answered_by TEXT NOT NULL DEFAULT ''
			)`,
			// The query every read here runs: this card, still outstanding.
			`CREATE INDEX IF NOT EXISTS ask_open ON ask (task_id, answered_at)`,
			// CARRY WHAT IS ALREADY THERE. A card holding a live ask in the
			// old columns keeps it, because dropping the outstanding question
			// on upgrade is the exact loss this migration exists to stop.
			//
			// The id is derived from the card's rather than generated, since
			// SQL has no newID(), and the NOT EXISTS guard makes a re-run a
			// no-op without `INSERT OR IGNORE`, which Postgres does not have.
			//
			// `ask_at` can be empty on a row written before it was populated,
			// so it falls back to last_activity_at rather than storing a
			// timestamp that will not parse.
			`INSERT INTO ask (id, task_id, text, peer, asked_at, answered_at, answered_by)
			 SELECT '0044-' || task.id, task.id, task.ask, task.ask_peer,
			        CASE WHEN task.ask_at = '' THEN task.last_activity_at ELSE task.ask_at END,
			        '', ''
			 FROM task
			 WHERE task.ask != ''
			   AND NOT EXISTS (SELECT 1 FROM ask WHERE ask.task_id = task.id)`,
		},
	},
	{
		// HOW WIDE THIS CARD'S TERMINAL WAS WHEN IT WAS LAST STOPPED.
		//
		// A pseudo terminal used to open at a fixed hundred and twenty columns
		// and get resized by the first browser to attach, so every restart put
		// a stretch of output into the scrollback that was composed for a
		// terminal nobody was sitting at, with hard line breaks a third of the
		// way across the window. Reopening at the width the card was last
		// looked at means the resize a moment later is not a change at all.
		//
		// A column rather than a file, because the file it used to be read
		// from was the scrollback carryover, and that is gone.
		//
		// Written once per card per clean stop, never on the resize itself: a
		// browser sends a resize frame whenever anything on the page moves,
		// and that is not a rate anything should be writing to sqlite at.
		name: "0045_task_last_cols",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN last_cols INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// MAY ANOTHER SESSION TYPE INTO THIS CARD'S TERMINAL.
		//
		// On by default, because the operator's position is that the pty is
		// shared between himself and the agents, and a feature that has to be
		// switched on per card before two agents can talk is a feature nobody
		// switches on.
		//
		// It exists because the exclusions are real and per card rather than
		// global. A card lent over a share is the obvious one: the guest holds
		// that terminal, and a peer typing into it would be putting one
		// session's words in front of somebody who was handed exactly one
		// other session.
		name: "0046_task_peer_typing",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN peer_typing INTEGER NOT NULL DEFAULT 1`,
		},
	},
	{
		// WHICH MODEL A SESSION IS RUNNING ON, chosen once when it launched.
		//
		// Two columns for two different questions, which is why this is not
		// one.
		//
		// `harness.model_args` is what a runner can be ASKED for. It is
		// configuration, it is per runner, and it is empty for a shell, which
		// has no model and would try to execute the flag. It works exactly
		// like `prompt_args` and `resume_args` and for the same reason: there
		// is no common spelling, so the operator writes it once per runner.
		//
		// `task.model` is what this card WAS asked for. It is not a setting
		// and nothing on the form remembers it: the choice is one time with
		// respect to the harness and sticky with respect to the card. Held
		// here because `reopen.go` rebuilds a launch from the card after a
		// restart, and a model that was not written down is a session quietly
		// moved back to the default on the next restart.
		// The backfill is safe for exactly one reason: THE COLUMN IS NEW, so
		// every existing row holds the default and nobody could have chosen
		// anything for this to overwrite. It is still written to only touch a
		// row that is still empty, because a migration that would clobber an
		// operator's edit if it ever ran twice is one rewrite away from doing
		// it.
		//
		// Without it the feature is dead on arrival on every database that
		// already exists: `DefaultHarnesses` is seeded once on first run, so
		// an existing `claude` row would gain the column and no way to use it,
		// and asking for a model would be refused by the runner most likely to
		// be asked.
		//
		// `claude` and `codex` only. Both spell it `--model <name>`. Nothing
		// else is guessed at: a shell has no model, and ollama takes its model
		// as a positional argument that is already in `args`, so a flag
		// appended after it would be a second model on one command line.
		name: "0047_launch_model",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN model_args TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE task ADD COLUMN model TEXT NOT NULL DEFAULT ''`,
			`UPDATE harness SET model_args = '["--model","{model}"]'
			   WHERE id IN ('claude', 'codex')
			     AND (model_args IS NULL OR model_args = '' OR model_args = '[]')`,
		},
	},
	{
		// Add --strict-mcp-config to existing default Claude harnesses so connection
		// prompts do not block launches. DefaultHarnesses only seeds new databases.
		// Update both lists because resume_args replaces args; preserve custom lists.
		name: "0048_strict_mcp_config",
		stmts: []string{
			`UPDATE harness SET args = '["--strict-mcp-config"]'
			   WHERE id = 'claude'
			     AND (args IS NULL OR args = '' OR args = '[]')`,
			`UPDATE harness SET resume_args = '["--resume","{resume}","--strict-mcp-config"]'
			   WHERE id = 'claude'
			     AND resume_args = '["--resume","{resume}"]'`,
		},
	},
	{
		// Store the throwaway flag and optional promotion destination. Existing
		// cards default to permanent, with no pending move.
		name: "0049_throwaway",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN throwaway INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE task ADD COLUMN promote_to TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Backfill paste support for Claude and Codex, which enable it for the whole
		// session. The startup sequence can fall out of scrollback before attach.
		// Shells toggle the mode around prompts and keep using stream detection.
		// DefaultHarnesses only seeds new databases, so existing rows need this update.
		name: "0050_harness_bracketed_paste",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN bracketed_paste INTEGER NOT NULL DEFAULT 0`,
			`UPDATE harness SET bracketed_paste = 1 WHERE id IN ('claude', 'codex')`,
		},
	},
	{
		// WHERE A PINNED CARD SITS AMONG THE OTHER PINNED CARDS, decided by
		// hand and kept.
		//
		// `pinned` was already a boolean and that was the whole of it: pinned
		// cards floated above the rest and then sorted among themselves by
		// whatever the surrounding sort said, which is activity or name. Both
		// of those move. A bucket you arranged on purpose and that rearranges
		// itself overnight is not one, so the order has to be a number
		// somebody set rather than a consequence of one.
		//
		// WRITTEN AS A WHOLE LIST, in one transaction, rather than as a
		// position per card. A drop moves one row and renumbers the rest, and
		// sending each of those as its own request is how half a reorder lands
		// and the bucket ends up in an order nobody chose. One request, one
		// transaction, and either the new order is there or the old one is.
		//
		// Every existing pinned card starts at 0, so they stay in whatever
		// order they are in today until the first drag gives them one, and
		// ties fall back to the sort underneath. Zero is also what an unpinned
		// card carries, which costs nothing: the order is only ever read
		// within the pinned set.
		name: "0051_pin_order",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN pin_order INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// Which package this runner is installed from, so atrium can find out
		// whether a newer one is published WITHOUT RUNNING THE RUNNER.
		//
		// On the row rather than in a table of runner names, which is the same
		// rule the intake source that this replaces kept: atrium drives claude,
		// codex, ollama and bare shells as peers and learns nothing about any
		// of them. What it learns here is what an operator wrote in a field.
		//
		// Empty means this runner has no version atrium can ask about, which
		// is the correct answer for a bare shell and for anything installed by
		// a platform installer.
		name: "0052_harness_package",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN package TEXT NOT NULL DEFAULT ''`,
			`UPDATE harness SET package = '@anthropic-ai/claude-code'
			   WHERE package = '' AND cmd LIKE '%claude%'`,
			`UPDATE harness SET package = '@openai/codex'
			   WHERE package = '' AND cmd LIKE '%codex%'`,
		},
	},
	{
		// WHERE A REPOSITORY LIVES ON THIS MACHINE, declared rather than
		// rediscovered. See `docs/runtime/providers-design.md`.
		//
		// The operator names a provider and everything refers to it by that
		// string, so the NAME is the primary key rather than a ULID with a name
		// beside it. Same rule `docs/runtime/scm-design.md` states for import identity
		// across machines: identity is by name, not by id. The cost is that
		// renaming is a delete plus an add, which the dialog says on the field.
		//
		// `kind` carries no CHECK. Adding a second provider type would then be
		// a table rebuild, because SQLite cannot alter a constraint in place,
		// and the requirement is explicit that the type is a field and not an
		// assumption. Validation lives in Go, where a new value is one line in
		// a slice.
		//
		// `name_key`, `org_key` and `repo_key` are lowercase COLUMNS rather
		// than COLLATE NOCASE. The schema is written to stay Postgres portable
		// and NOCASE is SQLite's own spelling. They are also what stops
		// `Dovholuknf/Atrium` and `dovholuknf/atrium` becoming two rows for one
		// directory on a Windows filesystem.
		//
		// There is no `path` column and no `org` table. A path is derived from
		// root plus org plus repo, and orgs are SELECT DISTINCT: an org is a
		// directory that happens to hold repos, and storing one would mean
		// deciding what an empty org folder is.
		name: "0053_provider",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS provider (
				name          TEXT PRIMARY KEY,
				name_key      TEXT NOT NULL,
				kind          TEXT NOT NULL DEFAULT 'git',
				root          TEXT NOT NULL DEFAULT '',
				worktrees     INTEGER NOT NULL DEFAULT 0,
				worktree_root TEXT NOT NULL DEFAULT '',
				host          TEXT NOT NULL DEFAULT '',
				enabled       INTEGER NOT NULL DEFAULT 1,
				exclude       TEXT NOT NULL DEFAULT '',
				max_repos     INTEGER NOT NULL DEFAULT 0,
				last_error    TEXT NOT NULL DEFAULT '',
				last_scan_at  TEXT NOT NULL DEFAULT '',
				last_scan     TEXT NOT NULL DEFAULT '',
				created_at    TEXT NOT NULL,
				updated_at    TEXT NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_provider_name_key ON provider (name_key)`,
			`CREATE TABLE IF NOT EXISTS provider_repo (
				provider   TEXT NOT NULL REFERENCES provider(name) ON DELETE CASCADE,
				org        TEXT NOT NULL DEFAULT '',
				repo       TEXT NOT NULL,
				org_key    TEXT NOT NULL DEFAULT '',
				repo_key   TEXT NOT NULL,
				hidden     INTEGER NOT NULL DEFAULT 0,
				adopted_at TEXT NOT NULL,
				notes      TEXT NOT NULL DEFAULT '',
				PRIMARY KEY (provider, org_key, repo_key)
			)`,
			`CREATE INDEX IF NOT EXISTS idx_provider_repo_provider ON provider_repo (provider)`,
		},
	},
	{
		// THE SHELL STOPS BEING A RUNNER.
		//
		// It was a second answer to a question the machine had already
		// answered. A shell is a property of the machine: the `shell_command`
		// setting, or `internal/shellpick` when that is empty, read FRESH by
		// `shellFor` every time one is opened. This row was a copy of that
		// taken on first run and then frozen, so changing the setting moved
		// the shell on every card and left this one starting the program that
		// was found months ago.
		//
		// It fitted the shape badly besides. A runner is a command, a way to
		// resume, a way to be given a prompt and a model, hooks and a rules
		// file, and a shell has none of those.
		//
		// DELETED RATHER THAN DISABLED, because a disabled row is a thing to
		// wonder about later. A shell is still one press away on any card's
		// terminal, which is where somebody wants one: beside the agent, in
		// its directory.
		//
		// Only the seeded row. `id = 'shell'` is the one atrium wrote; a
		// runner somebody made themselves that happens to start a shell is
		// theirs and is left alone. Cards that ran under it keep their
		// `runner` name, which is an attribute and not a reference, so their
		// history reads the same as it always did.
		name: "0053_shell_is_not_a_runner",
		stmts: []string{
			`DELETE FROM harness WHERE id = 'shell'`,
		},
	},
	{
		// An explicit binary path per runner, so availability does not depend on
		// the room process PATH.
		//
		// A runner installed on a machine can still be invisible to the room
		// because the directory it landed in was not on the PATH the room was
		// started with. An explicit path is the per-room answer, and it makes
		// availability the question of whether this path exists on this room
		// rather than whether a name resolves. Empty keeps PATH resolution of
		// `cmd`, which is what every existing row wants. See
		// docs/fabric/runner-scoping-design.md.
		name: "0054_harness_bin_path",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN bin_path TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// WHO STARTED THIS CARD, kept so a worker can address its launcher back.
		//
		// Two columns rather than one: the
		// HANDLE names the parent for a peer message and prints on the card, and
		// the ID is the direct link the board can click to. Both empty on a card
		// nobody launched, which is every card written before this existed and
		// every session that joined on its own.
		//
		// Room-tagged as `room~id` when the parent lives on another room, the same
		// form the aggregate view builds. Written once, by `SetLineage`, at launch
		// time; not observed, so a reconnect never clears it; not an override, so
		// a `SetOverrides` with an empty value cannot delete it.
		name: "0055_task_lineage",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN spawned_by TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN spawned_by_id TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// WHAT A WORKER OWES ITS LAUNCHER, and whether atrium can reach a card at
		// all. See docs/runtime/a2a-reliability-design.md.
		//
		// `reported_at` is the last time the card said something to its launcher:
		// a structured report, or a peer message to it. A turn that ends later than
		// the last prompt with nothing newer here is a silent stop.
		//
		// `report_sha` is the commit a `done` report named, and `report_unverified`
		// is set when that commit is not in the card's worktree. Accepted and
		// flagged rather than refused, because a worker that committed in another
		// worktree is doing its job.
		//
		// The two `seen_at` columns are the hooks that can carry a queued message
		// back to the model, stamped the first time each one is heard from. A
		// runner that should have hooks and a card that has shown none is the
		// claude session started from a shell without them.
		//
		// `prompted_at` is the last prompt, stamped by `appendEvent` for every
		// `prompted` event, so the silent-stop check does not have to find it in a
		// window of recent events that a long turn pushes it out of.
		//
		// `a2a_notice` is the dedupe for automatic notices: one row per worker,
		// source and the key of the event that created it, so a notice is sent
		// once however many times its trigger is seen.
		name: "0056_a2a_reliability",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN reported_at TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN report_sha TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN report_unverified INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE task ADD COLUMN tool_hook_seen_at TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN stop_hook_seen_at TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN prompted_at TEXT NOT NULL DEFAULT ''`,
			`CREATE TABLE IF NOT EXISTS a2a_notice (
				worker_id  TEXT NOT NULL,
				source     TEXT NOT NULL,
				key        TEXT NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY (worker_id, source, key)
			)`,
		},
	},
	{
		// Whether the operator has seen a card's latest turn, and the open
		// questions that turn asked. See docs/runtime/seen-design.md.
		//
		// A table of its own rather than columns on `task`, because every column
		// there changes `taskColumns`, `scanTask` and the insert's placeholder
		// count, and several branches are adding to it at once. One row per
		// card, read for the whole list in one query and gone with the card.
		//
		// 0057 because 0055 and 0056 are taken by claude/a2a-reliability.
		name: "0057_turn_seen",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS turn_seen (
				task_id            TEXT PRIMARY KEY REFERENCES task(id) ON DELETE CASCADE,
				turn_ended_at      TEXT NOT NULL DEFAULT '',
				seen_at            TEXT NOT NULL DEFAULT '',
				seen_via           TEXT NOT NULL DEFAULT '',
				questions          TEXT NOT NULL DEFAULT '[]',
				questions_unparsed INTEGER NOT NULL DEFAULT 0,
				questions_at       TEXT NOT NULL DEFAULT '',
				answered_at        TEXT NOT NULL DEFAULT '',
				answered_via       TEXT NOT NULL DEFAULT ''
			)`,
		},
	},
	{
		// THE WORK LEDGER: who was handed what, where it is, and who said it
		// was done. See docs/runtime/work-ledger-design.md and ledger.go.
		//
		// Two tables of their own rather than columns on `task`, for the reason
		// `turn_seen` gives. And NO foreign key to `task`, in either table: the
		// ledger is the record of what was delegated and has to outlive the
		// card that did it, so pruning a card never deletes its item.
		//
		// `work_item` is one row per launched card, keyed on the card id. It
		// copies what it needs to be read alone (handle, title, worktree, the
		// launcher's handle) when it is created.
		//
		// `work_log` is the item's bounded history. `client_id` makes a retried
		// report one row: NULL when there is none, which both SQLite and
		// Postgres treat as distinct in a UNIQUE constraint.
		name: "0058_work_ledger",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS work_item (
				task_id            TEXT PRIMARY KEY,
				handle             TEXT NOT NULL DEFAULT '',
				title              TEXT NOT NULL DEFAULT '',
				worktree           TEXT NOT NULL DEFAULT '',
				launcher_id        TEXT NOT NULL DEFAULT '',
				launcher_handle    TEXT NOT NULL DEFAULT '',
				arbiter_id         TEXT NOT NULL DEFAULT '',
				arbiter_handle     TEXT NOT NULL DEFAULT '',
				brief              TEXT NOT NULL DEFAULT '',
				brief_path         TEXT NOT NULL DEFAULT '',
				state              TEXT NOT NULL
				                     CHECK (state IN ('open','reported','reopened','ended-without-report',
				                                      'accepted','abandoned','superseded')),
				state_at           TEXT NOT NULL,
				state_by           TEXT NOT NULL DEFAULT '',
				revision           INTEGER NOT NULL DEFAULT 1,
				generation         INTEGER NOT NULL DEFAULT 1,
				ended_generation   INTEGER NOT NULL DEFAULT 0,
				latest_report_id   TEXT NOT NULL DEFAULT '',
				accepted_report_id TEXT NOT NULL DEFAULT '',
				outputs            TEXT NOT NULL DEFAULT '{}',
				continued_in       TEXT NOT NULL DEFAULT '',
				continues          TEXT NOT NULL DEFAULT '',
				inferred           INTEGER NOT NULL DEFAULT 0,
				created_at         TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS work_item_state ON work_item (state, state_at)`,
			`CREATE INDEX IF NOT EXISTS work_item_arbiter ON work_item (arbiter_id, state)`,
			`CREATE TABLE IF NOT EXISTS work_log (
				id        TEXT PRIMARY KEY,
				task_id   TEXT NOT NULL,
				at        TEXT NOT NULL,
				kind      TEXT NOT NULL CHECK (kind IN ('report','say','instruction','verdict','atrium')),
				by        TEXT NOT NULL DEFAULT '',
				status    TEXT NOT NULL DEFAULT '',
				text      TEXT NOT NULL DEFAULT '',
				outputs   TEXT NOT NULL DEFAULT '',
				report_id TEXT NOT NULL DEFAULT '',
				note      TEXT NOT NULL DEFAULT '',
				client_id TEXT,
				UNIQUE (task_id, client_id)
			)`,
			`CREATE INDEX IF NOT EXISTS work_log_task_at ON work_log (task_id, at)`,
		},
	},
	{
		// THE AFTER-RESTART WAKE: one prompt per card, typed into its terminal
		// once the card's runner is back after a restart. See
		// docs/runtime/restart-wake.md and restartwake.go.
		//
		// Durable because the restart it is about ends the process that took it.
		// One row per card, so a newer wake replaces an older one. A card
		// deleted takes its wake with it. `expires_at` and `expired_at` are
		// unused: wakes do not expire, and the columns stay so a database that
		// already ran this migration needs no second one.
		name: "0059_restart_wake",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS restart_wake (
				task_id    TEXT PRIMARY KEY REFERENCES task(id) ON DELETE CASCADE,
				text       TEXT NOT NULL,
				queued_by  TEXT NOT NULL DEFAULT '',
				queued_at  TEXT NOT NULL,
				expires_at TEXT NOT NULL,
				expired_at TEXT
			)`,
		},
	},
	{
		// A MESSAGE CAN ASK TO WAIT FOR THE TURN TO END, and a runner says
		// whether it takes typed input mid-turn at all.
		//
		// `atrium_say` types as soon as the input line is empty, mid-turn or
		// not. `when: "done"` keeps the old rule for one message, and
		// `wait_turn` is that choice written down, so the permission hook
		// leaves it for the Stop hook even after a restart. A runner with
		// `mid_turn_input` off falls back to done for every message.
		//
		// DefaultHarnesses only seeds new databases, so the two runners known
		// to take input mid-turn are switched on here as well.
		name: "0060_say_when",
		stmts: []string{
			`ALTER TABLE message ADD COLUMN wait_turn INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE harness ADD COLUMN mid_turn_input INTEGER NOT NULL DEFAULT 0`,
			`UPDATE harness SET mid_turn_input = 1 WHERE id IN ('claude', 'codex')`,
		},
	},
	{
		// THE CACHE KEEP-ALIVE: a card's switch, and every refresh it cost. See
		// docs/runtime/cache-keepalive-design.md and keepalive.go.
		//
		// Tables of their own rather than columns on task, because a card that
		// never ran Claude has no row and no opinion. `keepalive_card.state` is
		// `on`, `off` or one of the `stopped:` reasons, and `state_at` is when it
		// last changed, which is also the anchor a hand re-enable restarts the
		// budget from. The ledger is persisted because the point of it is the
		// week's cost.
		name: "0061_cache_keepalive",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS keepalive_card (
				task_id  TEXT PRIMARY KEY REFERENCES task(id) ON DELETE CASCADE,
				state    TEXT NOT NULL,
				state_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS keepalive_refresh (
				id           TEXT PRIMARY KEY,
				task_id      TEXT NOT NULL,
				resume_id    TEXT NOT NULL DEFAULT '',
				fork_session TEXT NOT NULL DEFAULT '',
				at           TEXT NOT NULL,
				model        TEXT NOT NULL DEFAULT '',
				outcome      TEXT NOT NULL,
				context      INTEGER NOT NULL DEFAULT 0,
				ttl_left_s   INTEGER NOT NULL DEFAULT 0,
				spent_before REAL NOT NULL DEFAULT 0,
				budget       REAL NOT NULL DEFAULT 0,
				cache_read   INTEGER NOT NULL DEFAULT 0,
				cache_write  INTEGER NOT NULL DEFAULT 0,
				input        INTEGER NOT NULL DEFAULT 0,
				output       INTEGER NOT NULL DEFAULT 0,
				cost         REAL NOT NULL DEFAULT 0,
				prices       TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS keepalive_refresh_task_at ON keepalive_refresh (task_id, at)`,
			`CREATE INDEX IF NOT EXISTS keepalive_refresh_at ON keepalive_refresh (at)`,
		},
	},
	{
		// WHEN A CARD'S LAST TURN ENDED: the moment it went from working to
		// waiting. The silent-stop check needs a turn that ended after the last
		// prompt, because a prompt that starts no turn (a built-in slash command
		// such as `/model`) owes nobody a report, and neither does a card a
		// restart resumed onto an idle prompt. `waiting_since` cannot say this: a
		// restart resets it with no turn run.
		//
		// A table of its own for the reason 0057 gives. Seeded from the event
		// log, so a card that really did stop without reporting before this
		// landed still reads stuck.
		name: "0062_turn_end",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS turn_end (
				task_id  TEXT PRIMARY KEY REFERENCES task(id) ON DELETE CASCADE,
				ended_at TEXT NOT NULL
			)`,
			`INSERT OR IGNORE INTO turn_end (task_id, ended_at)
				SELECT task_id, MAX(at) FROM event
				WHERE kind = 'status-changed'
				  AND json_extract(payload, '$.to') = 'needs-input'
				  AND json_extract(payload, '$.from') IN ('running', 'needs-permission')
				  AND task_id IN (SELECT id FROM task)
				GROUP BY task_id`,
		},
	},
	{
		// TOKEN USE ON RECORD: one row per turn a card's runner took, summed
		// from its own transcript, and one per keep-alive refresh. See
		// usage.go and internal/daemon/usage.go.
		//
		// A row per turn and not per reply, so a card that runs for a month is
		// thousands of rows and not hundreds of thousands. No foreign key: the
		// point is history, and forgetting a card must not forget what it
		// spent. `cause` is what started the turn, `after_resume` marks the
		// first turn of a runner that was started on a resume.
		name: "0063_session_usage",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS session_usage (
				id             TEXT PRIMARY KEY,
				task_id        TEXT NOT NULL,
				resume_id      TEXT NOT NULL DEFAULT '',
				started_at     TEXT NOT NULL,
				ended_at       TEXT NOT NULL,
				cause          TEXT NOT NULL,
				after_resume   INTEGER NOT NULL DEFAULT 0,
				model          TEXT NOT NULL DEFAULT '',
				replies        INTEGER NOT NULL DEFAULT 0,
				input          INTEGER NOT NULL DEFAULT 0,
				output         INTEGER NOT NULL DEFAULT 0,
				cache_write_5m INTEGER NOT NULL DEFAULT 0,
				cache_write_1h INTEGER NOT NULL DEFAULT 0,
				cache_read     INTEGER NOT NULL DEFAULT 0,
				context        INTEGER NOT NULL DEFAULT 0,
				last_message   TEXT NOT NULL DEFAULT '',
				cost           REAL NOT NULL DEFAULT 0,
				prices         TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS session_usage_task_at ON session_usage (task_id, ended_at)`,
		},
	},
	{
		// A CARD'S ALIAS: the short name the operator mentions it by, `sa89` or
		// `dotfiles`, where the handle is something the board made up. A column
		// on `task` because every read of a card wants it and the peer
		// resolution matches on it. Unique among LIVE cards only, which no
		// constraint can say, so `SetAlias` checks it. The index is for that
		// check and for resolution. See alias.go and docs/backlog-2.md item 35.
		name: "0064_task_alias",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN alias TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS task_alias ON task (alias)`,
		},
	},
	{
		// LAUNCH OPTIONS: a thinking effort, and extra argv and environment
		// passed through as given. See docs/runtime/launch-options-design.md.
		//
		// On `harness`, how a runner is ASKED for an effort, the way 0047 added
		// `model_args`, and the env var names for a runner that takes model or
		// effort that way. On `task`, what this card WAS asked for, so a reopen
		// replays it exactly as it replays `task.model`.
		//
		// The backfill touches the `claude` and `codex` rows only, and only while
		// still empty, as 0047 does: claude takes `--effort`, codex a config
		// override. Nothing else is guessed at.
		name: "0065_launch_options",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN effort_args TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE harness ADD COLUMN model_env TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE harness ADD COLUMN effort_env TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN effort TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN launch_args TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE task ADD COLUMN launch_env TEXT NOT NULL DEFAULT '{}'`,
			`UPDATE harness SET effort_args = '["--effort","{effort}"]'
			   WHERE id = 'claude'
			     AND (effort_args IS NULL OR effort_args = '' OR effort_args = '[]')`,
			`UPDATE harness SET effort_args = '["-c","model_reasoning_effort={effort}"]'
			   WHERE id = 'codex'
			     AND (effort_args IS NULL OR effort_args = '' OR effort_args = '[]')`,
		},
	},
	{
		// WHAT THIS ROOM OWES ANOTHER ROOM: a message or a launcher notice to a
		// card there that could not be carried when it was sent, because the
		// hub or that room was not answering. On the SENDER'S room, because the
		// hub holds nothing. A sent row is deleted, so the table only ever holds
		// what is owed. `to_card` is the target's card id on its room when it
		// is known, which it always is for a launcher notice. See relay.go in
		// internal/daemon and docs/fabric/cross-room-say-design.md.
		name: "0066_relay_outbox",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS relay_outbox (
				id         TEXT PRIMARY KEY,
				from_task  TEXT NOT NULL DEFAULT '',
				from_wire  TEXT NOT NULL,
				to_room    TEXT NOT NULL,
				to_name    TEXT NOT NULL,
				to_card    TEXT NOT NULL DEFAULT '',
				text       TEXT NOT NULL,
				when_word  TEXT NOT NULL DEFAULT '',
				source     TEXT NOT NULL,
				created_at TEXT NOT NULL,
				attempts   INTEGER NOT NULL DEFAULT 0,
				last_error TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS relay_outbox_at ON relay_outbox (created_at)`,
		},
	},
	{
		// WHY A CARD WEARS NO ALIAS, when its default was already held by a
		// live card: `@saorch is already the alias of ...`. Written when the
		// default is refused, cleared by any SetAlias. See alias.go and
		// docs/backlog-2.md item 47.
		name: "0067_task_alias_note",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN alias_note TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// `owed_at` is the last prompt that made this card owe its launcher a
		// report: its opening prompt or a message from the launcher, and nothing
		// else. `prompted_at` stays the last prompt from anyone. The backfill
		// keeps a debt that is open today open, on the old wider basis.
		name: "0068_owed_at",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN owed_at TEXT NOT NULL DEFAULT ''`,
			`UPDATE task SET owed_at = prompted_at WHERE owed_at = '' AND prompted_at != ''`,
		},
	},
	{
		// A SAY'S LIFECYCLE ON RECORD: sent, the handle it resolved to, queued,
		// delivered and by which channel, and a reply asked for that is still
		// owed. Separate from `owed_at`, which is a report owed to a launcher.
		// See docs/runtime/say-lifecycle-design.md.
		name: "0069_say",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS say (
				id           TEXT PRIMARY KEY,
				from_task    TEXT NOT NULL DEFAULT '',
				from_wire    TEXT NOT NULL,
				to_task      TEXT NOT NULL DEFAULT '',
				to_wire      TEXT NOT NULL DEFAULT '',
				to_input     TEXT NOT NULL,
				via          TEXT NOT NULL,
				room         TEXT NOT NULL DEFAULT '',
				door         TEXT NOT NULL,
				preview      TEXT NOT NULL,
				chars        INTEGER NOT NULL,
				when_word    TEXT NOT NULL DEFAULT '',
				state        TEXT NOT NULL CHECK (state IN
					('sent','queued','delivered','held','handed','unconfirmed','refused','unresolved')),
				channel      TEXT NOT NULL DEFAULT '',
				message_id   TEXT NOT NULL DEFAULT '',
				relay_id     TEXT NOT NULL DEFAULT '',
				note         TEXT NOT NULL DEFAULT '',
				reply_wanted INTEGER NOT NULL DEFAULT 0,
				replied_at   TEXT NOT NULL DEFAULT '',
				lapsed       INTEGER NOT NULL DEFAULT 0,
				reset_at     TEXT NOT NULL DEFAULT '',
				reset_kind   TEXT NOT NULL DEFAULT '',
				sent_at      TEXT NOT NULL,
				queued_at    TEXT NOT NULL DEFAULT '',
				delivered_at TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS say_to ON say (to_task, sent_at)`,
			`CREATE INDEX IF NOT EXISTS say_from ON say (from_task, sent_at)`,
			`CREATE INDEX IF NOT EXISTS say_message ON say (message_id)`,
			`CREATE INDEX IF NOT EXISTS say_relay ON say (relay_id)`,
		},
	},
	{
		// How tall a card's terminal was when it was last stopped, beside
		// last_cols. Zero for a card that has never recorded one.
		name: "0070_task_last_rows",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN last_rows INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// The last moment a person did something to a card and what they did, and
		// when a card was parked: no process, status kept. Empty means never.
		name: "0071_human_at_parked_at",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN human_at TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN human_via TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN parked_at TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// WHO A CARD REPORTS TO, AS NAMED. `report_to` is the handle, alias or card
		// id a launch was told to report to, kept as given beside the resolved
		// launcher in spawned_by and spawned_by_id. Every delivery to the launcher
		// resolves it again, so a director relaunched under the same alias is still
		// reached. Empty on every card that reports to whoever launched it.
		name: "0072_task_report_to",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN report_to TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Who a turn's spend files under, kept on the row because a culled worker's
		// card and tags are gone. No default, so rows from before read NULL.
		name: "0073_usage_grouping",
		stmts: []string{
			`ALTER TABLE session_usage ADD COLUMN dept TEXT`,
			`ALTER TABLE session_usage ADD COLUMN launcher TEXT`,
			`ALTER TABLE session_usage ADD COLUMN launcher_id TEXT`,
		},
	},
	{
		// The room's own record of each card's usage-limit percent, for the usage
		// tab's first paint. Written only when a figure changes, pruned on the sweep.
		name: "0074_limit_reading",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS limit_reading (
				task_id   TEXT NOT NULL,
				kind      TEXT NOT NULL,
				pct       INTEGER NOT NULL,
				resets_at TEXT NOT NULL DEFAULT '',
				at        TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS limit_reading_card ON limit_reading (task_id, kind, at)`,
			`CREATE INDEX IF NOT EXISTS limit_reading_at ON limit_reading (at)`,
		},
	},
	{
		// The merged-cull mark on a work item: which merge covered it, when the
		// room will cull it, and who held it. Empty text is "never". See
		// merged.go.
		name: "0075_work_merged_cull",
		stmts: []string{
			`ALTER TABLE work_item ADD COLUMN merged_at     TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE work_item ADD COLUMN merged_into   TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE work_item ADD COLUMN merged_sha    TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE work_item ADD COLUMN merged_branch TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE work_item ADD COLUMN cull_at       TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE work_item ADD COLUMN held_by       TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// SOMEBODY ASKED THIS CARD'S RUNNER TO EXIT, and nothing has launched it
		// since. The one thing that keeps a card or a fixture down across a
		// restart (store.ExitAsked). A column, not an event, because events can be
		// routed to the cold sink or compacted away by kind, and losing this
		// silently brings every exited card back. Carried over from the
		// `exit-asked` events ff747683 wrote, where the newest of those and a
		// launch is the ask.
		name: "0076_task_exit_asked",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN exit_asked_at TEXT NOT NULL DEFAULT ''`,
			`UPDATE task SET exit_asked_at = (
				SELECT e.at FROM event e WHERE e.task_id = task.id AND (e.kind = 'launched' OR
					(e.kind = 'notified' AND e.payload LIKE '%"by":"exit-asked"%'))
				ORDER BY e.at DESC, e.id DESC LIMIT 1)
			 WHERE exit_asked_at = '' AND (
				SELECT e.kind FROM event e WHERE e.task_id = task.id AND (e.kind = 'launched' OR
					(e.kind = 'notified' AND e.payload LIKE '%"by":"exit-asked"%'))
				ORDER BY e.at DESC, e.id DESC LIMIT 1) = 'notified'`,
		},
	},
	{
		// One row per terminal start, so an exit is filed once. A table rather than
		// columns on task because a card holds a runner and a shell at once and is
		// started again many times: the key is the start, not the card. filed_at is
		// marked in the same transaction as the exit event. No foreign key: a row
		// for a card that was pruned is harmless and a host may report one late.
		// See ptyrun.go.
		name: "0077_pty_run",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS pty_run (
				run_id     TEXT PRIMARY KEY,
				task_id    TEXT NOT NULL,
				kind       TEXT NOT NULL CHECK (kind IN ('runner','shell')),
				host       TEXT NOT NULL DEFAULT '',
				started_at TEXT NOT NULL,
				filed_at   TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS pty_run_task ON pty_run (task_id, started_at)`,
		},
	},
	{
		// The pulls index: one row per PR review run. An index over a run folder,
		// never a finding. See prs.go.
		name: "0078_pr_review",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS pr_review (
				id             TEXT PRIMARY KEY,
				run_dir        TEXT NOT NULL UNIQUE,
				url            TEXT NOT NULL DEFAULT '',
				why            TEXT NOT NULL DEFAULT '',
				host           TEXT NOT NULL,
				org            TEXT NOT NULL,
				repo           TEXT NOT NULL,
				number         INTEGER NOT NULL,
				reviewed_head  TEXT NOT NULL DEFAULT '',
				observed_head  TEXT NOT NULL DEFAULT '',
				observed_state TEXT NOT NULL DEFAULT ''
					CHECK (observed_state IN ('', 'open', 'merged', 'closed')),
				observed_title TEXT NOT NULL DEFAULT '',
				observed_author TEXT NOT NULL DEFAULT '',
				checked_at     TEXT NOT NULL DEFAULT '',
				check_error    TEXT NOT NULL DEFAULT '',
				walker_task    TEXT NOT NULL DEFAULT '',
				archived_at    TEXT NOT NULL DEFAULT '',
				state          TEXT NOT NULL DEFAULT 'queued'
					CHECK (state IN ('queued', 'fetching', 'running', 'ready', 'failed', 'aborted')),
				run_state      TEXT NOT NULL DEFAULT '',
				run_error      TEXT NOT NULL DEFAULT '',
				cost_usd       REAL NOT NULL DEFAULT 0,
				started_at     TEXT NOT NULL DEFAULT '',
				ready_at       TEXT NOT NULL DEFAULT '',
				second_state   TEXT NOT NULL DEFAULT 'none'
					CHECK (second_state IN ('none', 'pending', 'done', 'failed')),
				second_summary TEXT NOT NULL DEFAULT '',
				second_error   TEXT NOT NULL DEFAULT '',
				created_at     TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS pr_review_pr ON pr_review (host, org, repo, number)`,
		},
	},
	{
		// The review recipe, with a seeded default so a fresh database reviews with
		// no setup. INSERT OR IGNORE: a recipe the operator edited or deleted is
		// not put back by a later start, because this migration never runs twice.
		name: "0079_pr_recipe",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS pr_recipe (
				name         TEXT PRIMARY KEY,
				match        TEXT NOT NULL DEFAULT '',
				harness      TEXT NOT NULL,
				panel        TEXT NOT NULL,
				verify_at    TEXT NOT NULL DEFAULT 'med' CHECK (verify_at IN ('high', 'med', 'low', 'none')),
				critics      TEXT NOT NULL DEFAULT '[]',
				second       TEXT NOT NULL DEFAULT '',
				walker_brief TEXT NOT NULL,
				budget_usd   REAL NOT NULL DEFAULT 3.0,
				turns_cap    INTEGER NOT NULL DEFAULT 12,
				updated_at   TEXT NOT NULL
			)`,
			`INSERT OR IGNORE INTO pr_recipe
				(name, match, harness, panel, verify_at, critics, second, walker_brief,
				 budget_usd, turns_cap, updated_at)
			 VALUES ('default', '', 'claude', '` + DefaultPRPanel + `', 'med', '[]', '',
				'` + walkerBriefSeeded + `', 3.0, 12, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))`,
		},
	},
	{
		// AUTOCOMPACT: how a runner is told the size at which it compacts its own
		// context. Atrium computes the value per card from its context limit plus 10
		// percent, so the runner's compaction is the backstop behind the new-context
		// cycle. Backfilled for the claude row only, while still empty: claude takes
		// `--autocompact <size>`. Nothing else is guessed at.
		name: "0080_harness_autocompact",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN autocompact_args TEXT NOT NULL DEFAULT '[]'`,
			`UPDATE harness SET autocompact_args = '["--autocompact","{autocompact}"]'
			   WHERE id = 'claude'
			     AND (autocompact_args IS NULL OR autocompact_args = '' OR autocompact_args = '[]')`,
		},
	},
	{
		// The forge a provider's host speaks, and an optional command NAME for it.
		// No CHECK: the list is `ProviderForges` in Go. Empty forge means infer from
		// the host. Never a token.
		name: "0081_provider_forge",
		stmts: []string{
			`ALTER TABLE provider ADD COLUMN forge TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE provider ADD COLUMN forge_cmd TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// WHERE A PR ROW STANDS WITH THE HUB'S CLAIM TABLE: '' for a room with no hub, 'claimed', 'pending' for a row
		// made while the hub could not be reached (asked again when it returns), or 'folded into <room>' for one the
		// hub says another room owns.
		name: "0082_pr_claim",
		stmts: []string{
			`ALTER TABLE pr_review ADD COLUMN claim TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A ROOM KEEPS NO FORGE CONFIGURATION. The forge CLIs and their logins are the hub's, so the per-room host and
		// command name the board used to save are gone.
		name: "0083_drop_room_forge_config",
		stmts: []string{
			`DELETE FROM setting WHERE key LIKE 'forge.%'`,
		},
	},
	{
		// A CARD MOVED BETWEEN ROOMS. `moved_to` is on the old card, `moved_from` on the new one, each as `room~id`. The
		// freeze holds a card for the length of a move, and its queue takes everything said to it meanwhile, each with
		// its id so the other room can drop a repeat.
		name: "0084_room_move",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN moved_to TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN moved_from TEXT NOT NULL DEFAULT ''`,
			`CREATE TABLE IF NOT EXISTS card_freeze (
				task_id     TEXT PRIMARY KEY,
				move_id     TEXT NOT NULL,
				frozen_at   TEXT NOT NULL,
				lease_until TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS freeze_queue (
				seq        INTEGER PRIMARY KEY AUTOINCREMENT,
				id         TEXT NOT NULL UNIQUE,
				task_id    TEXT NOT NULL,
				text       TEXT NOT NULL,
				from_peer  TEXT NOT NULL DEFAULT '',
				wait_turn  INTEGER NOT NULL DEFAULT 0,
				created_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS freeze_queue_task ON freeze_queue (task_id, seq)`,
			`CREATE TABLE IF NOT EXISTS move_seen (
				msg_id  TEXT PRIMARY KEY,
				task_id TEXT NOT NULL,
				seen_at TEXT NOT NULL
			)`,
		},
	},
	{
		// THE RUNNER LAYER OF THE CONTEXT LIMIT, in thousands of tokens. 0 means none: the board default
		// applies. See docs/backlog/ui/u-new-context-bar-on-rows.md.
		name: "0085_harness_context_limit",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN context_limit_k INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// THE CONTEXT CYCLE replaced the automatic new context and the 150k warn line. Their settings go. The new
		// ones (context_limits, context_handoff_dir) are plain setting rows and need no DDL. A DELETE is the same
		// on a re-run. See docs/runtime/context-cycle-design.md.
		name: "0086_context_cycle",
		stmts: []string{
			`DELETE FROM setting WHERE key IN ('auto_new_context', 'auto_new_context_k', 'auto_new_context_idle_s',
				'context_ceiling_k', 'context_threshold_k')`,
		},
	},
	{
		// THE COMMAND LINE a launched card's runner was started with, as JSON, for the card details. Empty for a
		// card atrium did not launch.
		name: "0087_launch_cmd",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN launch_cmd TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A CARD'S INVENTORY: everything the room made for the card, so finish removes exactly that and a sweep
		// can find what a crash left. `seq` counts per card. `freed_at` is set when the thing is gone, with what
		// removing it said in `freed_err`. `bytes` is the size last measured, -1 before any measure.
		name: "0088_card_resources",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS card_resources (
				card        TEXT NOT NULL,
				seq         INTEGER NOT NULL,
				kind        TEXT NOT NULL,
				ref         TEXT NOT NULL,
				detail      TEXT NOT NULL DEFAULT '',
				made_at     TEXT NOT NULL,
				freed_at    TEXT NOT NULL DEFAULT '',
				freed_err   TEXT NOT NULL DEFAULT '',
				bytes       INTEGER NOT NULL DEFAULT -1,
				measured_at TEXT NOT NULL DEFAULT '',
				PRIMARY KEY (card, seq)
			)`,
		},
	},
	{
		// THE REPO A LINK THAT NAMES NONE OPENS IN, "host/org/repo", for a Zendesk ticket or a Discourse topic.
		// Empty is a scratch folder of the card's own.
		name: "0089_recogniser_default_repo",
		stmts: []string{
			`ALTER TABLE recogniser ADD COLUMN default_repo TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A HELD SAY KEEPS ITS KIND, `fyi` or empty, so a launcher's fyi held for a room that was not answering
		// still makes no report owed when it lands. See promptOwes.
		name: "0090_relay_kind",
		stmts: []string{
			`ALTER TABLE relay_outbox ADD COLUMN kind TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// ANSWERS TO A CARD'S OPEN QUESTIONS, drafted from the peek and not yet sent. On the card, not in a browser,
		// so the phone and a second window see the same drafts. One JSON text: the board owns its shape.
		name: "0091_task_answer_drafts",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN answer_drafts TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// WHAT ATRIUM TYPED OR QUEUED INTO A SESSION, AND WHAT THE TURN AFTER IT COST. One row per delivery with its
		// cause kind, the card it came from and the card it went to. The next Stop of the target reads the turn's
		// usage off the transcript and lands it here: tokens, an estimated dollar figure, and what the reply was
		// (work, text, ack or none). Several deliveries inside one turn share its cost, on the first. `message.cause`
		// is the kind a queued message was queued with, empty when nobody said. See delivery.go.
		name: "0092_delivery_cost",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS delivery (
				id             TEXT PRIMARY KEY,
				task_id        TEXT NOT NULL,
				from_name      TEXT NOT NULL DEFAULT '',
				kind           TEXT NOT NULL,
				at             TEXT NOT NULL,
				message_id     TEXT NOT NULL DEFAULT '',
				costed_at      TEXT NOT NULL DEFAULT '',
				group_id       TEXT NOT NULL DEFAULT '',
				model          TEXT NOT NULL DEFAULT '',
				replies        INTEGER NOT NULL DEFAULT 0,
				input          INTEGER NOT NULL DEFAULT 0,
				output         INTEGER NOT NULL DEFAULT 0,
				cache_write_5m INTEGER NOT NULL DEFAULT 0,
				cache_write_1h INTEGER NOT NULL DEFAULT 0,
				cache_read     INTEGER NOT NULL DEFAULT 0,
				cost           REAL NOT NULL DEFAULT 0,
				reply          TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS delivery_task_costed ON delivery (task_id, costed_at, at)`,
			`CREATE INDEX IF NOT EXISTS delivery_at ON delivery (at)`,
			`ALTER TABLE message ADD COLUMN cause TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A SAY KEEPS ITS TEXT, cut at SayTextLen bytes, for the chatter list in a card's details. A row from before
		// this has none and shows its preview. `chars` still says how long the whole say was.
		name: "0093_say_text",
		stmts: []string{
			`ALTER TABLE say ADD COLUMN text TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// HOW OFTEN EACH BOARD CONTROL IS USED, per day, so a cut is made from data. Written by POST /v1/usage.
		name: "0094_board_usage",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS board_usage (
				control TEXT NOT NULL,
				day     TEXT NOT NULL,
				n       INTEGER NOT NULL,
				PRIMARY KEY (control, day)
			)`,
		},
	},
	{
		// WHETHER A CARD IS PARALLEL WORK OR KEPT OPEN, decided at launch. `work` is what atrium_launch_worker
		// stamps: atrium exits its runner once its branch merges. Empty is atrium_launch's, never exited by atrium.
		name: "0095_task_lifetime",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN lifetime TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// WHERE THE LAUNCHER WORKS when it is on another room of this machine, as the hub read it from the launcher's
		// card. Only ever compared with git, to tell a worker its commits are visible to the launcher already.
		name: "0096_task_spawned_by_dir",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN spawned_by_dir TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// THE BRANCH A CARD WAS LAUNCHED ON, read from its checkout at launch. The card launched on a branch may push
		// it among its launcher's family. See daemon/hubremote.go pushKin.
		name: "0097_task_launch_branch",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN launch_branch TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// THE ROOM'S MIRROR OF ITS ITEMS, and the outbox that carries each revision to the hub, which owns them. An
		// outbox row is keyed (item_id, revision, state), so a replayed push is the same row. See item.go.
		name: "0098_item_mirror",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS item_mirror (
				item_id           TEXT PRIMARY KEY,
				task_id           TEXT NOT NULL,
				generation        INTEGER NOT NULL DEFAULT 1,
				state             TEXT NOT NULL CHECK (state IN ('queued','running','blocked','finished')),
				revision          INTEGER NOT NULL,
				owner_kind        TEXT NOT NULL CHECK (owner_kind IN ('session','role','human')),
				owner             TEXT NOT NULL DEFAULT '',
				created_by        TEXT NOT NULL DEFAULT '',
				note              TEXT NOT NULL DEFAULT '',
				unblock_msg       TEXT NOT NULL DEFAULT '',
				unblock_delivered INTEGER NOT NULL DEFAULT 0,
				created_at        TEXT NOT NULL,
				updated_at        TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS item_mirror_task ON item_mirror (task_id, created_at)`,
			`CREATE TABLE IF NOT EXISTS item_outbox (
				item_id    TEXT NOT NULL,
				revision   INTEGER NOT NULL,
				state      TEXT NOT NULL,
				body       TEXT NOT NULL,
				created_at TEXT NOT NULL,
				attempts   INTEGER NOT NULL DEFAULT 0,
				last_error TEXT NOT NULL DEFAULT '',
				PRIMARY KEY (item_id, revision, state)
			)`,
		},
	},
	{
		// ITEMS, PART 2b: what the stuck timers and the one-time re-delivery need to remember, per revision. They are
		// cleared when the item moves, because a new revision is a new stall. See item.go.
		name: "0099_item_stuck",
		stmts: []string{
			`ALTER TABLE item_mirror ADD COLUMN unblock_text   TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE item_mirror ADD COLUMN unblock_at     TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE item_mirror ADD COLUMN retyped_at     TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE item_mirror ADD COLUMN stuck_alerted  TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE item_mirror ADD COLUMN missed_owner   INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE item_mirror ADD COLUMN missed_worker  INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// A WAIT A RESTART CAN GIVE BACK: the `waiting_since` a card had when it went dead or done. A resume comes up
		// through running and back to waiting, and each of those cleared the clock, so every deploy re-rang every card
		// that was already waiting. Cleared when a person speaks to the card. See waitcarry.go.
		name: "0100_waiting_carry",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS waiting_carry (
				task_id TEXT PRIMARY KEY REFERENCES task(id) ON DELETE CASCADE,
				since   TEXT NOT NULL
			)`,
		},
	},
	{
		// `shelved` becomes `paused`: no agent running, and it CAN be resumed (a dead card cannot).
		//
		// The status CHECK in 0001 lists the old word and SQLite cannot alter one, while a rebuild of `task` would
		// fire the ON DELETE CASCADE of every child table (see 0025). So the CHECK text in sqlite_master is widened
		// in place, which is the procedure SQLite documents for this, and the rows are then rewritten. Tolerant: a
		// CHECK that already lists `paused` is left alone, rows already `paused` are untouched, and every status
		// that is not `shelved` is never read.
		name: "0101_status_paused",
		fn:   migratePausedStatus,
	},
	{
		// ITEMS, STAGE 3: a pool's item waits for a card, so it names the pool and keeps the brief it will be typed.
		// task_id is empty until a card takes it. See item.go and daemon/item_pool.go.
		name: "0102_item_pool",
		stmts: []string{
			`ALTER TABLE item_mirror ADD COLUMN pool  TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE item_mirror ADD COLUMN brief TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS item_mirror_pool ON item_mirror (pool, state)`,
		},
	},
	{
		// ITEM LIFECYCLE L1: the backlog id an assignment is attached to, so every revision's push says it and a push that
		// lands out of order still attaches. Empty is an assignment no backlog item named, which the hub files as adhoc.
		name: "0103_item_work_id",
		stmts: []string{
			`ALTER TABLE item_mirror ADD COLUMN work_id TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A turn Claude Code started itself (a finished background shell, a monitor event) rings nobody. See
		// TurnQuestions.Own and docs/changes/u-no-ready-on-task-notification.md.
		name: "0104_turn_seen_own",
		stmts: []string{
			`ALTER TABLE turn_seen ADD COLUMN turn_own INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// A RUNNER THAT QUEUES A LINE TYPED MID-TURN is not typed into mid-turn. See docs/runtime/agent-messaging.md and
		// the queued_box findings in docs/terminal/queued-box-findings.md. DefaultHarnesses only seeds new databases,
		// so claude, the one runner measured to queue, is switched on here as well.
		name: "0105_harness_queues_mid_turn",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN queues_mid_turn INTEGER NOT NULL DEFAULT 0`,
			`UPDATE harness SET queues_mid_turn = 1 WHERE id = 'claude'`,
		},
	},
	{
		// A SAY TYPED INTO A RUNNER'S QUEUED BOX, and not yet read, is state `typed`. The CHECK on say.state cannot be
		// altered in place, so the table is rebuilt, the pattern of 0010 and 0014. A rerun finds say_new gone and the
		// new CHECK already in place, and does the same copy.
		name: "0106_say_typed",
		stmts: []string{
			`DROP TABLE IF EXISTS say_new`,
			`CREATE TABLE say_new (
				id           TEXT PRIMARY KEY,
				from_task    TEXT NOT NULL DEFAULT '',
				from_wire    TEXT NOT NULL,
				to_task      TEXT NOT NULL DEFAULT '',
				to_wire      TEXT NOT NULL DEFAULT '',
				to_input     TEXT NOT NULL,
				via          TEXT NOT NULL,
				room         TEXT NOT NULL DEFAULT '',
				door         TEXT NOT NULL,
				preview      TEXT NOT NULL,
				chars        INTEGER NOT NULL,
				when_word    TEXT NOT NULL DEFAULT '',
				state        TEXT NOT NULL CHECK (state IN
					('sent','queued','delivered','held','handed','unconfirmed','refused','unresolved','typed')),
				channel      TEXT NOT NULL DEFAULT '',
				message_id   TEXT NOT NULL DEFAULT '',
				relay_id     TEXT NOT NULL DEFAULT '',
				note         TEXT NOT NULL DEFAULT '',
				reply_wanted INTEGER NOT NULL DEFAULT 0,
				replied_at   TEXT NOT NULL DEFAULT '',
				lapsed       INTEGER NOT NULL DEFAULT 0,
				reset_at     TEXT NOT NULL DEFAULT '',
				reset_kind   TEXT NOT NULL DEFAULT '',
				sent_at      TEXT NOT NULL,
				queued_at    TEXT NOT NULL DEFAULT '',
				delivered_at TEXT NOT NULL DEFAULT '',
				text         TEXT NOT NULL DEFAULT ''
			)`,
			`INSERT INTO say_new (id, from_task, from_wire, to_task, to_wire, to_input, via, room, door, preview, chars,
				when_word, state, channel, message_id, relay_id, note, reply_wanted, replied_at, lapsed, reset_at,
				reset_kind, sent_at, queued_at, delivered_at, text)
				SELECT id, from_task, from_wire, to_task, to_wire, to_input, via, room, door, preview, chars,
				when_word, state, channel, message_id, relay_id, note, reply_wanted, replied_at, lapsed, reset_at,
				reset_kind, sent_at, queued_at, delivered_at, text FROM say`,
			`DROP TABLE say`,
			`ALTER TABLE say_new RENAME TO say`,
			`CREATE INDEX IF NOT EXISTS say_to ON say (to_task, sent_at)`,
			`CREATE INDEX IF NOT EXISTS say_from ON say (from_task, sent_at)`,
			`CREATE INDEX IF NOT EXISTS say_message ON say (message_id)`,
			`CREATE INDEX IF NOT EXISTS say_relay ON say (relay_id)`,
		},
	},
	{
		// THE KEY A LAUNCH WAS MADE UNDER, so a retry of a launch whose answer was lost finds the card the first attempt
		// filed instead of starting a second. Not unique: a key older than the replay window is ignored, and a new card
		// may be filed under it. See store/launchkey.go.
		name: "0107_task_launch_key",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN launch_key TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS task_launch_key ON task (launch_key) WHERE launch_key != ''`,
		},
	},
	{
		// THE FOLDERS A TASK OF AN ITEM RAN IN, one row each, so a folder is removed only by what made it. See
		// store/cardhome.go.
		name: "0108_card_home",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS card_home (
				path       TEXT PRIMARY KEY,
				backlog_id TEXT NOT NULL,
				task_id    TEXT NOT NULL,
				attempt    INTEGER NOT NULL DEFAULT 1,
				card       TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				state      TEXT NOT NULL DEFAULT 'live' CHECK (state IN ('live','kept','removed')),
				reason     TEXT NOT NULL DEFAULT '',
				owed       TEXT NOT NULL DEFAULT '',
				outputs    TEXT NOT NULL DEFAULT '[]',
				kind       TEXT NOT NULL DEFAULT 'task' CHECK (kind IN ('worktree','scratch','task','throwaway'))
			)`,
			`CREATE INDEX IF NOT EXISTS card_home_state ON card_home (state)`,
			`CREATE INDEX IF NOT EXISTS card_home_task ON card_home (backlog_id, task_id)`,
		},
	},
	{
		// CARD HOMES, C1: the ledger gains the clone, branch and start a worktree home was made from, the last size walk,
		// and when the folder was removed. See docs/runtime/card-home-design.md section 2.
		name: "0109_card_home_c1",
		stmts: []string{
			`ALTER TABLE card_home ADD COLUMN id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE card_home ADD COLUMN clone TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE card_home ADD COLUMN branch TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE card_home ADD COLUMN base TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE card_home ADD COLUMN bytes INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE card_home ADD COLUMN files INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE card_home ADD COLUMN measured_at TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE card_home ADD COLUMN removed_at TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS card_home_card ON card_home (card)`,
		},
	},
	{
		// THE SHA-256 OF THE GIT TOKEN EACH CARD WAS LAUNCHED WITH, so a runner kept by the pty host still has a good one after the
		// room restarts. See store/gittoken.go.
		name: "0110_card_git_token",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS card_git_token (
				card      TEXT PRIMARY KEY,
				token_hash TEXT NOT NULL,
				minted_at TEXT NOT NULL
			)`,
		},
	},
	{
		// THE SCRATCH FOLDER ATRIUM MADE FOR A CARD, one row each, so cull removes only what atrium made. See
		// store/scratch.go.
		name: "0111_card_scratch",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS card_scratch (
				path       TEXT PRIMARY KEY,
				card       TEXT NOT NULL,
				created_at TEXT NOT NULL,
				state      TEXT NOT NULL DEFAULT 'live' CHECK (state IN ('live','removed'))
			)`,
			`CREATE INDEX IF NOT EXISTS card_scratch_card ON card_scratch (card)`,
		},
	},
	{
		// THE REVIEW A CARD HOLDS AND ITS FINDINGS. See store/card_review.go.
		name: "0112_card_review",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS card_review (
				card       TEXT PRIMARY KEY,
				base       TEXT NOT NULL,
				merge_base TEXT NOT NULL DEFAULT '',
				files      TEXT NOT NULL DEFAULT '[]',
				created_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS card_finding (
				card       TEXT NOT NULL,
				num        INTEGER NOT NULL,
				cat        TEXT NOT NULL,
				kind       TEXT NOT NULL DEFAULT '',
				origin     TEXT NOT NULL DEFAULT '',
				site       TEXT NOT NULL DEFAULT '',
				title      TEXT NOT NULL DEFAULT '',
				edits      TEXT NOT NULL DEFAULT '[]',
				note       TEXT NOT NULL DEFAULT '',
				footer     TEXT NOT NULL DEFAULT '',
				diff       TEXT NOT NULL DEFAULT '',
				base_diff  TEXT NOT NULL DEFAULT '',
				lines      INTEGER NOT NULL DEFAULT 0,
				grp        TEXT NOT NULL DEFAULT 'single' CHECK (grp IN ('single','batch')),
				state      TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('waiting','queued','applied','kept','withdrawn','vetoed')),
				reason     TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				PRIMARY KEY (card, num)
			)`,
		},
	},
	{
		// ONE DOCUMENT SHARED PUBLICLY, a snapshot with its own folder. See store/docshares.go.
		name: "0113_doc_share",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS doc_share (
				id         TEXT PRIMARY KEY,
				task_id    TEXT NOT NULL,
				path       TEXT NOT NULL,
				namespace  TEXT NOT NULL,
				name       TEXT NOT NULL,
				token      TEXT NOT NULL DEFAULT '',
				address    TEXT NOT NULL DEFAULT '',
				dir        TEXT NOT NULL,
				wanted     INTEGER NOT NULL DEFAULT 1 CHECK (wanted IN (0, 1)),
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL,
				expires_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS doc_share_task ON doc_share (task_id)`,
		},
	},
	{
		// A codex card scrolls back. The alternate screen has no scrollback in xterm.js, so codex starts with
		// `--no-alt-screen`. Guarded on the value the seed shipped, so an operator's own list is kept.
		name: "0114_codex_no_alt_screen",
		stmts: []string{
			`UPDATE harness SET args = '["--no-alt-screen"]' WHERE id = 'codex' AND (args = '[]' OR args = '')`,
			`UPDATE harness SET resume_args = '["resume","--no-alt-screen","{resume}"]'
			   WHERE id = 'codex' AND resume_args = '["resume","{resume}"]'`,
		},
	},
	{
		// When a runner last started on the card, so a room brings it back after a crash. See daemon/reopen.go.
		name: "0115_task_live_at",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN live_at TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// An alias names one card on a room, live or not. Keeps it on the newest card and clears it from the rest.
		name: "0116_alias_one_card",
		stmts: []string{
			`UPDATE task SET alias = '' WHERE alias != '' AND EXISTS (
				SELECT 1 FROM task n WHERE n.alias = task.alias AND
					(n.created_at > task.created_at OR (n.created_at = task.created_at AND n.id > task.id)))`,
		},
	},
	{
		// How a clone forks a runner's conversation. Claude's is its resume list with --fork-session after the
		// id, so an operator's own list is kept. Guarded on an empty value, so a recipe written by hand stays.
		name: "0117_harness_fork",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN fork_args TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE harness ADD COLUMN fork_copy TEXT NOT NULL DEFAULT ''`,
			`UPDATE harness SET fork_args = replace(resume_args, '"{resume}"', '"{resume}","--fork-session"'), fork_copy = 'claude'
			   WHERE id = 'claude' AND fork_args = '[]' AND resume_args LIKE '%"{resume}"%'`,
			`UPDATE harness SET fork_args = '["fork","--no-alt-screen","{resume}"]'
			   WHERE id = 'codex' AND fork_args = '[]' AND resume_args = '["resume","--no-alt-screen","{resume}"]'`,
		},
	},
	{
		// Where the room reads a runner's login and what fixes it, f-runner-login-expiry. Seeded for the two rows
		// that have a reader, guarded on an empty value so a row edited by hand stays.
		name: "0118_harness_login",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN login_read TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE harness ADD COLUMN login_fix TEXT NOT NULL DEFAULT ''`,
			`UPDATE harness SET login_read = 'claude', login_fix = 'claude auth login'
			   WHERE id = 'claude' AND login_read = '' AND login_fix = ''`,
			`UPDATE harness SET login_read = 'codex', login_fix = 'codex login --device-auth'
			   WHERE id = 'codex' AND login_read = '' AND login_fix = ''`,
		},
	},
	{
		// How many files a done report left uncommitted or untracked in the card's worktree, f-done-dirty-worktree.
		name: "0119_task_report_dirty",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN report_dirty INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		name: "0120_task_done_leftovers",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN done_skipped TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN done_unverified TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN skipped_filed TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// THE BOARD NO LONGER COUNTS ITS CONTROLS. Nothing read 0094_board_usage but its own dialog.
		name: "0121_drop_board_usage",
		stmts: []string{
			`DROP TABLE IF EXISTS board_usage`,
		},
	},
	{
		name: "0122_artifact",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS artifact (
				task_id  TEXT NOT NULL,
				kind     TEXT NOT NULL,
				ref      TEXT NOT NULL,
				label    TEXT NOT NULL DEFAULT '',
				source   TEXT NOT NULL DEFAULT '',
				bytes    INTEGER NOT NULL DEFAULT 0,
				first_at TEXT NOT NULL,
				last_at  TEXT NOT NULL,
				extra    TEXT NOT NULL DEFAULT '',
				PRIMARY KEY (task_id, kind, ref)
			)`,
		},
	},
	{
		name: "0123_room_event",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS room_event (
				seq        INTEGER PRIMARY KEY AUTOINCREMENT,
				kind       TEXT NOT NULL,
				key        TEXT NOT NULL DEFAULT '',
				sender     TEXT NOT NULL DEFAULT '',
				method     TEXT NOT NULL,
				path       TEXT NOT NULL,
				body       TEXT NOT NULL DEFAULT '',
				at         TEXT NOT NULL,
				sent_at    TEXT NOT NULL DEFAULT '',
				attempts   INTEGER NOT NULL DEFAULT 0,
				last_error TEXT NOT NULL DEFAULT ''
			)`,
		},
	},
	{
		// THE REMOTE A CARD'S CHECKOUT CAME FROM, which the board groups by project. Filled at startup by
		// BackfillGitInfo.
		name: "0124_task_origin",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN origin TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A GATE is an ask that names the verb waiting on the human and the stage it waits at, so Your queue reads the
		// verb from the agent instead of guessing it from a recap. Mirrored onto the task the way 0042 mirrors the ask.
		name: "0125_ask_gate",
		stmts: []string{
			`ALTER TABLE ask ADD COLUMN verb TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE ask ADD COLUMN stage TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN ask_verb TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN ask_stage TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// The seeded walker brief named one person. A default recipe still holding it gets the generic one.
		name: "0126_walker_brief_generic",
		stmts: []string{
			`UPDATE pr_recipe SET walker_brief = '` + DefaultWalkerBrief + `'
			 WHERE name = 'default' AND walker_brief = '` + walkerBriefSeeded + `'`,
		},
	},
	{
		// WHICH LAYOUT A CARD HOME IS IN. Empty is the first one, `<root>/<slug>-<id6>/work`. See store/cardhome.go.
		name: "0127_card_home_layout",
		stmts: []string{
			`ALTER TABLE card_home ADD COLUMN layout TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A PR review has no spend limit unless the human sets one, and 0 is none. A recipe at the old 3.0 default gets 0.
		name: "0128_pr_recipe_no_budget",
		stmts: []string{
			`UPDATE pr_recipe SET budget_usd = 0 WHERE budget_usd = 3.0`,
		},
	},
}

// migratePausedStatus widens task.status's CHECK to accept 'paused' and renames the stored value.
func migratePausedStatus(tx *sql.Tx) error {
	var def string
	err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'task'`).Scan(&def)
	if err != nil {
		return err
	}
	if !strings.Contains(def, "'paused'") && strings.Contains(def, "'shelved'") {
		widened := strings.Replace(def, "'shelved'", "'shelved','paused'", 1)
		var ver int
		if err := tx.QueryRow(`PRAGMA schema_version`).Scan(&ver); err != nil {
			return err
		}
		if _, err := tx.Exec(`PRAGMA writable_schema = ON`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE sqlite_master SET sql = ? WHERE type = 'table' AND name = 'task'`, widened); err != nil {
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA schema_version = %d`, ver+1)); err != nil {
			return err
		}
		if _, err := tx.Exec(`PRAGMA writable_schema = OFF`); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`UPDATE task SET status = 'paused' WHERE status = 'shelved'`)
	return err
}

// NormalizeStatus maps the old name of a status to its current one, so input that still says `shelved` (an old
// script, a flag, a stored link) means `paused`.
func NormalizeStatus(status string) string {
	if status == "shelved" {
		return StatusPaused
	}
	return status
}

// migrate applies any migration not already recorded. This runs before the
// store can halt, so failures return an error and the daemon refuses to start.
func (s *Store) migrate() error {
	if _, err := s.db.Exec(
		`CREATE TABLE IF NOT EXISTS schema_migration (
			name       TEXT PRIMARY KEY,
			applied_at TEXT NOT NULL
		)`); err != nil {
		return err
	}
	for _, m := range migrations {
		var seen string
		err := s.db.QueryRow(`SELECT name FROM schema_migration WHERE name = ?`, m.name).Scan(&seen)
		if err == nil {
			continue
		}
		if err != sql.ErrNoRows {
			return fmt.Errorf("check %s: %w", m.name, err)
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		for _, stmt := range m.stmts {
			if _, err := tx.Exec(stmt); err != nil {
				// ADD COLUMN has no IF NOT EXISTS in SQLite, and a column that
				// is already there is the state we wanted anyway.
				if strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
					continue
				}
				tx.Rollback()
				return fmt.Errorf("%s: %w", m.name, err)
			}
		}
		if m.fn != nil {
			if err := m.fn(tx); err != nil {
				tx.Rollback()
				return fmt.Errorf("%s: %w", m.name, err)
			}
		}
		if _, err := tx.Exec(
			// OR IGNORE: another opener of this file at the same moment may have recorded it.
			`INSERT OR IGNORE INTO schema_migration (name, applied_at) VALUES (?, ?)`,
			m.name, ts(s.now())); err != nil {
			tx.Rollback()
			return fmt.Errorf("record %s: %w", m.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit %s: %w", m.name, err)
		}
	}
	return nil
}
