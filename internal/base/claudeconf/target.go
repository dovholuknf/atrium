package claudeconf

import (
	"os"
	"path/filepath"
	"slices"
)

// Target is the runner whose hook configuration is being read or written.
//
// Claude Code and Codex use the same file format: a `hooks` object keyed by event name, each holding matcher entries,
// each holding a list of `{type, command}`. The file, the set of events and the trust step differ.
// docs/runtime/other-runners.md has the payloads.
type Target struct {
	// ID is what atrium calls this runner, matching the harness id.
	ID string `json:"id"`
	// Label is for reading.
	Label string `json:"label"`
	// Path answers where the file lives.
	Path func() (string, error) `json:"-"`
	// Wanted is the set of hooks atrium can register for this runner.
	Wanted []HookEvent `json:"-"`
	// Trust is what a person must do after the file is written. Empty when writing is enough. Codex refuses a hook it
	// has not been shown, and atrium does not touch its trust store.
	Trust string `json:"trust,omitempty"`
	// ProgramUnquoted says this runner reads the first word of a command as the program and does no quote handling on
	// it. Codex fails on a quoted program but honors quotes on the arguments. Claude Code uses a shell, so it needs the
	// quotes.
	ProgramUnquoted bool `json:"-"`
	// Named says the hook command must say which runner is reporting. Every hook subcommand assumes claude otherwise.
	Named bool `json:"-"`
	// NeedsPowerShell stands in for the Git Bash probe, so a test can fake
	// either answer. Nil means ask the machine. See shell.go.
	NeedsPowerShell func() bool `json:"-"`
	// PowerShellOnWindows says this runner hands a command to PowerShell on Windows, so a quoted program needs the
	// call operator there. Copilot does, and takes no `shell` key to say otherwise.
	PowerShellOnWindows bool `json:"-"`
}

// Claude Code, in ~/.claude/settings.json.
var Claude = Target{
	ID:     "claude",
	Label:  "claude code",
	Path:   UserSettingsPath,
	Wanted: WantedHooks,
}

// Codex, in $CODEX_HOME/hooks.json. Native approvals use their own output protocol.
var Codex = Target{
	ID:    "codex",
	Label: "codex",
	Path:  CodexHooksPath,
	Trust: "codex will not run a hook it has not been shown. start a codex session and " +
		"approve it once, or pass --dangerously-bypass-hook-trust.",
	ProgramUnquoted: true,
	Named:           true,
	Wanted: []HookEvent{
		{Hook: "PermissionRequest", Event: permissionEvent, Sub: "hook", Arg: "permission",
			Why:     "a native approval waits on the board until you answer it",
			Timeout: gateTimeout,
			Warn: "routes native Codex approvals through atrium. unreachable atrium falls back to " +
				"Codex's approval prompt. command edits are denied with instructions to retry."},
		{Hook: "SessionStart", Event: "session-start", Sub: "session", Arg: "start",
			Why: "a card appears when a session opens, before it does anything"},
		{Hook: "SessionEnd", Event: "session-end", Sub: "session", Arg: "end",
			Why: "the card goes to finished when the session closes"},
		{Hook: "PreToolUse", Event: "tool-start", Sub: "hook", Arg: "tool-start",
			Why: "which tool a session is running right now"},
		{Hook: "PostToolUse", Event: "tool-end", Sub: "hook", Arg: "tool-end",
			Why: "when that tool finished, so the card stops claiming it"},
		{Hook: "UserPromptSubmit", Event: "prompt", Sub: "hook", Arg: "prompt",
			Why: "you answered, so the card leaves ready"},
		{Hook: "SubagentStart", Event: "subagent-start", Sub: "hook", Arg: "subagent-start",
			Why: "the subagent count going up"},
		{Hook: "SubagentStop", Event: "subagent-end", Sub: "hook", Arg: "subagent-end",
			Why: "and coming back down"},
		// Not seen to fire in a probe. A compaction with no `trigger` word is still recorded.
		{Hook: "PreCompact", Event: "compacting", Sub: "session", Arg: "compact",
			Why: "the card records the moment this session forgot something"},
		{Hook: "Stop", Event: "turn-end", Sub: "turn", Arg: "end",
			Why:      "a message reaches a session that is sitting idle, and the card moves to ready",
			Optional: true,
			Warn: "this is the only hook that can change what a session does. it answers the " +
				"end of a turn, and answering with a message makes the session keep working on " +
				"it. that is how an idle session is reached at all. codex honors the same block " +
				"and the same stop_hook_active guard claude does, both confirmed against a live " +
				"session, so the loop that guard prevents is prevented here too."},
	},
}

// Gemini, in ~/.gemini/settings.json. Event names differ from claude's, the payload fields do not. A permission ask
// reaches a hook only as a Notification, which cannot answer it, so the ask is shown on the board and answered at the
// terminal. Timeouts are milliseconds there, and only the permission gate sets one.
var Gemini = Target{
	ID:    "gemini",
	Label: "gemini",
	Path:  GeminiSettingsPath,
	Named: true,
	Wanted: []HookEvent{
		{Hook: "SessionStart", Event: "session-start", Sub: "session", Arg: "start",
			Why: "a card appears when a session opens, before it does anything"},
		{Hook: "SessionEnd", Event: "session-end", Sub: "session", Arg: "end",
			Why: "the card goes to finished when the session closes"},
		{Hook: "BeforeTool", Event: "tool-start", Sub: "hook", Arg: "tool-start",
			Why: "which tool a session is running right now"},
		{Hook: "AfterTool", Event: "tool-end", Sub: "hook", Arg: "tool-end",
			Why: "when that tool finished, so the card stops claiming it"},
		{Hook: "BeforeAgent", Event: "prompt", Sub: "hook", Arg: "prompt",
			Why: "a turn began, so the card leaves needs-input"},
		{Hook: "Notification", Event: "waiting", Sub: "hook", Arg: "notification",
			Why: "gemini put a permission question on screen and is waiting on it"},
		{Hook: "PreCompress", Event: "compacting", Sub: "session", Arg: "compact",
			Why: "the card records the moment this session forgot something"},
		{Hook: "AfterAgent", Event: "turn-end", Sub: "turn", Arg: "end",
			Why:      "a message reaches a session that is sitting idle, and the card moves to needs-input",
			Optional: true,
			Warn: "answering the end of a turn with a message makes the session keep working on it. it refuses " +
				"to block twice in a row and it lets the turn end whenever atrium is not reachable."},
	},
}

// Qwen Code, in ~/.qwen/settings.json. A fork of gemini that took claude's event names and a PermissionRequest hook, so
// its table is codex's with the file moved. Its timeouts are seconds, and a value of 1000 or more is read as
// milliseconds, so the gate's day is written in milliseconds to stay a day.
var Qwen = Target{
	ID:    "qwen",
	Label: "qwen code",
	Path:  QwenSettingsPath,
	Named: true,
	Wanted: func() []HookEvent {
		w := slices.Clone(Codex.Wanted)
		w[0].Timeout = gateTimeout * 1000
		w[0].Warn = "routes native Qwen Code approvals through atrium. unreachable atrium falls back to Qwen Code's " +
			"approval prompt. command edits are denied with instructions to retry."
		w[len(w)-1].Warn = "answering the end of a turn with a message makes the session keep working on it. it " +
			"refuses to block twice in a row and it lets the turn end whenever atrium is not reachable."
		return w
	}(),
}

// CodexAt is Codex with its hooks in codexHome, a runner row's CODEX_HOME, and Codex itself when codexHome is "".
func CodexAt(codexHome string) Target {
	t := Codex
	if codexHome != "" {
		t.Path = func() (string, error) { return filepath.Join(codexHome, "hooks.json"), nil }
	}
	return t
}

// Copilot is GitHub's copilot CLI, in an atrium-owned file in $COPILOT_HOME/hooks, where every *.json is read.
//
// Measured on copilot 1.0.115: under claude's event names it sends claude's payload fields, honours claude's
// PreToolUse and Stop answers, and reads `timeout`. A PreToolUse hook that times out lets the tool run, so the gate
// carries gateTimeout. Notification keeps camelCase fields but sends `notification_type`. Stop is not optional:
// atrium writes this file only for a copilot launch, and without it a copilot card never leaves running.
var Copilot = Target{
	ID:                  "copilot",
	Label:               "copilot",
	Path:                func() (string, error) { return copilotHooksPath(os.Getenv("COPILOT_HOME")) },
	Named:               true,
	PowerShellOnWindows: true,
	Wanted:              copilotWanted(),
}

func copilotWanted() []HookEvent {
	out := make([]HookEvent, 0, len(WantedHooks))
	for _, w := range WantedHooks {
		w.Optional = false
		out = append(out, w)
	}
	return out
}

// CopilotAt is Copilot with its hooks in copilotHome, a runner row's COPILOT_HOME, and copilot's own when "".
func CopilotAt(copilotHome string) Target {
	t := Copilot
	t.Path = func() (string, error) { return copilotHooksPath(copilotHome) }
	return t
}

func copilotHooksPath(copilotHome string) (string, error) {
	if copilotHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		copilotHome = filepath.Join(home, ".copilot")
	}
	return filepath.Join(copilotHome, "hooks", "atrium.json"), nil
}

// Targets are the runners atrium knows how to wire, in the order they read.
var Targets = []Target{Claude, Codex, Copilot, Gemini, Qwen}

// TargetFor finds one by id. An unknown id answers Claude, which is what every
// caller meant before there was more than one.
func TargetFor(id string) Target {
	for _, t := range Targets {
		if t.ID == id {
			return t
		}
	}
	return Claude
}

// CodexHooksPath is where Codex keeps its hooks: $CODEX_HOME when set, else ~/.codex, as Codex resolves it.
func CodexHooksPath() (string, error) {
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return filepath.Join(home, "hooks.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex", "hooks.json"), nil
}

// GeminiSettingsPath is gemini's settings file: under $GEMINI_CLI_HOME when it is set, which is how a second install
// is kept apart, and the home directory otherwise.
func GeminiSettingsPath() (string, error) {
	home := os.Getenv("GEMINI_CLI_HOME")
	if home == "" {
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(home, ".gemini", "settings.json"), nil
}

// QwenSettingsPath is qwen's settings file: $QWEN_HOME is the whole directory, ~/.qwen otherwise.
func QwenSettingsPath() (string, error) {
	if dir := os.Getenv("QWEN_HOME"); dir != "" {
		return filepath.Join(dir, "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".qwen", "settings.json"), nil
}
