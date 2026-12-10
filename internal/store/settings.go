package store

import (
	"database/sql"
	"strings"
	"time"
)

// Settings the daemon holds, as opposed to anything about one card.
//
// Kept in the database rather than in memory, because the whole reason the
// daemon has a database is that "what was I doing" must survive a restart.
// Global auto mode surviving one is the point: a restart is not consent to
// start asking again, and it is not consent to keep approving either. It is
// whatever it was.

// SettingGlobalAuto is on when every request from every session is approved
// without asking.
const SettingGlobalAuto = "global_auto"

// SettingEscalateTurnAfter is how many minutes one turn may run before its card is
// flagged `long-turn` and its launcher told once. Empty is 45.
const SettingEscalateTurnAfter = "escalate_turn_after"

// SettingEscalateIdleToolAfter is how many minutes one tool call may run with its card's processes idle before the
// card is flagged `stuck-in-tool`. Empty is 15.
const SettingEscalateIdleToolAfter = "escalate_idle_tool_after"

// SettingSweepDead is how long a dead card stays on the board before it is
// ARCHIVED, in seconds. `off` means never, and unset means the default.
//
// SettingPruneAfter is how old a finished card has to be before it is DELETED,
// in seconds. `off`, which is also what unset means, is never.
//
// The two are different operations and the difference is the point. Sweeping
// takes a card off a screen and keeps every word of its history. Pruning
// destroys that history. One is on by default and the other is off by default
// for exactly that reason.
//
// The keys live here rather than next to the code that reads them, because the
// HTTP layer has to name them too and it cannot import the daemon.
const (
	SettingSweepDead  = "sweep_dead_after"
	SettingPruneAfter = "prune_after"
	// SettingDiskWarnFree and SettingDiskCriticalFree are the free space, in megabytes, under which a drive the room
	// uses is warned about and under which the room refuses new launches. An empty warn means the default. An empty or 0
	// critical means off: the room never refuses a launch for disk space unless this is set. See daemon/diskwatch.go.
	SettingDiskWarnFree     = "disk_warn_free"
	SettingDiskCriticalFree = "disk_critical_free"
	// SettingIncomingKeepDays is how many days a pasted or uploaded file stays in a card's `.atrium/incoming`. Empty means
	// seven, and `off` means forever. See daemon/incomingsweep.go.
	SettingIncomingKeepDays = "incoming_keep_days"
	// SettingHostHogPct is the share of one core, in percent, a process must hold for SettingHostHogMinutes before the room
	// flags it. Empty means the default. See daemon/hostwatch.go.
	SettingHostHogPct     = "host_hog_pct"
	SettingHostHogMinutes = "host_hog_minutes"
	// SettingArchiveWorkersAfter is how long a done worker card stays on the board, in seconds. `off` disables it, and
	// unset means a day. See daemon/archiveworkers.go.
	SettingArchiveWorkersAfter = "archive_workers_after"
	// SettingMergedCullGrace is how long a worker whose branch merged stays
	// before the room culls it, in seconds. `off` disables the mark and the
	// cull, and unset means a day: see DefaultMergedCullGrace. See daemon/mergedcull.go.
	SettingMergedCullGrace = "merged_cull_grace"
	// DefaultMergedCullGrace is what an unset or reset merged_cull_grace means, in seconds: a day. `off` opts a room out. A worker leaves when a human, or
	// an agent on a human's word, exits it, or when its work landed and it sat idle that long.
	DefaultMergedCullGrace = "86400"
	// SettingLandedReclaimGrace is how long a landed worker waits after its runner exits before the room prunes its
	// worktree and branch, in seconds. `off` disables it. See daemon/landed.go.
	SettingLandedReclaimGrace = "landed_reclaim_grace"
	// DefaultLandedReclaimGrace is five minutes.
	DefaultLandedReclaimGrace = "300"
	// SettingEscalateHeldAfter is how many minutes a `when: done` message waits for
	// the turn to end before the next tool call carries it. Empty means fifteen. See
	// daemon/escalate.go.
	SettingEscalateHeldAfter = "escalate_held_after"

	// SettingTypedUnreadAfter is how many minutes a say typed into a runner's queued box may go unread before its row
	// is noted as stuck. Empty means five.
	SettingTypedUnreadAfter = "typed_unread_after"
)

// SettingReplayMode picks how a card's history is turned back into a terminal.
//
// Three answers, and they differ in WHO EMULATES THE TERMINAL:
//
//   - `raw`: nobody here. The ring's bytes go down the socket untouched and
//     xterm.js renders them, which is the same emulator already rendering the
//     live stream. One emulator for both halves is the only arrangement where
//     history and live cannot disagree, and it is the only one that is
//     identical for claude, codex, ollama and a bare shell, because it
//     interprets nothing.
//   - `screen` (the default): a grid in `screen.go` applies the bytes and
//     reports what the terminal would have held plus what scrolled off it.
//     A second emulator, written here, and worse than the one in the browser.
//   - `flat`: `flatten.go` deletes every sequence that could overwrite
//     anything and pads with spaces where a cursor move was. Not an emulator
//     at all, which is why it cannot get a repaint right.
//
// `raw` is what the design says it should be. It is not the default yet for
// one reason, recorded in `flatten.go`: replaying a megabyte of history into a
// terminal was measured collapsing into a couple of screens, because a
// terminal user interface draws by moving the cursor and erasing, and on
// replay those moves land on the history instead of on the frame they were
// meant for. That measurement predates the screen model, which is an emulator
// and does not collapse, so it is worth re-testing rather than inheriting.
//
// A SWITCH RATHER THAN A REBUILD. This rendering has been declared fixed twice
// on the strength of tests written beside it, and reverted twice. Read on
// every attach, so changing it takes effect on the next attach.
const SettingReplayMode = "replay_mode"

// SettingEventSink names the hot sink and any cold sinks a card's history goes
// to, as a comma-separated list. The FIRST name is the hot sink that serves
// Recent; the rest are write-only cold sinks fanned out best-effort.
//
// Unset, or `db` alone, is the default: the event table is the hot sink and
// there are no cold sinks, which is byte-for-byte how every install behaved
// before this existed. `db,file` keeps the db hot and also appends every event
// to rolling JSONL files. Per the observed-versus-overrides rule this is an
// override a human types; nothing infers it.
//
// A name this build does not know is logged and skipped rather than fatal. A
// misconfigured cold trail must never keep the daemon from starting.
const SettingEventSink = "event_sink"

// SettingEventWindowBytes bounds the db hot sink to a recent window per card,
// measured in bytes of event payload. When a card's retained events exceed the
// window the OLDEST roll off the db, so the primary database stops growing
// without limit.
//
// The measure is a byte cap rather than a last-N-events count, for the same
// reason scrollback is bounded by size: `output` events carry chunks of
// terminal text and dominate the table, and their size varies wildly, so a
// count cannot bound what the db actually holds while a byte cap can.
//
// OFF BY DEFAULT. Unset, empty, or a value at or below zero means no bound: the
// db keeps every event, which is byte-for-byte how every install behaved before
// this existed. The bound only applies when an operator sets a positive value.
// Per the observed-versus-overrides rule this is an override a human types;
// nothing infers it and nothing auto-enables it.
//
// Safety with the cold trail: cold sinks receive every event at append time, so
// an event that later rolls off the db is already durable in any configured cold
// sink (a `file` sink, say). With no cold sink the roll-off is the operator's
// explicit choice to keep only the window; the board reports history rolled off
// rather than pretend the window is the whole story. See HistoryRolledOff.
const SettingEventWindowBytes = "event_window_bytes"

// SettingEventColdKinds names event kinds, comma separated, that go to the cold
// sinks only and never into the db, e.g. `perm-requested,perm-decided`.
//
// Measured on a live room db of 57 MB, permission traffic is the bulk: the two
// perm kinds are 48k of 62k event rows and 14 of 16 MB of event payload, and
// they repeat what the permission table already holds. Routing them cold is the
// lever that keeps the db small without a window rolling anything off.
//
// OFF BY DEFAULT. Empty means every kind goes to the db as before. It only takes
// effect with a cold sink named in event_sink, since a cold-only event with no
// cold sink would be written nowhere; without one the setting is ignored and
// logged. `created` and `submitted` are read back from the table and always stay
// in the db. The board's detail dialog says which kinds a card's history is
// missing; see ColdOnlyKinds.
const SettingEventColdKinds = "event_cold_kinds"

// SettingRoomViewport is the last size a viewer agreed on for any runner in this
// room, written `COLSxROWS`. A fresh card with no size of its own opens at it, so
// the first viewer finds the terminal already the size it is about to ask for.
// Not exposed on the settings page: it is a fact the daemon observed, not a choice.
const SettingRoomViewport = "room_viewport"

// SettingRunnerPriority is the Windows priority class the room gives an interactive runner and
// the pseudo console host behind it: `above_normal` (the default) or `normal`. Read at each
// spawn, so it applies to the next runner started and never to one already running. See
// `daemon/priority_windows.go` for why.
const SettingRunnerPriority = "runner_priority"

// RunnerPriorityRaised reports whether interactive runners get raised. Anything but an explicit
// `normal` is yes, and so is a read failure: the raise is the default and a spawn never waits on it.
func (s *Store) RunnerPriorityRaised() bool {
	v, err := s.Setting(SettingRunnerPriority)
	if err != nil {
		return true
	}
	return strings.ToLower(strings.TrimSpace(v)) != "normal"
}

// Setting reads one value. A key that has never been written reads as empty
// rather than as an error, so a caller does not have to seed anything.
func (s *Store) Setting(key string) (string, error) {
	if v, ok := s.memo.setting(key); ok {
		return v, nil
	}
	var v string
	err := s.guard(func() error {
		err := s.db.QueryRow(`SELECT value FROM setting WHERE key = ?`, key).Scan(&v)
		if err == sql.ErrNoRows {
			v = ""
			return nil
		}
		return err
	})
	if err == nil {
		s.memo.keepSetting(key, v)
	}
	return v, err
}

// SetSetting writes one value.
func (s *Store) SetSetting(key, value string) error {
	defer s.memo.drop()
	return s.guard(func() error {
		_, err := s.db.Exec(
			`INSERT INTO setting (key, value, updated_at) VALUES (?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value,
			                                updated_at = excluded.updated_at`,
			key, value, ts(s.now()))
		return err
	})
}

// untilPrefix marks a global auto value that has a deadline on it.
//
// Encoded into the value rather than given a second setting key, so there is
// one thing to read and one thing to write and the two cannot disagree. A
// deadline with the switch off, or a switch on with somebody else's stale
// deadline, are both states that simply cannot be represented.
const untilPrefix = "until:"

// GlobalAuto reports whether every session is being approved without asking.
//
// A read failure answers false. This sits on the permission path, and the safe
// answer to "should I stop asking" is no.
//
// A setting never written answers true: the gate records everything and asks
// about nothing until somebody writes "off". An explicit off stays off.
//
// A deadline that has passed also answers false, checked against the clock
// here rather than enforced by a timer somewhere. A timer that has to fire is
// a timer that does not fire across a restart, and auto mode surviving a
// restart it should not have survived is the failure worth designing against.
func (s *Store) GlobalAuto() bool {
	on, _ := s.GlobalAutoUntil()
	return on
}

// GlobalAutoUntil reports whether it is on, and when it stops.
//
// The second value is nil when it is on with no deadline, which is what the
// switch did before deadlines existed and still what turning it on by hand
// means.
func (s *Store) GlobalAutoUntil() (bool, *time.Time) {
	v, err := s.Setting(SettingGlobalAuto)
	if err != nil {
		return false, nil
	}
	if v == "" || v == "on" {
		return true, nil
	}
	if !strings.HasPrefix(v, untilPrefix) {
		return false, nil
	}
	deadline, err := parseTS(strings.TrimPrefix(v, untilPrefix))
	if err != nil {
		// A value that will not parse is not a licence to approve everything.
		return false, nil
	}
	if !s.now().Before(deadline) {
		return false, &deadline
	}
	return true, &deadline
}

// SetHubAutoLease records that the hub's board-wide switch is on until the lease ends, zero clearing it.
// Memory only: a hub that goes quiet stops renewing and the room asks again.
func (s *Store) SetHubAutoLease(until time.Time) {
	if until.IsZero() {
		s.hubAutoUntil.Store(0)
		return
	}
	s.hubAutoUntil.Store(until.UnixNano())
}

// HubAutoLeased reports whether the hub's board-wide switch lease is still running.
func (s *Store) HubAutoLeased() bool {
	return s.now().UnixNano() < s.hubAutoUntil.Load()
}

// SetGlobalAuto turns it on or off with no deadline.
func (s *Store) SetGlobalAuto(on bool) error {
	return s.SetGlobalAutoUntil(on, nil)
}

// SetGlobalAutoUntil turns it on for a while.
//
// Turning it off always clears the deadline, for the same reason a card's does:
// "off until Tuesday" is not a thing anybody means.
func (s *Store) SetGlobalAutoUntil(on bool, until *time.Time) error {
	if !on {
		return s.SetSetting(SettingGlobalAuto, "off")
	}
	if until == nil {
		return s.SetSetting(SettingGlobalAuto, "on")
	}
	return s.SetSetting(SettingGlobalAuto, untilPrefix+ts(*until))
}

// SettingLeanWorkerGateway is the NAME of a server in the runner's mcp.json that
// stands in for `mercurius` on a default lean launch, so a worker reaches
// mercurius through a narrower gateway than a director does. Empty, the default,
// is exactly today's behaviour.
//
// A NAME, NEVER A URL: the entry, headers and tokens stay in mcp.json and never
// land in this table. It is not exported.
//
// **With this set, the key `mercurius` means the NARROW server for a default
// lean launch and the WIDE one when a launch names `mercurius` in its lean `mcp`
// field or the card carries the tag atrium:mcp:mercurius.**
const SettingLeanWorkerGateway = "lean_worker_gateway"

// LeanWideServer is the key that reads two ways once a gateway is set.
const LeanWideServer = "mercurius"

// LeanWorkerGateway is the setting, or empty, and empty on a read failure so a
// launch never waits on it.
func (s *Store) LeanWorkerGateway() string {
	v, err := s.Setting(SettingLeanWorkerGateway)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// MercuriusFor says which server a lean card gets under the key `mercurius`,
// for the card's details: "mercurius: mercurius-worker" or "mercurius: mercurius
// (wide)". Empty when no gateway is set or the card is not lean, since then the
// key means what it always did.
func MercuriusFor(tags []string, gateway string) string {
	if gateway == "" {
		return ""
	}
	lean, wide := false, false
	for _, t := range tags {
		switch strings.TrimSpace(t) {
		case "atrium:lean":
			lean = true
		case "atrium:mcp:" + LeanWideServer:
			wide = true
		}
	}
	switch {
	case !lean:
		return ""
	case wide:
		return "mercurius: mercurius (wide)"
	}
	return "mercurius: " + gateway
}

// SettingGitPush is the room setting `git.push`: whether a card may push finished work to the hub through the
// room's stable hub forwarder. `hub` (the default, empty reads as it) or `none`. With `none` the forwarder refuses
// receive-pack, and fetch still works. A card that runs outside code is held to `none` whatever this says. It is
// not exported: an import must not turn pushing on.
const SettingGitPush = "git_push"

// The two values of SettingGitPush.
const (
	GitPushHub  = "hub"
	GitPushNone = "none"
)

// GitPush is the setting in force: GitPushHub unless the room said `none`. Anything unreadable or unrecognised
// is `none`, so a damaged row closes the door rather than opens it.
func (s *Store) GitPush() string {
	v, err := s.Setting(SettingGitPush)
	if err != nil {
		return GitPushNone
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", GitPushHub:
		return GitPushHub
	}
	return GitPushNone
}
