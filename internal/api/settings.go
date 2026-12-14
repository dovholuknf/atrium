package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/cardroot"
	"github.com/dovholuknf/atrium/internal/base/edge"
	"github.com/dovholuknf/atrium/internal/base/rules"
	"github.com/dovholuknf/atrium/internal/base/scratch"
	"github.com/dovholuknf/atrium/internal/base/shellpick"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/store"
)

// Settings that belong to the board rather than to any one card.

// maxAutoMinutes bounds how long auto mode can be turned on for.
//
// A day. Not a safety limit, a sanity one: "for the next hour" is the shape
// this is for, and a deadline in three weeks is a switch left on with extra
// steps. Turning it on with no deadline is still available and still says what
// it is, which is better than a very long deadline pretending otherwise.
const maxAutoMinutes = 24 * 60

// CheckLeanGateway is filled by the daemon: it refuses a lean_worker_gateway name the
// runner's mcp.json does not hold, with the names it does. Nil accepts any name.
var CheckLeanGateway func(name string) error

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, globalAutoView(s))
}

// globalAutoView is the switch and its deadline, in the one shape every caller
// reads. Built in one place so the GET and the POST cannot answer differently.
func globalAutoView(s *Server) map[string]any {
	on, until := s.st.GlobalAutoUntil()
	out := map[string]any{"global_auto": on}
	if until != nil {
		out["global_auto_until"] = until.Format(time.RFC3339)
		// Seconds left, so the board does not have to agree with the daemon
		// about what time it is. A clock skew of a few minutes between the
		// browser and the machine is ordinary, and it would show as a switch
		// that expired in the future.
		if left := time.Until(*until); left > 0 {
			out["global_auto_seconds"] = int64(left.Seconds())
		}
	}
	// The two housekeeping timers, as whatever is stored. Read as strings
	// rather than parsed, because `off` is a value and so is a number of
	// seconds, and the board has to be able to show which one it is.
	for key, field := range map[string]string{
		store.SettingSweepDead:        "sweep_dead_after",
		store.SettingPruneAfter:       "prune_after",
		store.SettingIncomingKeepDays: "incoming_keep_days",
		// Seconds a landed worker waits after its runner exits before it is pruned. Empty is 300.
		store.SettingLandedReclaimGrace: "landed_reclaim_grace",
		// How long a worker whose branch merged stays before it is culled.
		// Empty is the default, a day. See store.DefaultMergedCullGrace.
		store.SettingMergedCullGrace: "merged_cull_grace",
		// How many minutes a room deploy hold may last. Empty is sixty.
		store.SettingDeployHoldMax: "deploy_hold_max",
		// Megabytes free under which a drive is warned about, and under which launches are refused. Empty is the default.
		store.SettingDiskWarnFree:     "disk_warn_free",
		store.SettingDiskCriticalFree: "disk_critical_free",
		// Percent of one core a process holds, and for how many minutes, before it is flagged. Empty is 90 and 5.
		store.SettingHostHogPct:     "host_hog_pct",
		store.SettingHostHogMinutes: "host_hog_minutes",
		// Minutes a `when: done` message waits for the turn. Empty is fifteen.
		store.SettingEscalateHeldAfter: "escalate_held_after",
		// How many minutes one turn may run before its card is flagged. Empty is 45.
		store.SettingEscalateTurnAfter: "escalate_turn_after",
		// Minutes one tool call may run with its card's processes idle before it is flagged. Empty is 15.
		store.SettingEscalateIdleToolAfter: "escalate_idle_tool_after",
		// Not a timer, but read the same way and for the same reason: empty is
		// a value here, and it means the open button is off.
		SettingEditor: "editor_command",
		// And the command that opens a card's directory in a terminal window.
		// Read the same way and empty means the same thing: the action is not
		// offered at all.
		SettingTerminal: "terminal_command",
		// The whisper.cpp server and the model dictation runs. Both empty means dictation is off on this room.
		SettingDictateServer: "dictate_server",
		SettingDictateModel:  "dictate_model",
		// Where a pasted file lands, and what gets typed in front of its path.
		// Read as stored, because empty means something for each: the default
		// in one case, a bare path in the other.
		SettingPasteKeep:     "paste_keep",
		SettingPastePreamble: "paste_preamble",
		// How far back a terminal remembers, at both ends. Read as stored so
		// an empty box shows as empty and means the default, rather than
		// showing today's default as though somebody had chosen it.
		SettingScrollbackMB:    "scrollback_mb",
		SettingScrollbackLines: "scrollback_lines",
		// Where the directory picker may look. Empty means the default set,
		// which is the home directory plus every directory a card names.
		SettingBrowseRoots: "browse_roots",
		SettingOpenPaths:   "open_paths",
		// The new agent dialog's starting folder and in place or in a copy. Empty is no default.
		SettingLaunchFolder: "launch_folder",
		SettingLaunchMode:   "launch_mode",
		// Where the scm clone makes clones, and the credential helper it may use for a
		// private repository. Empty is a value: no scm folder means the tool refuses and
		// says how to set it, and no helper means public repositories only.
		gitsync.SettingSCMRoot: "git_scm_root",
		// Where every launched card's home goes. Read as stored: empty means the default, which is derived and never written.
		cardroot.Setting:                "card_root",
		store.SettingScratchRoot:        "scratch_root",
		gitsync.SettingCredentialHelper: "git_credential_helper",
		gitsync.SettingCredentialHosts:  "git_credential_hosts",
		// A second address file, for callers running as another account.
		// Empty means only the per-user one, which is right when the daemon
		// and its callers are the same person.
		SettingSharedLocation: "shared_location",
		// Where pull request review run folders are made. Empty means the default
		// under the daemon's data directory. Changing it orphans existing rows:
		// they keep the folder they were made in, which is then outside the root.
		store.SettingReviewsRoot: "reviews_root",
		// WHICH SHELL A PANE OPENS. Empty means the one `shellpick` found.
		//
		// It was documented, exported by the config export, and settable
		// nowhere: the only routes were editing the database or importing a
		// config. That mattered because it was the WORKAROUND for the shell
		// always being cmd, so the escape hatch for the problem was itself
		// unreachable by anybody hitting the problem.
		SettingShellCommand: "shell_command",
		SettingLoginCommand: "login_command",
		// The narrowest a runner's terminal goes. Empty means the default.
		SettingTerminalMinCols: "terminal_min_cols",
		// The daily limit per kind of atrium text. Empty is the default. See store/turnlimits.go.
		store.SettingTurnCauseLimits: "turn_cause_limits",
	} {
		v, err := s.st.Setting(key)
		if err != nil {
			continue
		}
		out[field] = v
	}
	// Sent rather than written into the board, so the wording lives in one
	// place and an old tab cannot show a different default than the daemon
	// would use.
	out["paste_preamble_default"] = DefaultPastePreamble
	out["merged_cull_grace_default"] = store.DefaultMergedCullGrace
	out["turn_cause_limit_default"] = map[string]any{"turns": store.DefaultTurnLimit, "tokens": store.DefaultTokenLimit}
	out["paste_preamble_none"] = PastePreambleNone
	out["user_css"] = s.userCSSPath()
	// What is actually in force, whatever the two boxes say. An empty box
	// means the default, and the person reading it wants the number.
	//
	// `scrollback_lines_now` is also how the board sizes xterm: it asks the
	// daemon rather than carrying a number of its own, so the two buffers
	// cannot be configured to disagree by editing only one of them.
	out["scrollback_mb_now"] = scrollbackMB(s.st)
	out["scrollback_lines_now"] = scrollbackLines(s.st)
	out["scrollback_mb_max"] = maxScrollbackMB
	out["scrollback_lines_max"] = maxScrollbackLines
	// The floor in force, and its bounds, so the board sizes a pane from the
	// daemon's number rather than one of its own.
	out["terminal_min_cols_now"] = TerminalMinCols(s.st)
	out["terminal_min_cols_default"] = defaultTerminalMinCols
	out["terminal_min_cols_min"] = minTerminalMinCols
	out["terminal_min_cols_max"] = maxTerminalMinCols
	// Report total scrollback capacity across live runners and shells.
	// This is the upper bound if every ring fills, not current memory usage.
	// Send separate values so the board can format the explanation.
	runners, shells := s.rings()
	out["scrollback_runners"] = runners
	out["scrollback_shells"] = shells
	out["scrollback_mb_total"] = scrollbackMB(s.st) * (runners + shells)
	// What the picker will actually use, resolved. An empty box means the
	// default set, and the person reading it wants to know what that came out
	// as rather than being told there is a default.
	out["browse_roots_now"] = s.browseRootsShown()
	if set, err := s.st.Setting(cardroot.Setting); err == nil {
		scm, _ := s.st.Setting(gitsync.SettingSCMRoot)
		if root, err := cardroot.Resolve(set, gitsync.EffectiveSCMRoot(scm)); err == nil {
			out["card_root_now"] = filepath.ToSlash(root)
		}
	}
	// And which shell an empty box comes out as, for the same reason. This one
	// is a search of PATH on the daemon's machine, so it is not something the
	// person reading the box could work out for themselves.
	out["shell_command_now"] = shellpick.Chosen()
	// AND WHETHER IT IS ACTUALLY THERE.
	//
	// `Chosen` always answers something: the search ends at `cmd.exe` or
	// `/bin/sh` whether or not either exists, because a floor that reports
	// nothing would leave the board unable to say anything at all. So the
	// board has no way to know a shell cannot be opened until it tries, and
	// what it draws in the meantime is a button that fails.
	//
	// The override is checked rather than the search, since the override is
	// what would run. Somebody who typed a name with a spelling mistake into
	// `shell_command` is the case this exists for.
	out["shell_command_ok"] = shellIsThere(s.st)
	// What the board is wearing, and everything it could wear. The list is
	// sent rather than written into the page so the picker and the validator
	// cannot disagree: there is one list and the daemon holds it.
	out["board_skin"] = s.SkinOrDefault()
	out["board_skins"] = Skins
	out["card_colors"] = s.CardColors()
	// How history is replayed, and what the other answers are. Reported even
	// when unset, because a setting that can be written and not read back is
	// one nobody can confirm took: the only evidence was a line in the pane
	// after detaching and attaching again.
	mode, _ := s.st.Setting(store.SettingReplayMode)
	if strings.TrimSpace(mode) == "" {
		mode = "screen"
	}
	out["replay_mode"] = mode
	out["replay_modes"] = []string{"raw", "screen", "flat"}
	// Whether a runner the room's exit interrupted mid-turn is told so when it
	// comes back. On unless switched off. See docs/runtime/unexpected-exit-wake.md.
	out["unexpected_exit_wake"] = s.st.UnexpectedExitOn()
	// Whether new terminals go to a pty host. Off, and nothing reads it yet
	// beyond the one place a terminal is spawned. See internal/daemon/term.go.
	out["pty_host"] = s.st.PtyHostOn()
	out["card_root_required"] = s.st.CardRootRequiredOn()
	// Whether the usage tab draws cache reads. Off unless switched on.
	out["usage_cache_reads"] = s.usageCacheReads()
	out["cruft_nightly"] = s.cruftNightly()
	out["guard_card_root"] = s.guardCardRoot()
	out["mcp_http"] = s.mcpHTTP()
	out["codex_statusline"] = s.codexStatusline()
	out["name_links"] = s.nameLinks()
	out["stuck_in_tool"] = s.stuckInTool()
	out["say_through_draft"] = s.sayThroughDraft()
	out["open_external_anywhere"] = s.openExternalAnywhere()
	// When the weekly limit resets, for the usage tab's "this week" range. See usageweek.go.
	out["usage_week_reset"] = s.usageWeekReset()
	// The cache keep-alive: the default for new Claude cards, whether the room
	// is suspended, and what refreshes cost this week. See keepalive.go.
	keepaliveSettingsView(s.st, out)
	s.forgeSettingsView(out)
	// Idle parking: as stored, and what is in force. See store/idlepark.go.
	stored, _ := s.st.Setting(store.SettingIdleParkAfter)
	out["idle_park_after"] = stored
	if d, on := s.st.IdleParkAfter(); on {
		out["idle_park_after_now"] = int64(d / time.Second)
	} else {
		out["idle_park_after_now"] = "off"
	}
	out["idle_park_after_default"] = int64(store.DefaultIdleParkAfter / time.Second)
	out["idle_park_after_min"] = int64(store.MinIdleParkAfter / time.Second)
	contextCycleView(s.st, out)
	out["worker_policy"] = s.st.WorkerPolicy()
	inputLagView(out)
	// Reported even when unset, so the setting can be read back as `above_normal`.
	out["lean_worker_gateway"] = s.st.LeanWorkerGateway()
	// What the room's hub forwarder lets a card do: `hub` or `none`. See store.SettingGitPush.
	out["git_push"] = s.st.GitPush()
	out["local_servers"], _ = s.st.Setting(store.SettingLocalServers)
	out["runner_priority"] = "above_normal"
	if !s.st.RunnerPriorityRaised() {
		out["runner_priority"] = "normal"
	}
	return out
}

// housekeeping writes one of the two timers.
//
// Validated here rather than trusted, because one of them deletes things. A
// value that is neither `off`, empty, nor a positive number of seconds is
// refused rather than stored and quietly ignored by the reader, which is how a
// setting ends up looking on and doing nothing.
func housekeeping(s *Server, key, value string) error {
	value = strings.TrimSpace(value)
	switch value {
	case "", "off":
		return s.st.SetSetting(key, "off")
	}
	secs, err := strconv.Atoi(value)
	if err != nil || secs <= 0 {
		return fmt.Errorf("%s takes a number of seconds or `off`, not %q", key, value)
	}
	return s.st.SetSetting(key, value)
}

// setSettings takes whichever settings are present in the body and leaves the
// rest alone, so a caller that knows about one does not have to send them all.
func (s *Server) setSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GlobalAuto *bool `json:"global_auto"`
		// Minutes is how long to leave it on. Absent or zero means no
		// deadline, which is what this switch did before and still the right
		// answer for somebody who means it.
		Minutes int `json:"global_auto_minutes"`
		// The two housekeeping timers, as strings so that `off` and a number
		// of seconds are the same field. Pointers, because not mentioning one
		// and setting it to `off` are different requests.
		SweepDead  *string `json:"sweep_dead_after"`
		PruneAfter *string `json:"prune_after"`
		// Days a pasted or uploaded file stays in a card's incoming folder, `off`, or empty for seven.
		IncomingKeepDays *string `json:"incoming_keep_days"`
		// Seconds a merged worker waits before it is culled, or `off`.
		MergedCullGrace *string `json:"merged_cull_grace"`
		// Seconds a landed worker waits after its runner exits before it is pruned, or `off`.
		LandedReclaimGrace *string `json:"landed_reclaim_grace"`
		// Minutes a room deploy hold may last before the room lifts it.
		DeployHoldMax *string `json:"deploy_hold_max"`
		// Megabytes of free space, or empty for the default.
		DiskWarnFree     *string `json:"disk_warn_free"`
		DiskCriticalFree *string `json:"disk_critical_free"`
		// Percent of one core, and minutes, or empty for the default.
		HostHogPct     *string `json:"host_hog_pct"`
		HostHogMinutes *string `json:"host_hog_minutes"`
		// Minutes a `when: done` message waits for the turn to end before the next
		// tool call carries it. Empty is fifteen.
		EscalateHeldAfter *string `json:"escalate_held_after"`
		// Minutes one turn may run before its card is flagged `long-turn`.
		EscalateTurnAfter *string `json:"escalate_turn_after"`
		// Minutes one tool call may run with idle processes before its card is flagged `stuck-in-tool`.
		EscalateIdleToolAfter *string `json:"escalate_idle_tool_after"`
		// The command that opens a file, on the machine atrium is on. A
		// pointer for the same reason as the timers: not mentioning it and
		// clearing it are different requests, and clearing it is how the open
		// button gets turned back off.
		Editor *string `json:"editor_command"`
		// The command that opens a card's directory in a terminal window, on
		// the machine atrium is on. A pointer for the same reason as the
		// editor: clearing it is how the action goes away again.
		Terminal *string `json:"terminal_command"`

		DictateServer *string `json:"dictate_server"`
		DictateModel  *string `json:"dictate_model"`
		LaunchFolder  *string `json:"launch_folder"`
		LaunchMode    *string `json:"launch_mode"`
		// Whether a pasted file is kept in the card, and the words that go in
		// front of the path. Pointers, again because clearing one is a request.
		PasteKeep     *string `json:"paste_keep"`
		PastePreamble *string `json:"paste_preamble"`
		// How far back a terminal remembers. Strings rather than numbers,
		// because empty is a value and means the default, and a JSON number
		// has no way to say it.
		ScrollbackMB    *string `json:"scrollback_mb"`
		ScrollbackLines *string `json:"scrollback_lines"`
		// Where the picker may look. A pointer, because clearing it back to
		// the default set is a request.
		BrowseRoots *string `json:"browse_roots"`
		OpenPaths   *string `json:"open_paths"`
		// The scm folder, `<scm_root>/<host>/<owner>/<repo>`, and the credential helper
		// for atrium's clones. Pointers, because clearing one is a request.
		GitSCMRoot *string `json:"git_scm_root"`
		CardRoot   *string `json:"card_root"`
		// Where this room's cards put throwaway files. Empty means each card's own folder.
		ScratchRoot         *string `json:"scratch_root"`
		GitCredentialHelper *string `json:"git_credential_helper"`
		GitCredentialHosts  *string `json:"git_credential_hosts"`
		// Where to publish the address for other accounts, and clearing it
		// back to nowhere is a request like the rest of these.
		SharedLocation *string `json:"shared_location"`
		// Where review run folders are made. Clearing it back to the default is a
		// request.
		ReviewsRoot *string `json:"reviews_root"`
		// WHICH SHELL A PANE OPENS, or `off` for none at all.
		//
		// This field was missing while the board posted it and the settings
		// pane drew a box for it, so the box has never done anything: the
		// value was decoded into a struct that had nowhere to put it and
		// dropped, and the answer came back with the old value, which reads
		// exactly like a save that worked.
		//
		// Nothing rejected it either. The guard above is a rule about one
		// specific pair of fields and not a check that every key is known.
		ShellCommand *string `json:"shell_command"`
		LoginCommand *string `json:"login_command"`
		// What the board wears. A pointer for the same reason: setting it back
		// to the one it shipped with is a thing somebody asks for.
		BoardSkin *string `json:"board_skin"`
		// The card colours: a default theme and a theme per provider/org/repo. See cardcolors.go.
		CardColors *CardColors `json:"card_colors"`
		// How a card's history is turned back into a terminal: `raw`, `screen`
		// or `flat`. See `store.SettingReplayMode`. Read on every attach, so
		// changing it here takes effect on the next attach rather than on a
		// restart, which is the entire point of it being a setting.
		ReplayMode *string `json:"replay_mode"`
		// The Windows priority class of a new runner and its pseudo console host:
		// `above_normal` or `normal`. See `store.SettingRunnerPriority`.
		RunnerPriority *string `json:"runner_priority"`
		// The servers the room keeps up, as JSON. See `store.SettingLocalServers`.
		LocalServers *string `json:"local_servers"`
		// The name of the mcp.json server that stands in for `mercurius` on a default
		// lean launch. A name, never a URL. See `store.SettingLeanWorkerGateway`.
		LeanWorkerGateway *string `json:"lean_worker_gateway"`
		// `hub` or `none`: whether a card may push to the hub through this room. See `store.SettingGitPush`.
		GitPush *string `json:"git_push"`
		// Whether this room logs terminal input lag. Applied at once, with no
		// restart. See inputlag.go.
		InputLag *bool `json:"input_lag_log"`
		// The narrowest a runner's terminal goes, in columns. A string like the
		// scrollback boxes, because empty is a value and means the default.
		TerminalMinCols *string `json:"terminal_min_cols"`
		// The context limit per harness, which the hub owns and hands to every room, and where a cycling card
		// writes its handoff. See contextsize.go.
		ContextLimits     *map[string]int `json:"context_limits"`
		ContextHandoffDir *string         `json:"context_handoff_dir"`
		RestartWrapWaitS  *string         `json:"restart_wrap_wait_s"`
		// The default model and the dollar budget for an agent-launched card. The hub owns it, like
		// context_limits. See store/workerpolicy.go.
		WorkerPolicy *rules.WorkerPolicy `json:"worker_policy"`
		// Whether this room types the unexpected-exit notice. Stored as `on` or
		// `off`, and read at the next stop, start or delivery.
		UnexpectedExit   *bool `json:"unexpected_exit_wake"`
		PtyHost          *bool `json:"pty_host"`
		CardRootRequired *bool `json:"card_root_required"`
		// Whether a NEW Claude card starts with the cache keep-alive on. Never
		// applied to a card that already exists. See keepalive.go.
		KeepaliveDefault *bool `json:"cache_keepalive_default"`
		// Whether a card whose cache is no longer being warmed hands off and clears just before it goes cold.
		ColdHandoff *bool `json:"cache_cold_handoff"`
		// Whether the usage tab draws cache reads. Broadcast so other tabs follow.
		UsageCacheReads *bool `json:"usage_cache_reads"`
		CruftNightly    *bool `json:"cruft_nightly"`
		GuardCardRoot   *bool `json:"guard_card_root"`
		MCPHTTP         *bool `json:"mcp_http"`
		CodexStatusline *bool `json:"codex_statusline"`
		NameLinks       *bool `json:"name_links"`
		StuckInTool     *bool `json:"stuck_in_tool"`
		SayThroughDraft *bool `json:"say_through_draft"`
		// The removed open externally's switch, still stored. See SettingOpenExternalAnywhere.
		OpenExternalAnywhere *bool `json:"open_external_anywhere"`
		// When the weekly limit resets: weekday, time and time zone. One per board. See usageweek.go.
		UsageWeekReset *UsageWeekReset `json:"usage_week_reset"`
		// Clears the room's keep-alive suspension. Only false means anything:
		// atrium suspends, a person clears.
		KeepaliveSuspended *bool `json:"cache_keepalive_suspended"`
		// How long a card sits idle before it is parked: seconds, or off.
		IdleParkAfter *string `json:"idle_park_after"`
		// The daily limit per kind of atrium text: JSON, empty for the default, or off.
		TurnCauseLimits *string `json:"turn_cause_limits"`
	}
	// Read once and decoded twice: into the struct, which is what the handler
	// works from, and into a map, which is the only way to notice a field that
	// has no struct member. The guard further down needs the second one, and
	// the whole point of that guard is a field nobody has added yet.
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	launchMode := ""
	if body.LaunchMode != nil {
		if launchMode, err = launchModeOf(*body.LaunchMode); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	raw := map[string]json.RawMessage{}
	// A body that decoded into the struct but not into a map is not possible,
	// so this cannot fail on its own. Ignored rather than reported, which keeps
	// one malformed body from producing two different errors depending on which
	// decode noticed first.
	_ = json.Unmarshal(payload, &raw)

	// AN EXPRESSION MAY BE STORED WHERE IT WAS TYPED, AND NOWHERE ELSE.
	//
	// The board compiles two operator-supplied functions with `new Function` to
	// group cards. That is safe for exactly one reason: `groupingPrefs()` reads
	// `localStorage`, so the code running in a browser was typed into that
	// browser by whoever was sitting at it, and somebody who can write it can
	// already open dev tools.
	//
	// Moving that storage here would change what it is. A daemon-side
	// expression is something one machine typed and another machine runs, which
	// is a stored XSS with a friendly name, and these functions run with full
	// page scope: `fetch` is in hand, and the board can read this machine's
	// filesystem through `/v1/browse`, every card's title, every worktree path
	// and the audit log. It stops being a grouping rule and becomes a
	// general-purpose exfiltration primitive the moment somebody other than the
	// operator can supply one.
	//
	// It is a reasonable thing to WANT: grouping is board-wide and today it is
	// lost when you open a different browser. So this is a refusal with a
	// reason rather than a silence, because the way this goes wrong is somebody
	// adding the obvious field, seeing it work, and shipping it. The answers
	// that do work are in `docs/backlog.md`: a restricted expression language, a
	// worker with no network, or a fixed menu for the shared case.
	//
	// Checked on the RAW body rather than a struct field, because the failure
	// being guarded is a field that does not exist yet.
	//
	// AHEAD OF EVERY WRITE BELOW, and that is not tidiness. A body carrying a
	// grouping expression beside a legitimate setting has to be refused whole:
	// applying half of it and reporting a failure is the worst of both, since
	// the caller reads an error and the machine has changed anyway.
	for _, banned := range []string{"group_by", "group_order"} {
		if _, ok := raw[banned]; ok {
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"%s cannot be stored here. a grouping expression is compiled and run by whichever "+
					"browser loads the board, so keeping it daemon-side means one machine typing code "+
					"that another machine runs. it stays in localStorage. see docs/backlog.md, "+
					"\"the grouping expression\"", banned))
			return
		}
	}

	if body.OpenExternalAnywhere != nil && !edge.LocalOperator(r) {
		writeErr(w, http.StatusForbidden, fmt.Errorf("opening files outside atrium's folders is switched "+
			"from the machine the room runs on%s", edge.ProxyNote(r)))
		return
	}

	if body.Minutes < 0 || body.Minutes > maxAutoMinutes {
		writeErr(w, http.StatusBadRequest, fmt.Errorf(
			"auto mode can be left on for up to %d minutes, or with no deadline at all",
			maxAutoMinutes))
		return
	}
	drained := 0
	if body.GlobalAuto != nil {
		var until *time.Time
		if *body.GlobalAuto && body.Minutes > 0 {
			t := time.Now().UTC().Add(time.Duration(body.Minutes) * time.Minute)
			until = &t
		}
		if err := s.st.SetGlobalAutoUntil(*body.GlobalAuto, until); err != nil {
			s.fail(w, err)
			return
		}
		// Turning it on empties the queue it was turned on because of. The
		// chain only runs when a request arrives, so anything already waiting
		// had asked before the switch existed and would sit there under a
		// header saying nothing will stop to ask.
		if *body.GlobalAuto && s.DrainAuto != nil {
			n, err := s.DrainAuto()
			if err != nil {
				// Not fatal. The setting is written and every later request is
				// approved, so reporting a failure here would undersell what
				// did happen.
				log.Printf("[atrium] could not drain the queue: %v", err)
			}
			drained = n
		}
		// Every open board, so a switch this broad is never on in one tab and
		// off in another.
		s.Broadcast("settings", globalAutoView(s))
	}
	for key, value := range map[string]*string{
		store.SettingSweepDead:          body.SweepDead,
		store.SettingPruneAfter:         body.PruneAfter,
		store.SettingMergedCullGrace:    body.MergedCullGrace,
		store.SettingLandedReclaimGrace: body.LandedReclaimGrace,
	} {
		if value == nil {
			continue
		}
		if (key == store.SettingMergedCullGrace || key == store.SettingLandedReclaimGrace) && strings.TrimSpace(*value) == "" {
			if err := s.st.SetSetting(key, ""); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			continue
		}
		if err := housekeeping(s, key, *value); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if body.IncomingKeepDays != nil {
		v := strings.TrimSpace(*body.IncomingKeepDays)
		if n, err := strconv.Atoi(v); v != "" && v != "off" && (err != nil || n <= 0) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("incoming_keep_days is a whole number of days, off, or empty for the default"))
			return
		}
		if err := s.st.SetSetting(store.SettingIncomingKeepDays, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	for key, value := range map[string]*string{
		store.SettingDiskWarnFree:     body.DiskWarnFree,
		store.SettingDiskCriticalFree: body.DiskCriticalFree,
	} {
		if value == nil {
			continue
		}
		v := strings.TrimSpace(*value)
		if n, err := strconv.Atoi(v); v != "" && (err != nil || n <= 0) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("%s is a number of megabytes, or empty for the default", key))
			return
		}
		if err := s.st.SetSetting(key, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	for key, value := range map[string]*string{
		store.SettingHostHogPct:     body.HostHogPct,
		store.SettingHostHogMinutes: body.HostHogMinutes,
	} {
		if value == nil {
			continue
		}
		v := strings.TrimSpace(*value)
		if n, err := strconv.Atoi(v); v != "" && (err != nil || n <= 0) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("%s is a whole number, or empty for the default", key))
			return
		}
		if err := s.st.SetSetting(key, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if body.DeployHoldMax != nil {
		// Whole minutes, or empty for the default. Never off: a hold nobody lifts
		// would refuse every call on the room for good.
		v := strings.TrimSpace(*body.DeployHoldMax)
		if n, err := strconv.Atoi(v); v != "" && (err != nil || n <= 0) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("deploy_hold_max is a number of minutes, or empty for 60"))
			return
		}
		if err := s.st.SetSetting(store.SettingDeployHoldMax, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if body.EscalateHeldAfter != nil {
		v := strings.TrimSpace(*body.EscalateHeldAfter)
		if n, err := strconv.Atoi(v); v != "" && (err != nil || n <= 0) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("escalate_held_after is a number of minutes, or empty for 15"))
			return
		}
		if err := s.st.SetSetting(store.SettingEscalateHeldAfter, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if body.EscalateIdleToolAfter != nil {
		v := strings.TrimSpace(*body.EscalateIdleToolAfter)
		if n, err := strconv.Atoi(v); v != "" && (err != nil || n <= 0) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("escalate_idle_tool_after is a number of minutes, or empty for 15"))
			return
		}
		if err := s.st.SetSetting(store.SettingEscalateIdleToolAfter, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if body.EscalateTurnAfter != nil {
		// Whole minutes, or empty for the default. Never off: a turn that never
		// flags is the runaway nobody hears about.
		v := strings.TrimSpace(*body.EscalateTurnAfter)
		if n, err := strconv.Atoi(v); v != "" && (err != nil || n <= 0) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("escalate_turn_after is a number of minutes, or empty for 45"))
			return
		}
		if err := s.st.SetSetting(store.SettingEscalateTurnAfter, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if body.Editor != nil {
		// Stored as typed, minus the surrounding space. Not validated against
		// anything on disk: a command that is not there fails at the moment
		// somebody presses open and says which program it could not run, which
		// is more use than refusing to save a line that would work tomorrow
		// when the tool is installed.
		if err := s.st.SetSetting(SettingEditor, strings.TrimSpace(*body.Editor)); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Terminal != nil {
		// Stored as typed, minus the surrounding space, and not checked
		// against anything on disk. `wt.exe -d {path}` is the example worth
		// knowing: it opens a tab in the running Windows Terminal at that
		// directory. A command that is not installed fails when somebody
		// presses the entry and says which program it could not run.
		if err := s.st.SetSetting(SettingTerminal, strings.TrimSpace(*body.Terminal)); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.LaunchMode != nil {
		if err := s.st.SetSetting(SettingLaunchMode, launchMode); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.LaunchFolder != nil {
		if err := s.st.SetSetting(SettingLaunchFolder, launchFolderOf(*body.LaunchFolder)); err != nil {
			s.fail(w, err)
			return
		}
	}
	for key, v := range map[string]*string{SettingDictateServer: body.DictateServer, SettingDictateModel: body.DictateModel} {
		if v == nil {
			continue
		}
		if err := s.st.SetSetting(key, strings.TrimSpace(*v)); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.PasteKeep != nil {
		// Two values and nothing else. Anything unrecognised would read as
		// `keep` at the one place that asks, which is a setting that looks
		// changed and is not.
		v := strings.ToLower(strings.TrimSpace(*body.PasteKeep))
		if v == "" {
			v = "keep"
		}
		if v != "keep" && v != "scrap" {
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"a pasted file is either `keep` or `scrap`, not %q", v))
			return
		}
		if err := s.st.SetSetting(SettingPasteKeep, v); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.PastePreamble != nil {
		// Kept exactly as typed, trailing space and all. The space between the
		// words and the path is part of what somebody wrote, and trimming it
		// would join the two.
		if err := s.st.SetSetting(SettingPastePreamble, *body.PastePreamble); err != nil {
			s.fail(w, err)
			return
		}
	}

	// Checked before either is written, so a bad number in the second box does
	// not leave the first one changed.
	if body.ScrollbackMB != nil || body.ScrollbackLines != nil {
		var mb, lines string
		var err error
		if body.ScrollbackMB != nil {
			mb, err = checkNum("the daemon's scrollback, in megabytes", *body.ScrollbackMB, maxScrollbackMB)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if body.ScrollbackLines != nil {
			lines, err = checkNum("the terminal's scrollback, in lines", *body.ScrollbackLines, maxScrollbackLines)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if body.ScrollbackMB != nil {
			if err := s.st.SetSetting(SettingScrollbackMB, mb); err != nil {
				s.fail(w, err)
				return
			}
		}
		if body.ScrollbackLines != nil {
			if err := s.st.SetSetting(SettingScrollbackLines, lines); err != nil {
				s.fail(w, err)
				return
			}
		}
	}

	if body.GitSCMRoot != nil {
		// An absolute path on this machine, or `~/...`, or empty to unset it.
		v := strings.TrimSpace(*body.GitSCMRoot)
		if v != "" && !filepath.IsAbs(filepath.FromSlash(v)) && v != "~" && !strings.HasPrefix(v, "~/") {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("git.scm_root is an absolute path on this machine, or ~/..., or empty to unset it"))
			return
		}
		if strings.ContainsAny(v, "\x00\n\r") {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("git.scm_root is one path on one line"))
			return
		}
		if err := s.st.SetSetting(gitsync.SettingSCMRoot, v); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.CardRoot != nil {
		v := strings.TrimSpace(*body.CardRoot)
		if v != "" {
			scm, _ := s.st.Setting(gitsync.SettingSCMRoot)
			if body.GitSCMRoot != nil {
				scm = strings.TrimSpace(*body.GitSCMRoot)
			}
			if _, err := cardroot.Check(v, cardroot.StateDir(), gitsync.EffectiveSCMRoot(scm)); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if err := s.st.SetSetting(cardroot.Setting, v); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.ScratchRoot != nil {
		v := strings.TrimSpace(*body.ScratchRoot)
		if v != "" {
			abs, err := scratch.Check(v)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			v = abs
		}
		if err := s.st.SetSetting(store.SettingScratchRoot, v); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.GitCredentialHosts != nil {
		v := strings.TrimSpace(*body.GitCredentialHosts)
		if strings.ContainsAny(v, "\x00\n\r/@:") {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("git.credential_hosts is plain hostnames, separated by commas or spaces"))
			return
		}
		if err := s.st.SetSetting(gitsync.SettingCredentialHosts, v); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.GitCredentialHelper != nil {
		v := strings.TrimSpace(*body.GitCredentialHelper)
		if strings.ContainsAny(v, "\x00\n\r") {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("git.credential_helper is one line"))
			return
		}
		if err := s.st.SetSetting(gitsync.SettingCredentialHelper, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.BrowseRoots != nil {
		// Stored as typed. Nothing is validated here on purpose: a root that
		// does not exist is dropped when the set is resolved, and refusing one
		// at save time would stop somebody preparing a list for a drive that
		// is not plugged in.
		if err := s.st.SetSetting(SettingBrowseRoots, *body.BrowseRoots); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.OpenPaths != nil {
		if err := s.st.SetSetting(SettingOpenPaths, *body.OpenPaths); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.SharedLocation != nil {
		// Stored as typed, and it TAKES EFFECT ON THE NEXT START rather than
		// now. Writing the file from here would mean a daemon that publishes
		// its address to wherever the last save named, including a directory
		// somebody typed halfway. Restarting is a thing the operator does
		// anyway and the board says so beside the box.
		if err := s.st.SetSetting(SettingSharedLocation,
			strings.TrimSpace(*body.SharedLocation)); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.ReviewsRoot != nil {
		if err := s.st.SetSetting(store.SettingReviewsRoot, strings.TrimSpace(*body.ReviewsRoot)); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.ShellCommand != nil {
		// Stored as typed, including `off`, which means this machine opens no
		// shells at all. Not validated against PATH: a name that is wrong
		// today is right the moment the thing is installed, and refusing it
		// would mean the box cannot be filled in before the tool is. What the
		// name comes out as, and whether it resolves, are both reported back
		// by `shell_command_now` and `shell_command_ok`.
		if err := s.st.SetSetting(SettingShellCommand,
			strings.TrimSpace(*body.ShellCommand)); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.LoginCommand != nil {
		if err := s.st.SetSetting(SettingLoginCommand, strings.TrimSpace(*body.LoginCommand)); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.BoardSkin != nil {
		// Refused rather than stored, unlike the browse roots above, and the
		// two differ for a reason. A root that does not exist yet is a list
		// somebody is preparing, and it costs nothing to hold. An unknown skin
		// can never become right: it names a rule that is not in the
		// stylesheet, so the board would save it, wear it, and look exactly as
		// it did before.
		name := strings.TrimSpace(*body.BoardSkin)
		if !KnownSkin(name) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"no skin called %q. the ones there are: %s", name, strings.Join(Skins, ", ")))
			return
		}
		if err := s.st.SetSetting(SettingBoardSkin, name); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.CardColors != nil {
		if err := s.setCardColors(*body.CardColors); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		s.Broadcast("settings", globalAutoView(s))
	}
	if body.ReplayMode != nil {
		// Refused rather than stored, for the same reason as the skin: a mode
		// nobody implements would save, read back, and render exactly as the
		// default did, so the setting would look like it took and do nothing.
		mode := strings.ToLower(strings.TrimSpace(*body.ReplayMode))
		switch mode {
		case "", "raw", "screen", "flat":
		default:
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"no replay mode called %q. the ones there are: raw, screen, flat", mode))
			return
		}
		if err := s.st.SetSetting(store.SettingReplayMode, mode); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.LeanWorkerGateway != nil {
		// A server NAME from the runner's mcp.json, never a URL: a header or a token
		// must not land in this table. Whether the name is in mcp.json is checked at
		// launch, where the config is read, and refused there with the names it has.
		v := strings.TrimSpace(*body.LeanWorkerGateway)
		if strings.ContainsAny(v, "/: \t") {
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"lean_worker_gateway is a server NAME from the runner's mcp.json, like mercurius-worker, never a URL. got %q", v))
			return
		}
		if check := s.leanGatewayCheck(); v != "" && check != nil {
			if err := check(v); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if err := s.st.SetSetting(store.SettingLeanWorkerGateway, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.GitPush != nil {
		// Refused rather than stored: an unknown value would read as `none` and look like it took.
		v := strings.ToLower(strings.TrimSpace(*body.GitPush))
		if v == "" {
			v = store.GitPushHub
		}
		if v != store.GitPushHub && v != store.GitPushNone {
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"git_push is hub or none, and %q is neither. none stops cards pushing to the hub, hub lets them", v))
			return
		}
		if err := s.st.SetSetting(store.SettingGitPush, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.LocalServers != nil {
		v := strings.TrimSpace(*body.LocalServers)
		if _, err := store.ParseLocalServers(v); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetSetting(store.SettingLocalServers, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.RunnerPriority != nil {
		// Refused rather than stored: an unknown class would read as the default and look like it took.
		v := strings.ToLower(strings.TrimSpace(*body.RunnerPriority))
		switch v {
		case "":
			v = "above_normal"
		case "above_normal", "normal":
		default:
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"no runner priority called %q. the ones there are: above_normal, normal", v))
			return
		}
		if err := s.st.SetSetting(store.SettingRunnerPriority, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.TerminalMinCols != nil {
		v, err := checkMinCols(*body.TerminalMinCols)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetSetting(SettingTerminalMinCols, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.ContextLimits != nil {
		v, err := rules.CheckContextLimits(*body.ContextLimits)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetSetting(rules.SettingContextLimits, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.WorkerPolicy != nil {
		v, err := rules.CheckWorkerPolicy(*body.WorkerPolicy)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetSetting(rules.SettingWorkerPolicy, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.RestartWrapWaitS != nil {
		v, err := store.CheckRestartWrapWait(*body.RestartWrapWaitS)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetSetting(store.SettingRestartWrapWait, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.ContextHandoffDir != nil {
		v, err := store.CheckContextHandoffDir(*body.ContextHandoffDir)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetSetting(store.SettingContextHandoffDir, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.IdleParkAfter != nil {
		v, err := store.CheckIdleParkAfter(*body.IdleParkAfter)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetSetting(store.SettingIdleParkAfter, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.TurnCauseLimits != nil {
		v := strings.TrimSpace(*body.TurnCauseLimits)
		if _, err := store.ParseTurnLimits(v); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetSetting(store.SettingTurnCauseLimits, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.UnexpectedExit != nil {
		v := "off"
		if *body.UnexpectedExit {
			v = "on"
		}
		if err := s.st.SetSetting(store.SettingUnexpectedExit, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.PtyHost != nil {
		v := "off"
		if *body.PtyHost {
			v = "on"
		}
		if err := s.st.SetSetting(store.SettingPtyHost, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.CardRootRequired != nil {
		v := "off"
		if *body.CardRootRequired {
			v = "on"
		}
		if err := s.st.SetSetting(store.SettingCardRootRequired, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.KeepaliveDefault != nil {
		if err := s.st.SetKeepaliveDefault(*body.KeepaliveDefault); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.ColdHandoff != nil {
		if err := s.st.SetColdHandoff(*body.ColdHandoff); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.KeepaliveSuspended != nil {
		if *body.KeepaliveSuspended {
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"keep-alive is suspended by atrium when a refresh looks wrong. it can only be cleared here"))
			return
		}
		if err := s.st.SetKeepaliveSuspended(""); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.UsageCacheReads != nil {
		v := "off"
		if *body.UsageCacheReads {
			v = "on"
		}
		if err := s.st.SetSetting(SettingUsageCacheReads, v); err != nil {
			s.fail(w, err)
			return
		}
		s.Broadcast("settings", globalAutoView(s))
	}

	if body.UsageWeekReset != nil {
		if err := s.setUsageWeekReset(*body.UsageWeekReset); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		s.Broadcast("settings", globalAutoView(s))
	}

	if body.CruftNightly != nil {
		v := "off"
		if *body.CruftNightly {
			v = "on"
		}
		if err := s.st.SetSetting(SettingCruftNightly, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.GuardCardRoot != nil {
		v := "off"
		if *body.GuardCardRoot {
			v = "on"
		}
		if err := s.st.SetSetting(SettingGuardCardRoot, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.MCPHTTP != nil {
		v := "off"
		if *body.MCPHTTP {
			v = "on"
		}
		if err := s.st.SetSetting(SettingMCPHTTP, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.CodexStatusline != nil {
		v := "off"
		if *body.CodexStatusline {
			v = "on"
		}
		if err := s.st.SetSetting(SettingCodexStatusline, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.SayThroughDraft != nil {
		v := "off"
		if *body.SayThroughDraft {
			v = "on"
		}
		if err := s.st.SetSetting(SettingSayThroughDraft, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.StuckInTool != nil {
		v := "off"
		if *body.StuckInTool {
			v = "on"
		}
		if err := s.st.SetSetting(SettingStuckInTool, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.NameLinks != nil {
		v := "off"
		if *body.NameLinks {
			v = "on"
		}
		if err := s.st.SetSetting(SettingNameLinks, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.OpenExternalAnywhere != nil {
		v := "off"
		if *body.OpenExternalAnywhere {
			v = "on"
		}
		if err := s.st.SetSetting(SettingOpenExternalAnywhere, v); err != nil {
			s.fail(w, err)
			return
		}
	}

	if body.InputLag != nil {
		if err := setInputLag(s.st, *body.InputLag); err != nil {
			s.fail(w, err)
			return
		}
	}

	out := globalAutoView(s)
	out["drained"] = drained
	writeJSON(w, http.StatusOK, out)
}

// SettingUsageCacheReads is `on` when the usage tab draws cache reads. Unset is off.
const SettingUsageCacheReads = "usage_cache_reads"

func (s *Server) usageCacheReads() bool {
	v, err := s.st.Setting(SettingUsageCacheReads)
	return err == nil && strings.TrimSpace(v) == "on"
}

// SettingCruftNightly is `on` when the room runs the nightly cruft pass. Unset is off.
const SettingCruftNightly = "cruft_nightly"

func (s *Server) cruftNightly() bool {
	v, err := s.st.Setting(SettingCruftNightly)
	return err == nil && strings.TrimSpace(v) == "on"
}

// SettingGuardCardRoot is `on` when the guard refuses a card's writes in the card root outside its own folder. Unset is off.
const SettingGuardCardRoot = "guard_card_root"

func (s *Server) guardCardRoot() bool {
	v, err := s.st.Setting(SettingGuardCardRoot)
	return err == nil && strings.TrimSpace(v) == "on"
}

// SettingMCPHTTP is experimental, so unset is off. See internal/daemon/mcphttp.go.
const SettingMCPHTTP = "mcp_http"

func (s *Server) mcpHTTP() bool {
	v, err := s.st.Setting(SettingMCPHTTP)
	return err == nil && strings.TrimSpace(v) == "on"
}

// SettingCodexStatusline is experimental, so unset is off. A codex launch gets atrium's statusline provider when on.
const SettingCodexStatusline = "codex_statusline"

func (s *Server) codexStatusline() bool {
	v, err := s.st.Setting(SettingCodexStatusline)
	return err == nil && strings.TrimSpace(v) == "on"
}

// SettingNameLinks is experimental, so unset is off. The links atrium hands out name the room and the card, not its id.
const SettingNameLinks = "name_links"

func (s *Server) nameLinks() bool {
	v, err := s.st.Setting(SettingNameLinks)
	return err == nil && strings.TrimSpace(v) == "on"
}

// SettingStuckInTool is experimental, so unset is off. A card whose tool call has run long with its processes idle is
// flagged. See internal/daemon/toolstuck.go.
const SettingStuckInTool = "stuck_in_tool"

func (s *Server) stuckInTool() bool {
	v, err := s.st.Setting(SettingStuckInTool)
	return err == nil && strings.TrimSpace(v) == "on"
}

// SettingSayThroughDraft is experimental, so unset is off. A say that meets an unsent line is let through it: the line
// is copied, cleared, the say typed and the line typed back. See internal/daemon/saythrough.go.
const SettingSayThroughDraft = "say_through_draft"

func (s *Server) sayThroughDraft() bool {
	v, err := s.st.Setting(SettingSayThroughDraft)
	return err == nil && strings.TrimSpace(v) == "on"
}

// SettingOpenExternalAnywhere is the stored switch of the removed open externally. Only settings reads it.
const SettingOpenExternalAnywhere = "open_external_anywhere"

func (s *Server) openExternalAnywhere() bool {
	v, err := s.st.Setting(SettingOpenExternalAnywhere)
	return err == nil && strings.TrimSpace(v) == "on"
}

// shellIsThere reports whether a shell could actually be opened on this
// machine.
//
// The board draws a control that opens one, and it had no way to know the
// answer before pressing it. `shellpick.Chosen` always names something,
// because its search ends at `cmd.exe` or `/bin/sh` whether or not either is
// installed: a floor that reported nothing would leave the board unable to say
// what an empty box means.
//
// So the name is resolved on PATH, the same lookup the daemon does when it
// starts one. The override wins, since the override is what would run, and a
// spelling mistake typed into `shell_command` is the case this exists for.
func shellIsThere(st *store.Store) bool {
	v := ""
	if got, err := st.Setting(SettingShellCommand); err == nil {
		v = strings.TrimSpace(got)
	}
	// OFF MEANS NO SHELL ON THIS MACHINE.
	//
	// There was an off switch and it was an accident: the shell was a runner,
	// and disabling that row turned shells off. Removing the row removed the
	// switch with it, which left the only way to stop atrium opening a shell
	// being to name a command that does not exist.
	if strings.EqualFold(v, "off") {
		return false
	}
	name := ""
	if fields := strings.Fields(v); len(fields) > 0 {
		name = fields[0]
	}
	if name == "" {
		name, _ = shellpick.Pick()
	}
	return name != "" && LookPath(name) != ""
}

// forgeSettingsView adds the forge alerts open now to a settings answer. A room keeps no forge configuration: the
// logins and the forge entries are the hub's (GET /_hub/forge on the hub).
func (s *Server) forgeSettingsView(out map[string]any) {
	if s.ForgeAccess != nil {
		out["forge_access"] = s.ForgeAccess()
	}
}
