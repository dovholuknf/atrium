package claudeconf

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Reading and writing the hook entries in Claude Code's settings.json.
//
// This is the one place atrium edits a file it does not own. Two things make
// that safe and both have to stay: the whole file is decoded into a generic
// map so keys atrium knows nothing about survive the round trip, and the
// previous contents are copied aside before anything is replaced. A malformed
// settings.json breaks every claude session on the machine, which is far worse
// than a hook that never got installed.

// HookEvent is one hook atrium wants registered, and what it buys.
type HookEvent struct {
	// Hook is Claude Code's name for the event, the key in settings.json.
	Hook string `json:"hook"`
	// Event names this to atrium, and is what identifies an entry already in
	// settings.json, so it has to be unique across every subcommand.
	Event string `json:"event"`
	// Sub is the atrium subcommand that reports it. Activity rides `hook`; a
	// session opening or closing rides `session`, which also has to find the
	// runner's process.
	Sub string `json:"-"`
	// Arg is what the subcommand's own --event expects, which is not always
	// the name above.
	Arg string `json:"-"`
	// Why is one line for the board, so the list is readable without the docs.
	Why string `json:"why"`
	// Optional keeps a hook out of "install everything". It is offered, its
	// state is reported, and it is never written unless it was asked for by
	// name. Only the Stop hook is optional, and see the note on it below.
	Optional bool `json:"optional,omitempty"`
	// Warn is what has to be understood before installing an optional hook.
	// Shown by the board next to the switch rather than buried in the docs.
	Warn string `json:"warn,omitempty"`
	// Timeout is the seconds Claude Code should wait for this hook before it
	// kills it, or zero to write none. Claude's own default is 60, which is
	// right for a hook that posts and exits and wrong for one that waits on a
	// human. Only the permission gate sets it.
	Timeout int `json:"timeout,omitempty"`
}

// permissionEvent is the atrium event name of the permission gate.
const permissionEvent = "permission"

// gateTimeout is how long the gate may wait on a human: a day, the same the
// dotfiles script registers. A shorter one silently turns every question older
// than the timeout into Claude Code's own prompt.
const gateTimeout = 86400

// foldedArg is the --event that runs the permission gate, the guard and tool-start as one claude PreToolUse hook.
const foldedArg = "pre-tool-all"

// folds says the target runs claude's PreToolUse protocol, so its gate, guard and tool-start are one hook.
func folds(t Target) bool { return t.ID == Claude.ID || t.ID == "copilot" }

// guardArg is the --event of atrium's guard, which the folded hook runs too.
const guardArg = "pre-tool-use"

// dotfilesGateMarker names the script gate that predates atrium's own.
const dotfilesGateMarker = "atrium-perm-hook"

// dotfilesGateNote is what the board says while the script holds the slot.
const dotfilesGateNote = "the dotfiles gate is registered. installing replaces it with atrium's own"

// WantedHooks are the hooks atrium can register, in the order they read best.
//
// All but one of these only REPORT. They post a fact and exit, nothing
// downstream reads the result, and the worst a broken one can do is leave the
// board out of date.
//
// Stop is the exception, and it is why it is `Optional`. A Stop hook is the
// only one whose output changes what the session does: answering it with a
// block tells the model to keep working. That is exactly what makes it
// valuable, because it is the only way to reach a session sitting idle, and a
// session sitting idle is when you most want to reach it. It is also the only
// way to hang every session on the machine. So it is offered by name, with
// what it does said out loud, and it is never swept in by "install all".
var WantedHooks = []HookEvent{
	{Hook: "SessionStart", Event: "session-start", Sub: "session", Arg: "start",
		Why: "a card appears when a session opens, before it does anything"},
	{Hook: "SessionEnd", Event: "session-end", Sub: "session", Arg: "end",
		Why: "the card goes to finished when the session closes"},
	{Hook: "PreToolUse", Event: "tool-start", Sub: "hook", Arg: "tool-start",
		Why: "which tool a session is running right now"},
	// The permission gate. It IS in "install all", unlike Stop, because it gates
	// only sessions atrium already knows and a room without it never puts a
	// question on the board. The timeout is the point of the row: Claude Code
	// kills a hook at 60 seconds when none is given, and this one waits on a
	// person. Claude's target only, codex is a later question.
	{Hook: "PreToolUse", Event: permissionEvent, Sub: "hook", Arg: "permission",
		Why:     "a tool call waits on the board until you answer it",
		Timeout: gateTimeout,
		Warn: "this one blocks a tool call until a human answers on the board. it only gates " +
			"sessions atrium already knows, and it lets everything through when atrium is not " +
			"reachable."},
	{Hook: "PostToolUse", Event: "tool-end", Sub: "hook", Arg: "tool-end",
		Why: "when that tool finished, so the card stops claiming it"},
	// The same thing to a badge that only says what is running now. A distinct
	// `tool-failed` state would put the tool's problems on a board that
	// answers "what needs me", and a failing tool does not need you until the
	// model gives up and stops, at which point the Stop hook says so.
	//
	// Its own Arg rather than reusing `tool-end`, because a registered command
	// is matched back to a wanted hook by that word and two entries sharing
	// one would each report the other as installed. The CLI maps it onto the
	// same activity event, which is where the "they mean the same thing"
	// decision belongs.
	{Hook: "PostToolUseFailure", Event: "tool-failed", Sub: "hook", Arg: "tool-failed",
		Why: "a tool that failed also stops running, so the card stops claiming it"},
	{Hook: "UserPromptSubmit", Event: "prompt", Sub: "hook", Arg: "prompt",
		Why: "you answered, so the card leaves needs-input"},
	{Hook: "SubagentStart", Event: "subagent-start", Sub: "hook", Arg: "subagent-start",
		Why: "the subagent count going up"},
	{Hook: "SubagentStop", Event: "subagent-end", Sub: "hook", Arg: "subagent-end",
		Why: "and coming back down"},
	// Notification carries twelve kinds of thing and nine of them are board
	// noise. The filtering is in the CLI rather than in a matcher here,
	// because what counts as "wants a human" is a judgement atrium makes and a
	// matcher expression in someone's settings.json is a worse place to keep
	// one than a switch statement with a comment.
	{Hook: "Notification", Event: "waiting", Sub: "hook", Arg: "notification",
		Why: "the session put a question on screen and is waiting on it"},
	// Record the compaction event and show transient activity. There is no
	// PostCompact hook, so clear the badge on the next activity event or timeout.
	// See store.EventCompacted and daemon.ActivityCompacting.
	{Hook: "PreCompact", Event: "compacting", Sub: "session", Arg: "compact",
		Why: "the card records the moment this session forgot something"},
	{Hook: "Stop", Event: "turn-end", Sub: "turn", Arg: "end",
		Why:      "a message reaches a session that is sitting idle, and the card moves to needs-input",
		Optional: true,
		Warn: "this is the only hook that can change what a session does. it answers the end of a " +
			"turn, and answering with a message makes the session keep working on it. that is how an " +
			"idle session is reached at all, and it is also the one hook a bug in could stop a session " +
			"ending. it refuses to block twice in a row and it keeps going whenever atrium is not " +
			"reachable."},
}

// eventFor finds a wanted hook by its atrium event name.
func eventFor(event string) (HookEvent, bool) { return eventForTarget(Claude, event) }

func eventForTarget(t Target, event string) (HookEvent, bool) {
	for _, w := range t.Wanted {
		if w.Event == event {
			return w, true
		}
	}
	return HookEvent{}, false
}

// HookStatus is one wanted hook, and whether it is installed.
type HookStatus struct {
	HookEvent
	// Installed is true when a command for this event is already registered.
	Installed bool `json:"installed"`
	// Found is the command that satisfied it, so a hook installed under a
	// different path or an older script is visible rather than being reported
	// as simply present.
	Found string `json:"found,omitempty"`
	// Stale marks a command that reports this event but is not the binary
	// atrium is running from. Usually the old dotfiles script, or a second
	// checkout.
	Stale bool `json:"stale"`
	// TimeoutShort marks an installed hook registered with a shorter timeout
	// than it needs, or none. Counted in Missing, so the board offers the fix.
	TimeoutShort bool `json:"timeout_short,omitempty"`
	// Other says another gate holds this slot, and what to make of it. Set on
	// the permission row only.
	Other string `json:"other,omitempty"`
	// TwoGates is true when the dotfiles gate AND atrium's own are both
	// registered, which asks the human twice for every call. Nothing here fixes
	// it. It is reported so the board can say so.
	TwoGates bool `json:"two_gates,omitempty"`
	// Want is the command atrium would write.
	Want string `json:"want"`
	// Fold marks a row that is stale only because install folds it into one PreToolUse row. See HookReport.FoldRows.
	Fold bool `json:"fold,omitempty"`
	// Reason says in plain words why the row needs the fix, from the same checks that decide it does.
	Reason string `json:"reason,omitempty"`
}

// HookRow is one command under one hook in the settings file, as found or as the fix would leave it.
type HookRow struct {
	Hook    string `json:"hook"`
	Command string `json:"command"`
	// Out is a found row the fix takes out, and New a wanted row the file does not have yet.
	Out    bool   `json:"out,omitempty"`
	New    bool   `json:"new,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// HookReport is everything the board needs to explain the situation.
type HookReport struct {
	// Path is the settings file this describes, which is the one atrium would
	// write to.
	Path string `json:"path"`
	// Exists is false when there is no settings.json at all, which is normal
	// on a fresh machine and means the write creates it.
	Exists  bool         `json:"exists"`
	Hooks   []HookStatus `json:"hooks"`
	Missing int          `json:"missing"`
	// TwoGates is set when two permission gates are registered. See
	// HookStatus.TwoGates.
	TwoGates bool `json:"two_gates,omitempty"`
	// Unreadable carries a parse error. Nothing is written when this is set,
	// because rewriting a file atrium could not read would lose whatever is
	// in it.
	Unreadable string `json:"unreadable,omitempty"`
	// Runner is which runner's configuration this describes, so a board
	// showing more than one knows which rows belong together.
	Runner string `json:"runner,omitempty"`
	// Trust is what has to happen after the file is written, when writing it
	// is not enough. Codex refuses to run a hook it has not been shown.
	Trust string `json:"trust,omitempty"`
	// Refused is why this runner cannot be wired at all on this machine, and
	// is empty in the ordinary case. Set rather than returned as an error so
	// the board can grey the button out and say the reason on it, instead of
	// offering a write that fails when pressed.
	Refused string `json:"refused,omitempty"`
	// FoldRows are the PreToolUse commands install takes out to write FoldInto in their place, so the board can say
	// exactly what a fix replaces.
	FoldRows []string `json:"fold_rows,omitempty"`
	FoldInto string   `json:"fold_into,omitempty"`
	FoldWhy  string   `json:"fold_why,omitempty"`
	// Rows is every command under a hook atrium wants, as the file has it, and Wants is the same hooks as the fix
	// would leave them.
	Rows  []HookRow `json:"rows,omitempty"`
	Wants []HookRow `json:"wants,omitempty"`
}

// UserSettingsPath is the file atrium reads and writes: the one in the home
// directory.
//
// Not the project file. A hook belongs to the operator, not to a repository,
// and a per-project hook would report only the sessions that happened to be
// started there.
func UserSettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

// The hooks section is walked as generic maps rather than decoded into a
// struct.
//
// A struct round trip drops every key it does not declare, and this file
// belongs to the operator: a `timeout`, a matcher shape atrium has never seen,
// or a key Claude Code adds next month would all be deleted by a write that
// only meant to add one command. Generic maps are more code to read and they
// give the file back the way it arrived.

// hooksSection pulls `hooks` out as the shape it is: hook name to a list of
// matcher entries. A section in any other shape yields nothing, which reads
// as "nothing installed".
func hooksSection(doc map[string]json.RawMessage) map[string][]any {
	out := map[string][]any{}
	rawHooks, ok := doc["hooks"]
	if !ok {
		return out
	}
	var generic map[string]any
	if err := json.Unmarshal(rawHooks, &generic); err != nil {
		return out
	}
	for hook, v := range generic {
		list, ok := v.([]any)
		if !ok {
			continue
		}
		out[hook] = list
	}
	return out
}

// commandsIn reads the command strings out of one matcher entry.
func commandsIn(entry any) []string {
	m, ok := entry.(map[string]any)
	if !ok {
		return nil
	}
	list, ok := m["hooks"].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, h := range list {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		if s, ok := hm["command"].(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// Inspect reports which wanted hooks are already registered.
//
// exe is the absolute path of the atrium binary, which is what makes a
// registered command "ours" rather than someone else's.
func Inspect(exe string) (*HookReport, error) { return InspectTarget(Claude, exe) }

// InspectTarget is Inspect for one runner's configuration. See target.go: the
// file format is shared and only the path and the wanted set differ.
func InspectTarget(t Target, exe string) (*HookReport, error) {
	path, err := t.Path()
	if err != nil {
		return nil, err
	}
	rep := &HookReport{Path: filepath.ToSlash(path), Runner: t.ID, Trust: t.Trust,
		Refused: unwritable(t, exe)}

	raw, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		// No file is a clean slate, not a problem.
	case err != nil:
		return nil, err
	default:
		rep.Exists = true
	}

	var doc map[string]json.RawMessage
	if rep.Exists {
		if err := json.Unmarshal(raw, &doc); err != nil {
			rep.Unreadable = err.Error()
		}
	}
	installed := registeredCommands(doc)
	split := splitPreToolRows(t, doc, exe)

	for _, w := range t.Wanted {
		st := HookStatus{HookEvent: w, Want: hookCommand(t, exe, w)}
		// With both gates registered the row describes atrium's, and the script
		// is what install takes out.
		both := twoGates(t, w, installed)
		for _, cmd := range installed[w.Hook] {
			if !reportsEventFor(t, cmd, w.Event) || (both && isDotfilesGate(cmd)) {
				continue
			}
			st.Installed = true
			st.Found = cmd
			kept := ownBinary(cmd, exe) && saysWhichRunner(t, cmd) && !shellWrongFor(t, doc, w.Hook, cmd)
			st.Fold = kept && split && w.Hook == "PreToolUse" && !hasEventArg(strings.ToLower(cmd), foldedArg)
			st.Stale = !kept || st.Fold
			st.TimeoutShort = w.Timeout > 0 && timeoutOf(doc, w.Hook, cmd) < float64(w.Timeout)
			if isDotfilesGate(cmd) {
				st.Other = dotfilesGateNote
			}
			st.Reason = staleReason(t, doc, w, cmd, exe, st)
			break
		}
		st.TwoGates = both
		rep.TwoGates = rep.TwoGates || both
		if both {
			st.Reason = "two permission gates are registered, so every tool call asks twice. the fix takes out the dotfiles one"
		} else if !st.Installed && !w.Optional {
			st.Reason = "not in the file, so nothing tells the board: " + w.Why
		}
		// An optional hook that is not installed is not missing. It was never
		// promised, and counting it would leave the board permanently offering
		// to fix something that is off on purpose. A stale one still counts:
		// somebody installed it, and it is now pointing at the wrong binary.
		if (!st.Installed && !w.Optional) || st.Stale || st.TimeoutShort || st.TwoGates {
			rep.Missing++
		}
		rep.Hooks = append(rep.Hooks, st)
	}
	if split {
		rep.FoldRows, rep.FoldInto = foldRows(t, doc, exe)
		rep.FoldWhy = foldReason(len(rep.FoldRows))
		for i := range rep.Hooks {
			if rep.Hooks[i].Fold {
				rep.Hooks[i].Reason = rep.FoldWhy
			}
		}
	}
	if rep.Unreadable == "" && rep.Refused == "" {
		rep.Rows, rep.Wants = hookRows(t, doc, exe, rep)
	}
	return rep, nil
}

// staleReason says why one found row needs the fix, from the checks InspectTarget just made, or nothing.
func staleReason(t Target, doc map[string]json.RawMessage, w HookEvent, cmd, exe string, st HookStatus) string {
	switch {
	case isDotfilesGate(cmd):
		return "the dotfiles script holds the gate. the fix writes atrium's own in its place"
	case !ownBinary(cmd, exe):
		return "it runs another program than this room's atrium, " + filepath.ToSlash(exe) + ". usually an old checkout or build"
	case !saysWhichRunner(t, cmd):
		return "it does not say --runner " + t.ID + ", so its cards would report as claude's"
	case shellWrongFor(t, doc, w.Hook, cmd):
		return "it does not say \"shell\": \"" + powershellShell + "\", and claude blocks on it where there is no Git Bash"
	case st.TimeoutShort:
		return fmt.Sprintf("its timeout is %gs, and claude kills it before a human answers. it needs %ds",
			timeoutOf(doc, w.Hook, cmd), w.Timeout)
	}
	return ""
}

// foldSince is the build that first folded the PreToolUse rows (see foldPreToolUse).
const foldSince = "12-04 (67fb4e01a2)"

// foldReason says why the n rows foldPreToolUse takes out read stale.
func foldReason(n int) string {
	return fmt.Sprintf("since %s atrium folds %s, %s and %s into one %s hook, so a tool call starts 1 hook process "+
		"instead of %d. these %d rows are the old layout and still work", foldSince, permissionEvent, guardArg,
		"tool-start", foldedArg, n, n)
}

// hookRows is every command under a hook atrium wants as the file has it, marked when the fix takes it out and why,
// and the same hooks as the fix would leave them, marked when new.
func hookRows(t Target, doc map[string]json.RawMessage, exe string, rep *HookReport) (rows, wants []HookRow) {
	probe := make(map[string]json.RawMessage, len(doc))
	for k, v := range doc {
		probe[k] = v
	}
	if _, err := applyInstall(t, probe, exe, nil); err != nil {
		return nil, nil
	}
	before, after := registeredCommands(doc), registeredCommands(probe)
	why := map[string]string{}
	for _, h := range rep.Hooks {
		if h.Found != "" && h.Reason != "" {
			why[h.Hook+"\x00"+h.Found] = h.Reason
		}
	}
	for _, c := range rep.FoldRows {
		why["PreToolUse\x00"+c] = rep.FoldWhy
	}
	seen := map[string]bool{}
	for _, w := range t.Wanted {
		if seen[w.Hook] {
			continue
		}
		seen[w.Hook] = true
		left := countOf(after[w.Hook])
		for _, c := range before[w.Hook] {
			r := HookRow{Hook: w.Hook, Command: c, Reason: why[w.Hook+"\x00"+c]}
			if left[c] > 0 {
				left[c]--
			} else {
				r.Out = true
			}
			rows = append(rows, r)
		}
		had := countOf(before[w.Hook])
		for _, c := range after[w.Hook] {
			r := HookRow{Hook: w.Hook, Command: c}
			if had[c] > 0 {
				had[c]--
			} else {
				r.New = true
			}
			wants = append(wants, r)
		}
	}
	return rows, wants
}

// installChanges says what an install changed, one sentence each, with the reasons pre gave for the rows it took out.
func installChanges(t Target, pre *HookReport, before, after map[string][]string) []string {
	why := map[string]string{}
	for _, r := range pre.Rows {
		why[r.Hook+"\x00"+r.Command] = r.Reason
	}
	folded := map[string]bool{}
	for _, c := range pre.FoldRows {
		folded[c] = true
	}
	var changes, added []string
	seen := map[string]bool{}
	for _, w := range t.Wanted {
		if seen[w.Hook] {
			continue
		}
		seen[w.Hook] = true
		var out, in []string
		left := countOf(after[w.Hook])
		for _, c := range before[w.Hook] {
			if left[c] > 0 {
				left[c]--
			} else {
				out = append(out, c)
			}
		}
		had := countOf(before[w.Hook])
		for _, c := range after[w.Hook] {
			if had[c] > 0 {
				had[c]--
			} else {
				in = append(in, c)
			}
		}
		var fold []string
		rest := out[:0:0]
		for _, c := range out {
			if folded[c] {
				fold = append(fold, eventOf(c))
			} else {
				rest = append(rest, c)
			}
		}
		if len(fold) > 0 {
			for i, c := range in {
				if c == pre.FoldInto {
					in = append(in[:i:i], in[i+1:]...)
					break
				}
			}
			changes = append(changes, fmt.Sprintf("%d old rows (%s) became 1 row (%s).", len(fold),
				strings.Join(fold, ", "), foldedArg))
		}
		for _, c := range rest {
			r := why[w.Hook+"\x00"+c]
			if r == "" {
				r = "it is not what this build writes"
			}
			changes = append(changes, fmt.Sprintf("Replaced the %s row for %s: %s.", w.Hook, eventOf(c), r))
		}
		if len(rest) == 0 {
			for _, c := range in {
				added = append(added, eventOf(c))
			}
		}
	}
	switch len(added) {
	case 0:
	case 1:
		changes = append(changes, "Added 1 missing row ("+added[0]+").")
	default:
		changes = append(changes, fmt.Sprintf("Added %d missing rows (%s).", len(added), strings.Join(added, ", ")))
	}
	return changes
}

// eventOf is the --event a hook command runs, or the command when it names none.
func eventOf(cmd string) string {
	f := strings.Fields(cmd)
	for i := 0; i+1 < len(f); i++ {
		if f[i] == "--event" || f[i] == "-event" {
			return strings.Trim(f[i+1], `"'`)
		}
	}
	return cmd
}

func countOf(list []string) map[string]int {
	n := map[string]int{}
	for _, c := range list {
		n[c]++
	}
	return n
}

// InstallResult says what an install actually did, so a caller can tell "I
// changed your settings" from "there was nothing to change". Both are success,
// and reporting them the same way is how a no-op comes to read as a write.
type InstallResult struct {
	// Changed is false when every named hook was already correct.
	Changed bool `json:"changed"`
	// Backup is where the previous file was copied, empty when nothing was
	// written or when there was no file to copy.
	Backup string `json:"backup,omitempty"`
	// Changes says in plain words what the write changed, with the same reasons Inspect gives.
	Changes []string `json:"changes,omitempty"`
}

// Install writes every wanted hook. See InstallOnly.
func Install(exe string) (*HookReport, InstallResult, error) {
	return InstallOnly(exe, nil)
}

// InstallOnly writes the named events, or all of them when events is empty.
//
// Already-correct entries are left exactly as they are, including any timeout
// or matcher the operator set. A stale one is replaced, because two commands
// reporting the same event would double every count.
func InstallOnly(exe string, events []string) (*HookReport, InstallResult, error) {
	return InstallOnlyTarget(Claude, exe, events)
}

// InstallOnlyTarget is InstallOnly for one runner's configuration.
func InstallOnlyTarget(t Target, exe string, events []string) (*HookReport, InstallResult, error) {
	var none InstallResult
	// Before the file is touched, because a hook this runner cannot run is
	// worse than one that was never written: it fails inside a session, once
	// per event, where the only report is a line the operator is not reading.
	if why := unwritable(t, exe); why != "" {
		return nil, none, fmt.Errorf("%s", why)
	}
	path, err := t.Path()
	if err != nil {
		return nil, none, err
	}

	raw, readErr := os.ReadFile(path)
	doc := map[string]json.RawMessage{}
	existed := readErr == nil
	if existed {
		if err := json.Unmarshal(raw, &doc); err != nil {
			// Refuse rather than overwrite. Whatever is in there is the
			// operator's, and atrium cannot merge into something it cannot
			// parse.
			return nil, none, fmt.Errorf("%s is not valid json, so nothing was changed: %w", path, err)
		}
	} else if !os.IsNotExist(readErr) {
		return nil, none, readErr
	}

	pre, err := InspectTarget(t, exe)
	if err != nil {
		return nil, none, err
	}
	before := registeredCommands(doc)
	changed, err := applyInstall(t, doc, exe, events)
	if err != nil {
		return nil, none, err
	}
	// Nothing to do is a success with no side effects. Writing anyway would
	// leave a backup of a file that never changed, and running install a few
	// times while working through the list would bury the one backup worth
	// having.
	if changed == 0 {
		rep, err := InspectTarget(t, exe)
		return rep, none, err
	}

	out, err := marshalInOrder(raw, doc)
	if err != nil {
		return nil, none, err
	}
	out = append(out, '\n')

	res := InstallResult{Changed: true, Changes: installChanges(t, pre, before, registeredCommands(doc))}
	if existed {
		backup := path + ".atrium-" + time.Now().Format("20060102-150405") + ".bak"
		if err := os.WriteFile(backup, raw, 0o600); err != nil {
			return nil, none, fmt.Errorf("could not keep a copy of the old settings, so nothing was changed: %w", err)
		}
		res.Backup = filepath.ToSlash(backup)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, none, err
	}
	// Written through a symlink rather than over it. `settings.json` is
	// commonly a link into a dotfiles repo, and replacing the link with a
	// plain file silently detaches the repo: every later edit on either side
	// goes somewhere the other cannot see, and the divergence is only noticed
	// much later. Resolved explicitly rather than relying on the write
	// following the link, since that is platform behavior and this is a
	// promise.
	target := path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		target = real
	}
	if err := os.WriteFile(target, out, 0o600); err != nil {
		return nil, none, err
	}

	rep, err := InspectTarget(t, exe)
	return rep, res, err
}

// applyInstall edits doc in memory the way an install would and counts the edits.
func applyInstall(t Target, doc map[string]json.RawMessage, exe string, events []string) (int, error) {
	wanted := map[string]bool{}
	for _, e := range events {
		wanted[e] = true
	}
	matched, changed := 0, 0
	for _, w := range t.Wanted {
		if len(wanted) > 0 && !wanted[w.Event] {
			continue
		}
		// Install all never writes an optional hook such as Stop: it is written only when named.
		if len(wanted) == 0 && w.Optional {
			continue
		}
		// Both gates registered ask the human twice for every call, so the script goes.
		if twoGates(t, w, registeredCommands(doc)) {
			if err := dropDotfilesGate(doc, w.Hook); err != nil {
				return 0, err
			}
			changed++
		}
		matched++
		did, err := upsert(t, doc, w.Hook, exe, w.Event, w.Timeout)
		if err != nil {
			return 0, err
		}
		if did {
			changed++
		}
	}
	if matched == 0 {
		return 0, fmt.Errorf("no hook matches %v", events)
	}
	folded, err := foldPreToolUse(t, doc, exe)
	if err != nil {
		return 0, err
	}
	if folded {
		changed++
	}
	return changed, nil
}

// foldPreToolUse puts claude's permission gate, tool-start and this binary's guard into one `hook --event
// pre-tool-all`, so a tool call starts one hook process before it instead of three. It folds only when the gate and
// tool-start are both this binary's exact commands under catch-all entries, since a narrower matcher runs on fewer
// calls than the folded hook would. The gate's entry is kept, with its timeout and shell.
func foldPreToolUse(t Target, doc map[string]json.RawMessage, exe string) (bool, error) {
	if !folds(t) {
		return false, nil
	}
	const hook = "PreToolUse"
	gate, start := HookCommandForTarget(t, exe, permissionEvent), HookCommandForTarget(t, exe, "tool-start")
	all := hooksSection(doc)
	var gateHM map[string]any
	started := false
	for _, entry := range all[hook] {
		m, ok := entry.(map[string]any)
		if !ok || !catchAll(m) {
			continue
		}
		list, _ := m["hooks"].([]any)
		for _, h := range list {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			switch s, _ := hm["command"].(string); s {
			case gate:
				gateHM = hm
			case start:
				started = true
			}
		}
	}
	if gateHM == nil || !started {
		return false, nil
	}
	var kept []any
	for _, entry := range all[hook] {
		m, ok := entry.(map[string]any)
		if !ok || !catchAll(m) {
			kept = append(kept, entry)
			continue
		}
		list, _ := m["hooks"].([]any)
		var left []any
		for _, h := range list {
			hm, ok := h.(map[string]any)
			s, _ := hm["command"].(string)
			low := strings.ToLower(s)
			if ok && (s == start || strings.Contains(low, " hook ") && hasEventArg(low, guardArg) && sameBinary(s, exe)) {
				continue
			}
			left = append(left, h)
		}
		if len(left) == 0 {
			continue
		}
		m["hooks"] = left
		kept = append(kept, m)
	}
	gateHM["command"] = HookCommandForTarget(t, exe, foldedArg)
	all[hook] = kept
	return true, store(doc, all)
}

// splitPreToolRows is true when an install would fold this file's gate and tool-start rows into one, so the old split
// rows read stale and the fix replaces them. A second room asks with the machine room's binary (MachineExe), so it
// reads the same rows stale.
func splitPreToolRows(t Target, doc map[string]json.RawMessage, exe string) bool {
	probe := make(map[string]json.RawMessage, len(doc))
	for k, v := range doc {
		probe[k] = v
	}
	folded, err := foldPreToolUse(t, probe, exe)
	return err == nil && folded
}

// foldRows is the PreToolUse commands a fold takes out, and the one command it writes in their place.
func foldRows(t Target, doc map[string]json.RawMessage, exe string) ([]string, string) {
	probe := make(map[string]json.RawMessage, len(doc))
	for k, v := range doc {
		probe[k] = v
	}
	if folded, err := foldPreToolUse(t, probe, exe); err != nil || !folded {
		return nil, ""
	}
	after := map[string]int{}
	for _, c := range registeredCommands(probe)["PreToolUse"] {
		after[c]++
	}
	var out []string
	for _, c := range registeredCommands(doc)["PreToolUse"] {
		if after[c] > 0 {
			after[c]--
			continue
		}
		out = append(out, c)
	}
	return out, HookCommandForTarget(t, exe, foldedArg)
}

// catchAll reports whether a matcher entry runs on every tool.
func catchAll(m map[string]any) bool {
	matcher, _ := m["matcher"].(string)
	return matcher == "" || matcher == "*"
}

// PreviewInstallTarget says what InstallOnlyTarget would change in the runner's file, one line per command added
// ("+ Hook: command") or taken out ("- Hook: command"), and writes nothing.
func PreviewInstallTarget(t Target, exe string, events []string) (path string, lines []string, err error) {
	if why := unwritable(t, exe); why != "" {
		return "", nil, fmt.Errorf("%s", why)
	}
	p, err := t.Path()
	if err != nil {
		return "", nil, err
	}
	path = filepath.ToSlash(p)
	doc := map[string]json.RawMessage{}
	raw, err := os.ReadFile(p)
	if err == nil {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return path, nil, fmt.Errorf("%s is not valid json, so nothing would be changed: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return path, nil, err
	}
	before := registeredCommands(doc)
	changed, err := applyInstall(t, doc, exe, events)
	if err != nil {
		return path, nil, err
	}
	after := registeredCommands(doc)
	hooks := map[string]bool{}
	for h := range before {
		hooks[h] = true
	}
	for h := range after {
		hooks[h] = true
	}
	for _, w := range t.Wanted {
		if !hooks[w.Hook] {
			continue
		}
		delete(hooks, w.Hook)
		for _, c := range before[w.Hook] {
			if !slices.Contains(after[w.Hook], c) {
				lines = append(lines, "- "+w.Hook+": "+c)
			}
		}
		for _, c := range after[w.Hook] {
			if !slices.Contains(before[w.Hook], c) {
				lines = append(lines, "+ "+w.Hook+": "+c)
			}
		}
	}
	if changed > 0 && len(lines) == 0 {
		lines = append(lines, "~ an existing entry's timeout or shell would be corrected in place")
	}
	return path, lines, nil
}

// upsert puts atrium's command under one hook name, replacing a stale one and
// leaving everything else in place.
// changed reports whether anything was actually written, so an install that
// finds everything already correct writes no file and keeps no backup.
//
// timeout is seconds, zero to write none. A new entry gets it, and an entry
// corrected in place has a shorter one raised to it. A longer one is the
// operator's and is left alone.
func upsert(t Target, doc map[string]json.RawMessage, hook, exe, event string, timeout int) (changed bool, err error) {
	all := hooksSection(doc)
	if raw, ok := doc["hooks"]; ok {
		var probe map[string]any
		if err := json.Unmarshal(raw, &probe); err != nil {
			return false, fmt.Errorf("the hooks section is not in the shape claude code uses: %w", err)
		}
	}

	// The target's own shape, not claude's, or codex's file gets claude's line and stops matching it.
	want := HookCommandForTarget(t, exe, event)
	entries := all[hook]

	// Corrected in place, so a matcher or timeout the operator set survives.
	for _, entry := range entries {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		list, _ := m["hooks"].([]any)
		for _, h := range list {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			if s, _ := hm["command"].(string); reportsEventFor(t, s, event) {
				want := want
				if folds(t) && hasEventArg(strings.ToLower(s), foldedArg) {
					want = HookCommandForTarget(t, exe, foldedArg)
				}
				short := timeout > 0 && timeoutIn(hm) < float64(timeout)
				// Already right: a rewrite would keep a backup of a file nothing changed in.
				if (s == want || machineRoomOwns(t, s, exe, event)) && !short && !shellWrong(t, hm) {
					if kind, _ := hm["type"].(string); kind == "command" {
						return false, nil
					}
				}
				hm["command"] = want
				hm["type"] = "command"
				if needsPowerShell(t) {
					hm["shell"] = powershellShell
				}
				if short {
					hm["timeout"] = timeout
				}
				all[hook] = entries
				return true, store(doc, all)
			}
		}
	}

	// Otherwise it joins the first catch-all entry, where the permission hook usually lives.
	for _, entry := range entries {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		matcher, _ := m["matcher"].(string)
		if matcher != "" && matcher != "*" {
			continue
		}
		list, _ := m["hooks"].([]any)
		m["hooks"] = append(list, newCommand(t, want, timeout))
		all[hook] = entries
		return true, store(doc, all)
	}

	all[hook] = append(entries, map[string]any{
		"matcher": "",
		"hooks":   []any{newCommand(t, want, timeout)},
	})
	return true, store(doc, all)
}

// newCommand is one hook entry as written, with a timeout only when one is
// wanted and a shell only where there is no Git Bash.
func newCommand(t Target, command string, timeout int) map[string]any {
	h := map[string]any{"type": "command", "command": command}
	if needsPowerShell(t) {
		h["shell"] = powershellShell
	}
	if timeout > 0 {
		h["timeout"] = timeout
	}
	return h
}

// timeoutIn reads the timeout off one registered command, zero when there is none.
func timeoutIn(hm map[string]any) float64 {
	n, _ := hm["timeout"].(float64)
	return n
}

// timeoutOf finds the timeout registered for one command under one hook name.
// The command string alone does not carry it: it lives in the per-command map.
// The longest wins when a command is registered twice, since that is the one
// that lets a gate live.
func timeoutOf(doc map[string]json.RawMessage, hook, command string) float64 {
	best := 0.0
	for _, entry := range hooksSection(doc)[hook] {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		list, _ := m["hooks"].([]any)
		for _, h := range list {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			if s, _ := hm["command"].(string); s == command && timeoutIn(hm) > best {
				best = timeoutIn(hm)
			}
		}
	}
	return best
}

// isDotfilesGate reports whether a command is the dotfiles script that
// atrium's permission gate replaces.
//
// THE REPLACEMENT DECISION (f-006, the operator 2026-09-30). The script counts as the
// gate installed but stale, the way `atrium-session-hook.ps1` counts for the
// session row, so the board offers the fix and install rewrites it in place.
// It used to stand aside for the script instead.
func isDotfilesGate(command string) bool {
	return strings.Contains(strings.ToLower(command), dotfilesGateMarker)
}

// twoGates reports whether the script AND atrium's own gate are both
// registered for this row, which asks the human twice for every call.
func twoGates(t Target, w HookEvent, installed map[string][]string) bool {
	if t.ID != Claude.ID || w.Event != permissionEvent {
		return false
	}
	script, ours := false, false
	for _, cmd := range installed[w.Hook] {
		switch {
		case isDotfilesGate(cmd):
			script = true
		case reportsEventFor(t, cmd, w.Event):
			ours = true
		}
	}
	return script && ours
}

// dropDotfilesGate takes every script gate command out from under one hook
// name. An entry left with no commands goes too, since an empty matcher entry
// is noise in a file the operator reads.
func dropDotfilesGate(doc map[string]json.RawMessage, hook string) error {
	all := hooksSection(doc)
	var kept []any
	for _, entry := range all[hook] {
		m, ok := entry.(map[string]any)
		if !ok {
			kept = append(kept, entry)
			continue
		}
		list, _ := m["hooks"].([]any)
		var rest []any
		for _, h := range list {
			if hm, ok := h.(map[string]any); ok {
				if s, _ := hm["command"].(string); isDotfilesGate(s) {
					continue
				}
			}
			rest = append(rest, h)
		}
		if len(rest) != len(list) {
			if len(rest) == 0 {
				continue
			}
			m["hooks"] = rest
		}
		kept = append(kept, m)
	}
	all[hook] = kept
	return store(doc, all)
}

func store(doc map[string]json.RawMessage, all map[string][]any) error {
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	doc["hooks"] = b
	return nil
}

// registeredCommands pulls every command string out of the hooks section,
// keyed by hook name. A section it cannot read yields nothing, which reports
// as "not installed" rather than as an error.
func registeredCommands(doc map[string]json.RawMessage) map[string][]string {
	out := map[string][]string{}
	for hook, entries := range hooksSection(doc) {
		for _, e := range entries {
			out[hook] = append(out[hook], commandsIn(e)...)
		}
	}
	return out
}

// reportsEvent decides whether a registered command is atrium reporting this
// event. Matched on what the command says rather than on the path, so the old
// PowerShell script counts as installed and gets replaced instead of being
// added alongside it.
//
// The subcommand is part of the match. `session` takes `--event start`, which
// on its own is too short to be sure about: `hook --event start` would be a
// different thing entirely, and a script called `-Event start` could be
// anyone's.
func reportsEvent(command, event string) bool { return reportsEventFor(Claude, command, event) }

func reportsEventFor(t Target, command, event string) bool {
	low := strings.ToLower(command)
	if !strings.Contains(low, "atrium") {
		return false
	}
	w, ok := eventForTarget(t, event)
	if !ok {
		return hasEventArg(low, event)
	}
	// The script the permission gate replaces takes no --event argument.
	if t.ID == Claude.ID && event == permissionEvent && isDotfilesGate(low) {
		return true
	}
	if folds(t) && (event == permissionEvent || event == "tool-start") && hasEventArg(low, foldedArg) {
		return true
	}
	if w.Sub == "session" {
		// Ours when it runs the session subcommand, or is the script that subcommand replaced.
		named := strings.Contains(low, " session ") ||
			strings.Contains(low, "atrium-session-hook")
		return named && hasEventArg(low, w.Arg)
	}
	if w.Sub == "turn" {
		// `end` is not a unique word: `session --event end` ends the same way.
		return strings.Contains(low, " turn ") && hasEventArg(low, w.Arg)
	}
	// Activity args are unique words, and leaving the subcommand out keeps matching the old activity script.
	return hasEventArg(low, w.Arg)
}

func hasEventArg(low, arg string) bool {
	return strings.Contains(low, "-event "+arg) || strings.Contains(low, "--event "+arg)
}

// saysWhichRunner reports whether an already-registered command names the
// runner it belongs to, for a target that needs it named.
//
// This is drift the path check cannot see. An entry written before atrium had
// a second runner is the right binary and the right subcommand, and it reports
// `claude` whoever ran it, so every codex card comes up wearing claude's colour
// and offering claude's resume for an id claude never issued. Without this it
// reads as wired, is not counted as missing, and the board never offers the one
// button that would fix it.
//
// Deliberately narrow. Anything else about a command that does not match what
// atrium would write today is left alone, because a wrapper somebody put around
// the binary is theirs and rewriting it is not this function's call.
func saysWhichRunner(t Target, command string) bool {
	if !t.Named {
		return true
	}
	return strings.Contains(strings.ToLower(command), "--runner "+strings.ToLower(t.ID))
}

// sameBinary reports whether a command runs the atrium we are running.
func sameBinary(command, exe string) bool {
	return strings.Contains(
		strings.ToLower(filepath.ToSlash(command)),
		strings.ToLower(filepath.ToSlash(exe)))
}

// machineRoomExe is the binary of the room holding the machine's default location file, or empty.
func machineRoomExe() string { return machineRoom.exe() }

// machineRoom holds how machineRoomExe answers, so a test swaps it through swap and never assigns a package value.
var machineRoom = machineRoomSource{fn: func() string { return runningDaemonExe(defaultLocationPath) }}

type machineRoomSource struct {
	mu sync.Mutex
	fn func() string
}

func (m *machineRoomSource) exe() string {
	m.mu.Lock()
	fn := m.fn
	m.mu.Unlock()
	return fn()
}

// swap answers with fn until the returned func puts the old one back.
func (m *machineRoomSource) swap(fn func() string) func() {
	m.mu.Lock()
	was := m.fn
	m.fn = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		m.fn = was
		m.mu.Unlock()
	}
}

// MachineExe is the binary hooks are written for: the machine room's when there is one, so a second room on the
// machine reads and fixes the shared settings.json exactly as the machine room does.
func MachineExe(exe string) string {
	if m := machineRoomExe(); m != "" {
		return m
	}
	return exe
}

// ownBinary is sameBinary that also takes the machine room's binary, because a second room on the machine reads the
// same settings.json and the machine room's hooks are not drift to it.
func ownBinary(command, exe string) bool {
	if sameBinary(command, exe) {
		return true
	}
	m := machineRoomExe()
	return m != "" && sameBinary(command, m)
}

// machineRoomOwns is true when command is exactly what the machine room would write for event, which a second
// room's install leaves alone.
func machineRoomOwns(t Target, command, exe, event string) bool {
	m := machineRoomExe()
	if m == "" || sameBinary(m, exe) {
		return false
	}
	if folds(t) && hasEventArg(strings.ToLower(command), foldedArg) {
		return command == HookCommandForTarget(t, m, foldedArg)
	}
	return command == HookCommandForTarget(t, m, event)
}

// HookCommandFor is the command line for one event. It has to agree exactly
// with what `atrium hook` accepts, so both live off the same shape.
func HookCommandFor(exe, event string) string {
	return HookCommandForTarget(Claude, exe, event)
}

// HookCommandForTarget is HookCommandFor for one runner's event set.
//
// The COMMAND is the same for both runners, because the atrium subcommand
// behind an event does not care who called it: a session starting is a session
// starting. Only which events exist differs.
func HookCommandForTarget(t Target, exe, event string) string {
	w, ok := eventForTarget(t, event)
	if !ok {
		return program(t, exe) + " hook --event " + event + named(t)
	}
	return hookCommand(t, exe, w)
}

func hookCommand(t Target, exe string, w HookEvent) string {
	return program(t, exe) + " " + w.Sub + " --event " + w.Arg + named(t)
}

// named is the runner this hook is reporting for, or nothing when the
// subcommand's own default already says it.
func named(t Target) string {
	if !t.Named {
		return ""
	}
	return " --runner " + t.ID
}

// program is the executable path as this runner will read it.
//
// Claude Code hands the command to a shell, so a path with a space in it has
// to be quoted or the shell splits it. Codex takes the first word as the
// program and does no quote handling there, so the same quotes make it fail.
// See Target.ProgramUnquoted.
func program(t Target, exe string) string {
	if t.ProgramUnquoted {
		return filepath.ToSlash(exe)
	}
	q := quoted(exe)
	// PowerShell reads a leading quoted string as a string, not a program, so
	// the call operator is what makes it run. An unquoted path needs none.
	if q != filepath.ToSlash(exe) && (needsPowerShell(t) || t.PowerShellOnWindows && runtime.GOOS == "windows") {
		return "& " + q
	}
	return q
}

// shellWrong is true when this target needs `"shell": "powershell"` and the
// registered entry does not say it. Such an entry is stale: Claude Code would
// block on it where there is no Git Bash.
func shellWrong(t Target, hm map[string]any) bool {
	if !needsPowerShell(t) {
		return false
	}
	s, _ := hm["shell"].(string)
	return s != powershellShell
}

// shellWrongFor looks up one registered command under a hook name and applies
// shellWrong to it.
func shellWrongFor(t Target, doc map[string]json.RawMessage, hook, command string) bool {
	for _, entry := range hooksSection(doc)[hook] {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		list, _ := m["hooks"].([]any)
		for _, h := range list {
			if hm, ok := h.(map[string]any); ok {
				if s, _ := hm["command"].(string); s == command {
					return shellWrong(t, hm)
				}
			}
		}
	}
	return false
}

// quoted is the executable's path, quoted when it needs to be. A path with a
// space in it is one argument, and every configuration file this writes into
// is read by a shell that would otherwise split it.
func quoted(exe string) string {
	p := filepath.ToSlash(exe)
	if strings.ContainsAny(p, " \t") {
		return `"` + p + `"`
	}
	return p
}

// unwritable says why a runner cannot be given this binary's path, or is
// empty when it can.
//
// The one case is a runner that will not take quotes around the program and a
// path with a space in it. There is no third spelling: unquoted, the runner
// splits the path and runs the first half; quoted, it looks for a program
// whose name begins with a quote. Refusing says so once, where a write would
// leave every hook failing silently inside a session nobody is watching.
func unwritable(t Target, exe string) string {
	if !t.ProgramUnquoted || !strings.ContainsAny(exe, " \t") {
		return ""
	}
	return fmt.Sprintf("%s runs the first word of a hook command as the program and will not "+
		"take quotes around it, so it cannot be pointed at %q, which has a space in it. "+
		"put atrium somewhere without one, or set %s to a path that has none.",
		t.Label, filepath.ToSlash(exe), HookExeEnv)
}
