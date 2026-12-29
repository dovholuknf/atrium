package store

import (
	"database/sql"
	"strings"
	"time"
)

// Settings the daemon holds, as opposed to anything about one card. In the database, so they survive a restart.

// SettingGlobalAuto is on when every request from every session is approved
// without asking.
const SettingGlobalAuto = "global_auto"

// SettingEscalateTurnAfter is how many minutes one turn may run before its card is
// flagged `long-turn` and its launcher told once. Empty is 45.
const SettingEscalateTurnAfter = "escalate_turn_after"

// SettingEscalateIdleToolAfter is how many minutes one tool call may run with its card's processes idle before the
// card is flagged `stuck-in-tool`. Empty is 15.
const SettingEscalateIdleToolAfter = "escalate_idle_tool_after"

// SettingSweepDead is how long a dead card stays on the board before it is archived, in seconds. `off` means never, and
// unset means the default. An archived card keeps its history.
//
// SettingPruneAfter is how old a finished card has to be before it is deleted with its history, in seconds. `off` and
// unset are never.
//
// The keys live here because the HTTP layer names them too and cannot import the daemon.
const (
	SettingSweepDead  = "sweep_dead_after"
	SettingPruneAfter = "prune_after"
	// SettingDiskWarnFree and SettingDiskCriticalFree are the free space, in megabytes, under which a drive the room
	// uses is warned about and under which the room refuses new launches. An empty warn means the default. An empty or 0
	// critical means off: the room never refuses a launch for disk space unless this is set. See daemon/diskwatch.go.
	SettingDiskWarnFree     = "disk_warn_free"
	SettingDiskCriticalFree = "disk_critical_free"
	// SettingUsageLimitWeekly and SettingUsageLimitFiveHour are the percent of the weekly and five hour usage at which
	// the room pauses its agent cards. Empty is no limit. Only read while the usage_pause switch is on. The hub owns
	// them. See daemon/usagepause.go.
	SettingUsageLimitWeekly   = "usage_limit_weekly"
	SettingUsageLimitFiveHour = "usage_limit_five_hour"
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

// SettingReplayMode picks how a card's history is turned back into a terminal:
//
//   - `raw`: the ring's bytes go down the socket untouched and xterm.js renders them.
//   - `screen` (the default): a grid in `screen.go` applies the bytes and reports the screen and what scrolled off it.
//   - `flat`: `flatten.go` deletes every sequence that could overwrite anything and pads with spaces for a cursor move.
//
// `raw` is not the default because a replayed megabyte was measured collapsing into a couple of screens. See
// `flatten.go`. Read on every attach.
const SettingReplayMode = "replay_mode"

// SettingEventSink names the sinks a card's history goes to, as a comma-separated list. The first is the hot sink that
// serves Recent, and the rest are write-only cold sinks.
//
// Unset, or `db` alone, is the default: the event table and no cold sinks. `db,file` also appends every event to
// rolling JSONL files. A name this build does not know is logged and skipped, so it cannot stop the daemon starting.
const SettingEventSink = "event_sink"

// SettingEventWindowBytes bounds the db hot sink per card, in bytes of event payload. The oldest events past it roll
// off the db. Bytes and not a count, because the size of an `output` event varies wildly.
//
// Unset, empty, or a value at or below zero means no bound. A cold sink receives every event at append time, so it
// keeps what rolls off. With no cold sink, that history is gone. See HistoryRolledOff.
const SettingEventWindowBytes = "event_window_bytes"

// SettingEventColdKinds names event kinds, comma separated, that go to the cold sinks only and never into the db, e.g.
// `perm-requested,perm-decided`, which are most of the event rows and repeat the permission table.
//
// Empty means every kind goes to the db. With no cold sink in event_sink the setting is ignored and logged. `created`
// and `submitted` always stay in the db, because they are read back from it. See ColdOnlyKinds.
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

// untilPrefix marks a global auto value that has a deadline on it. In the value and not in a second setting, so the two
// cannot disagree.
const untilPrefix = "until:"

// GlobalAuto reports whether every session is being approved without asking.
//
// A read failure answers false, the safe answer on the permission path. A setting never written answers true.
//
// A deadline that has passed answers false. It is checked here and not by a timer, which would not fire across a
// restart.
func (s *Store) GlobalAuto() bool {
	on, _ := s.GlobalAutoUntil()
	return on
}

// GlobalAutoUntil reports whether it is on, and when it stops. The time is nil when it is on with no deadline.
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

// SettingLeanWorkerGateway is the name of a server in the runner's mcp.json that stands in for `mercurius` on a default
// lean launch, so a worker gets a narrower gateway than a director. Empty, the default, changes nothing.
//
// A name and never a URL: the entry, headers and tokens stay in mcp.json. It is not exported.
//
// With this set, the key `mercurius` means the narrow server for a default lean launch, and the wide one when a launch
// names `mercurius` in its lean `mcp` field or the card carries the tag atrium:mcp:mercurius.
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
