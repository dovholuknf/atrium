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
		// Also in 0001. A database older than standing rules has 0001 recorded without it.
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
		// Tells "approve once" from "always" in the audit log.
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
		// Adopting from the gwt session ledger is gone. The columns stay, because resume_id is used.
		name: "0007_drop_adopted",
		stmts: []string{
			`DELETE FROM task WHERE external_id != '' AND (wire_name IS NULL OR wire_name = '')`,
		},
	},
	{
		// A seeded row is inserted once, so an existing database needs its note fixed here.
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
		// The dedup key means "this agent's same request", so it is unique per task and not across the table. Two
		// agents can derive the same key.
		//
		// SQLite cannot drop a UNIQUE declared in CREATE TABLE, so the table is rebuilt.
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
		// Whether a session has joined atrium. State and not an environment variable, so a running session can opt in
		// or out.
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
		// Auto mode: approve without asking, still recorded. Per task, and durable across a restart.
		name: "0013_task_auto_approve",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN auto_approve INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// Rules can cover a directory as well as a command shape. The uniqueness constraint includes the kind, because
		// the same text can be both. SQLite cannot change a UNIQUE in place, so the table is rebuilt, as in 0010.
		//
		// The column add is a separate statement, because the runner tolerates a duplicate column.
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
		// Atrium owns every runner it starts. In window mode it never learns the process id, so the card cannot be
		// stopped or checked. A row can still be set back by hand.
		name: "0015_pty_by_default",
		stmts: []string{
			`UPDATE harness SET launch_mode = 'pty' WHERE launch_mode = 'window'`,
		},
	},
	{
		// How to ask a runner to exit, per runner. Stored as tokens so it can be written by hand: `ctrl-d`, `enter`, or
		// literal text to type.
		name: "0016_harness_exit_keys",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN exit_keys TEXT NOT NULL DEFAULT '[]'`,
			`UPDATE harness SET exit_keys = '["ctrl-d","ctrl-d"]' WHERE id = 'claude'`,
			`UPDATE harness SET exit_keys = '["ctrl-d"]' WHERE id IN ('ollama','codex')`,
			`UPDATE harness SET exit_keys = '["exit","enter"]' WHERE id = 'shell'`,
		},
	},
	{
		// A command to run before the runner, whose environment the runner inherits.
		name: "0017_harness_prepare",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN prepare TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Settings that belong to the daemon and not to one card.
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
		// What the operator calls a card, and whether it is a fixture. Tags are a JSON array in a text column, because
		// the board holds every card in memory to group them.
		name: "0019_task_tags_pinned",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN tags TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE task ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// Terminals that come up with the daemon. `sort` orders them. task_id has no foreign key, because sweeping the
		// card must not delete the fixture.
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
		// Which tone this card rings with. Empty means the board-wide default for that kind of alert.
		name: "0022_task_sound",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN sound TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Off the board, still on the record: a dead card is archived and not deleted, because its audit log is the
		// only account of what the session ran. Indexed, because every list query excludes archived rows.
		name: "0023_task_archived",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN archived_at TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS idx_task_archived ON task(archived_at)`,
		},
	},
	{
		// Where this work came from. `external_id` is the identifier in the system `source` names, which atrium never
		// interprets, and `url` is the way back. See docs/runtime/intake-design.md.
		//
		// The index is on the pair, because one issue number means different work in two trackers.
		//
		// `prompt_args` is how a runner is handed an opening instruction. A runner with none cannot be given one.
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
		// An inbox: work that has no session yet, in the existing `backlog` status. A new status would mean rebuilding
		// `task` to change its CHECK, and DROP TABLE would fire the ON DELETE CASCADE of every child table.
		//
		// `prompt` is the instruction the card was raised with, kept after the start so a failed start can be repeated.
		// `worktree` is the suggested directory, which may not exist yet.
		//
		// `intake_key` deduplicates what a source reports. It is its own column, so two deliberate launches naming one
		// ticket stay two cards. The unique index is partial, so every other card can share the empty string.
		name: "0025_intake",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN prompt TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN intake_key TEXT NOT NULL DEFAULT ''`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_task_intake_key
			   ON task(intake_key) WHERE intake_key <> ''`,
		},
	},
	{
		// A source is a command on a timer whose stdout is intake items. The tool it runs holds the credentials, and
		// this table has nowhere to put one.
		//
		// The row carries its own failure bookkeeping. A source that keeps failing is switched off with the reason on
		// it.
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
		// A session compacting, as a timeline event and not a status.
		//
		// The event table is rebuilt to widen its CHECK. That is safe here, unlike on `task`, because nothing
		// references `event`. It is the largest table, so a new kind is expensive.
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
		// Auto mode until a time. The deadline is checked when a decision is made and not by a timer, which would not
		// fire across a restart. Empty means no deadline.
		name: "0028_auto_until",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN auto_until TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// What the session says it did, in its own words. Bounded when it is written. See recap.go.
		name: "0029_task_recap",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN recap TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN recap_at TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Prompts the operator stores and sends to an agent. `after` is `keep` to leave the session up, or `exit` to
		// send the harness's exit keys after the prompt.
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
		// A scratch pad per card, for the operator. Unlike a queued message, it is sent only when they say.
		name: "0031_task_note",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN note TEXT NOT NULL DEFAULT ''`,
			// Who a message is from. Empty means the operator. The banner names a peer, so a model does not take its
			// request as the operator's instruction.
			`ALTER TABLE message ADD COLUMN from_peer TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Why a card is waiting: it has just started, or it finished a turn. A column and not a read of the event log,
		// because the waiting list is polled. Empty means a turn ended.
		name: "0032_task_waiting_reason",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN waiting_reason TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// The mark a card wears on a desktop notification: anything that renders in one glyph. Drawn to a canvas and
		// never read as markup. Empty means the atrium mark.
		name: "0033_task_icon",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN icon TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// What happened the last time a fixture was started. Fixtures start in the background, so the row carries the
		// reason for a failure.
		name: "0034_fixture_last_run",
		stmts: []string{
			`ALTER TABLE fixture ADD COLUMN last_error TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE fixture ADD COLUMN last_run_at TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Which conversation a fixture resumes:
		//
		//   latest  the newest conversation in that directory, also what empty means
		//   card    the id recorded on the card
		//
		// The `resume` boolean still says whether it resumes at all.
		name: "0035_fixture_resume_mode",
		stmts: []string{
			`ALTER TABLE fixture ADD COLUMN resume_mode TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// How much a card matters: `high`, empty for normal, or `low`. `priority_at` is when it was set. The board no
		// longer offers it. See the note in tasks.go.
		name: "0036_task_priority",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN priority TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN priority_at TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A card's share, so it survives the process that made it. One row per card.
		//
		// No foreign key to task: the row has to outlive a pruned card, because it names a reserved name on the zrok
		// account that still has to be released. See StaleCardShares.
		//
		// `wanted` stays set across a shutdown, so the next start puts the share back. Stopping a share clears it.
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
		// Where a card's work came from, above the repo, to tell two forks of one name apart. Filled in by a launcher
		// that resolved a URL, and otherwise empty.
		name: "0038_task_origin",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN org TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN host TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// What a URL means, as a row. Every column but `pattern` is a template. The table ships empty.
		//
		// `window_name`, because WINDOW is a reserved word in SQL.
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
		// Codex resumes with `codex resume <SESSION_ID>`. Seeding does not reach an existing row, so it is filled here,
		// and only while empty, so an operator's own value is kept.
		name: "0040_codex_resume",
		stmts: []string{
			`UPDATE harness SET resume_args = '["resume","{resume}"]'
			   WHERE id = 'codex' AND (resume_args = '[]' OR resume_args = '')`,
		},
	},
	{
		// A terminal palette the operator brought. `task.theme` holds the name. `palette` is JSON, because it is read
		// and written whole, and the validator in `termtheme.go` writes it.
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
		// What a session needs right now, kept apart from `why`, which is what its card is for. `ask_peer` is the
		// session it was routed to, empty when it is on the board for a human.
		name: "0042_task_ask",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN ask TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN ask_at TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN ask_peer TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Work queued for another machine. See `internal/store/dispatch.go`. `token` makes a claim exclusive, and
		// `attempts` stops a broken item being handed out forever.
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
		// A card's questions, one row each. See `internal/store/ask.go`. `answered_at` is '' while the question stands.
		// `peer` is per row, because a card can wait on a peer and a human at once.
		//
		// The columns from 0042 stay, as a mirror of the oldest outstanding ask. Only `ask.go` writes them.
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
			// Carries over a live ask from the old columns. The id is derived from the card's, because SQL has no
			// newID(). The NOT EXISTS guard makes a re-run a no-op without `INSERT OR IGNORE`, which Postgres does not
			// have.
			//
			// `ask_at` can be empty on an old row, so it falls back to last_activity_at.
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
		// How wide this card's terminal was when it was last stopped, so it reopens at that width and the first attach
		// does not reflow the scrollback. Written once per clean stop, never on a resize.
		name: "0045_task_last_cols",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN last_cols INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// Whether another session may type into this card's terminal. On by default, and off for a card such as one
		// lent over a share.
		name: "0046_task_peer_typing",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN peer_typing INTEGER NOT NULL DEFAULT 1`,
		},
	},
	{
		// Which model a session runs on. `harness.model_args` is how a runner is asked for one. `task.model` is what
		// this card was asked for, so a reopen can replay it.
		//
		// The backfill is needed because `DefaultHarnesses` seeds only a new database. It touches only a row that is
		// still empty, and only `claude` and `codex`, which both spell it `--model <name>`.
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
		// Where a pinned card sits among the other pinned cards. The whole order is written in one transaction. See
		// SetPinOrder. Ties fall back to the sort underneath.
		name: "0051_pin_order",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN pin_order INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// Which package this runner is installed from, so atrium can look for a newer one without running it. Empty
		// means it cannot be asked.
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
		// Where a repository lives on this machine. See `docs/runtime/providers-design.md`. The name is the primary
		// key, so a rename is a delete plus an add. `kind` has no CHECK, because SQLite cannot alter one.
		//
		// `name_key`, `org_key` and `repo_key` are lowercase columns and not COLLATE NOCASE, which Postgres does not
		// have. They stop two spellings becoming two rows for one directory on Windows.
		//
		// There is no `path` column: it is derived from root, org and repo.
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
		// The shell is not a runner. It belongs to the machine: see `shellFor`. Only the seeded row is deleted, and
		// cards that ran under it keep their `runner` name.
		name: "0053_shell_is_not_a_runner",
		stmts: []string{
			`DELETE FROM harness WHERE id = 'shell'`,
		},
	},
	{
		// An explicit binary path per runner, so availability does not depend on the room process's PATH. Empty
		// resolves `cmd` on PATH. See docs/fabric/runner-scoping-design.md.
		name: "0054_harness_bin_path",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN bin_path TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Who started this card. The handle names the parent for a peer message, and the id is the board's link. Both
		// are empty on a card nobody launched. The id is `room~id` when the parent is on another room. Written once, by
		// `SetLineage`.
		name: "0055_task_lineage",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN spawned_by TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE task ADD COLUMN spawned_by_id TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// What a worker owes its launcher, and whether atrium can reach a card. See
		// docs/runtime/a2a-reliability-design.md.
		//
		// `reported_at` is the last time the card said something to its launcher. `report_sha` is the commit a `done`
		// report named, and `report_unverified` is set when it is not in the card's worktree.
		//
		// The two `seen_at` columns are when each hook that can carry a queued message was first heard from.
		// `prompted_at` is the last prompt, stamped by `appendEvent`.
		//
		// `a2a_notice` has one row per worker, source and event key, so an automatic notice is sent once.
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
		// Whether the operator has seen a card's latest turn, and the open questions it asked. One row per card. See
		// docs/runtime/seen-design.md.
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
		// The work ledger: who was handed what, where it is, and who said it was done. See
		// docs/runtime/work-ledger-design.md and ledger.go.
		//
		// No foreign key to `task` in either table, because the ledger has to outlive the card. `work_item` is one row
		// per launched card and copies what it needs to be read alone.
		//
		// `work_log` is the item's bounded history. `client_id` makes a retried report one row. It is NULL when there
		// is none, because NULLs are distinct in a UNIQUE constraint.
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
		// The after-restart wake: one prompt per card. See docs/runtime/restart-wake.md and restartwake.go.
		// `expires_at` and `expired_at` are unused, because wakes do not expire.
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
		// `wait_turn` marks a message that waits for the turn to end, so the permission hook leaves it for the Stop
		// hook. A runner with `mid_turn_input` off waits for every message.
		//
		// DefaultHarnesses only seeds new databases, so the two runners known to take input mid-turn are switched on
		// here.
		name: "0060_say_when",
		stmts: []string{
			`ALTER TABLE message ADD COLUMN wait_turn INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE harness ADD COLUMN mid_turn_input INTEGER NOT NULL DEFAULT 0`,
			`UPDATE harness SET mid_turn_input = 1 WHERE id IN ('claude', 'codex')`,
		},
	},
	{
		// The cache keep-alive: a card's switch, and every refresh it cost. See docs/runtime/cache-keepalive-design.md
		// and keepalive.go. `keepalive_card.state` is `on`, `off` or one of the `stopped:` reasons. `state_at` is when
		// it last changed, and a hand re-enable restarts the budget from there.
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
		// When a card's last turn ended: the moment it went from working to waiting. The silent-stop check needs a turn
		// that ended after the last prompt. `waiting_since` cannot say this, because a restart resets it. Seeded from
		// the event log.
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
		// Token use: one row per turn a card's runner took, and one per keep-alive refresh. See usage.go and
		// internal/daemon/usage.go. No foreign key, because forgetting a card must not forget what it spent. `cause` is
		// what started the turn, and `after_resume` marks the first turn after a resume.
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
		// A card's alias. Unique among live cards only, which no constraint can say, so `SetAlias` checks it. See
		// alias.go.
		name: "0064_task_alias",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN alias TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS task_alias ON task (alias)`,
		},
	},
	{
		// Launch options: a thinking effort, and extra argv and environment. See docs/runtime/launch-options-design.md.
		// On `harness`, how a runner is asked for an effort. On `task`, what this card was asked for, so a reopen
		// replays it.
		//
		// The backfill touches the `claude` and `codex` rows only, and only while still empty, as 0047 does.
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
		// What this room owes another room. See relay.go. A sent row is deleted. `to_card` is the target's card id on
		// its room when it is known.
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
		// Why a card has no alias when its default was already held by a live card. Cleared by any SetAlias. See
		// alias.go.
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
		// A say's lifecycle: sent, resolved, queued, delivered and by which channel, and a reply still owed. Separate
		// from `owed_at`, which is a report owed to a launcher. See docs/runtime/say-lifecycle-design.md.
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
		// Who a card reports to, as given at launch: a handle, alias or card id. Every delivery resolves it again, so a
		// director relaunched under the same alias is still reached. Empty means whoever launched it.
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
		// Somebody asked this card's runner to exit, and nothing has launched it since. See store.ExitAsked. A column
		// and not an event, because events can be routed to the cold sink or compacted away. Carried over from the
		// older `exit-asked` events.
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
		// One row per terminal start, so an exit is filed once. `filed_at` is marked in the same transaction as the
		// exit event. No foreign key, because a host may report an exit after its card was pruned. See ptyrun.go.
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
		// The review recipe, with a seeded default. A recipe the operator edited or deleted is not put back.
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
		// How a runner is told the size at which it compacts its own context. Atrium computes the value per card from
		// its context limit plus 10 percent, as a backstop behind the new-context cycle. Backfilled for the claude row
		// only, while still empty.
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
		// Where a PR row stands with the hub's claim table: '' for a room with no hub, 'claimed', 'pending' for a row
		// made while the hub could not be reached, or 'folded into <room>' for one another room owns.
		name: "0082_pr_claim",
		stmts: []string{
			`ALTER TABLE pr_review ADD COLUMN claim TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// The forge CLIs and their logins are the hub's, so a room keeps no forge configuration.
		name: "0083_drop_room_forge_config",
		stmts: []string{
			`DELETE FROM setting WHERE key LIKE 'forge.%'`,
		},
	},
	{
		// A card moved between rooms. `moved_to` is on the old card and `moved_from` on the new one, each as `room~id`.
		// The freeze holds a card during a move, and its queue takes what is said to it, each with its id so the other
		// room can drop a repeat.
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
		// The runner layer of the context limit, in thousands of tokens. 0 means none.
		name: "0085_harness_context_limit",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN context_limit_k INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// The settings of the old automatic new context and its warn line, which the context cycle replaced. See
		// docs/runtime/context-cycle-design.md.
		name: "0086_context_cycle",
		stmts: []string{
			`DELETE FROM setting WHERE key IN ('auto_new_context', 'auto_new_context_k', 'auto_new_context_idle_s',
				'context_ceiling_k', 'context_threshold_k')`,
		},
	},
	{
		// The command line a card's runner was started with, as JSON. Empty for a card atrium did not launch.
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
		// The repo a link that names none opens in, "host/org/repo". Empty is a scratch folder of the card's own.
		name: "0089_recogniser_default_repo",
		stmts: []string{
			`ALTER TABLE recogniser ADD COLUMN default_repo TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// A held say keeps its kind, `fyi` or empty, so a launcher's fyi still makes no report owed when it lands. See
		// promptOwes.
		name: "0090_relay_kind",
		stmts: []string{
			`ALTER TABLE relay_outbox ADD COLUMN kind TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Unsent answers to a card's open questions. On the card, so every browser sees the same drafts. The board owns
		// the JSON's shape.
		name: "0091_task_answer_drafts",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN answer_drafts TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// What atrium typed or queued into a session, and what the turn after it cost. The target's next Stop writes
		// the turn's tokens, estimated dollars and kind of reply (work, text, ack or none). Deliveries inside one turn
		// share its cost, on the first. See delivery.go.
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
		// A say keeps its text, cut at SayTextLen bytes. An older row has none and shows its preview.
		name: "0093_say_text",
		stmts: []string{
			`ALTER TABLE say ADD COLUMN text TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// How often each board control is used, per day. Dropped by 0121.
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
		// Whether a card is parallel work or kept open, decided at launch. Atrium exits the runner of a `work` card
		// once its branch merges. Empty is never exited by atrium.
		name: "0095_task_lifetime",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN lifetime TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// Where the launcher works when it is on another room of this machine. Only compared with git, to tell a worker
		// that its commits are already visible to the launcher.
		name: "0096_task_spawned_by_dir",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN spawned_by_dir TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// The branch a card was launched on, read from its checkout. That card may push it. See daemon/hubremote.go
		// pushKin.
		name: "0097_task_launch_branch",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN launch_branch TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		// The room's mirror of its items, and the outbox that carries each revision to the hub, which owns them. An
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
		// The `waiting_since` a card had when it went dead or done, so a resume does not start a new wait and ring
		// again. See waitcarry.go.
		name: "0100_waiting_carry",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS waiting_carry (
				task_id TEXT PRIMARY KEY REFERENCES task(id) ON DELETE CASCADE,
				since   TEXT NOT NULL
			)`,
		},
	},
	{
		// `shelved` becomes `paused`: no agent running, and it can be resumed.
		//
		// SQLite cannot alter the status CHECK, and rebuilding `task` would fire the ON DELETE CASCADE of every child
		// table. So the CHECK text in sqlite_master is widened in place, which SQLite documents, and the rows are then
		// rewritten. A re-run changes nothing.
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
		// A runner that queues a line typed mid-turn is not typed into mid-turn. See docs/runtime/agent-messaging.md.
		// DefaultHarnesses only seeds new databases, so claude is switched on here as well.
		name: "0105_harness_queues_mid_turn",
		stmts: []string{
			`ALTER TABLE harness ADD COLUMN queues_mid_turn INTEGER NOT NULL DEFAULT 0`,
			`UPDATE harness SET queues_mid_turn = 1 WHERE id = 'claude'`,
		},
	},
	{
		// State `typed` is a say typed into a runner's queued box and not yet read. The CHECK on say.state cannot be
		// altered in place, so the table is rebuilt, as in 0010.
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
		// The key a launch was made under, so a retry finds the card the first attempt filed. Not unique, because a key
		// older than the replay window can be used again. See store/launchkey.go.
		name: "0107_task_launch_key",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN launch_key TEXT NOT NULL DEFAULT ''`,
			`CREATE INDEX IF NOT EXISTS task_launch_key ON task (launch_key) WHERE launch_key != ''`,
		},
	},
	{
		// The folders a task of an item ran in, one row each, so a folder is removed only by what made it. See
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
		// The clone, branch and start a worktree home was made from, the last size walk, and when the folder was
		// removed. See docs/runtime/card-home-design.md section 2.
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
		// The SHA-256 of the git token each card was launched with, so a runner the pty host kept still has a good one
		// after the room restarts. See store/gittoken.go.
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
		// The scratch folder atrium made for a card, so cull removes only what atrium made. See store/scratch.go.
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
		// The review a card holds and its findings. See store/card_review.go.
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
		// One document shared publicly, a snapshot with its own folder. See store/docshares.go.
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
		// The board no longer counts its controls.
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
		// The remote a card's checkout came from, which the board groups by project. Filled at startup by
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
		// Which layout a card home is in. Empty is the first one, `<root>/<slug>-<id6>/work`. See store/cardhome.go.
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
	{
		// How long a card sat idle before the idle clock parked it, so the hub can tell the operator. See Task.ParkedIdle.
		name: "0129_task_parked_idle",
		stmts: []string{
			`ALTER TABLE task ADD COLUMN parked_idle INTEGER NOT NULL DEFAULT 0`,
		},
	},
	{
		// The human's answer to a card's html page, the last one per file. See store/verdict.go.
		name: "0130_page_verdict",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS page_verdict (
				task_id TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE,
				path    TEXT NOT NULL,
				verdict TEXT NOT NULL,
				note    TEXT NOT NULL DEFAULT '',
				at      TEXT NOT NULL,
				PRIMARY KEY (task_id, path)
			)`,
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
				// ADD COLUMN has no IF NOT EXISTS in SQLite.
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
