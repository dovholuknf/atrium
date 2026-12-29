package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/oslog"
	"github.com/dovholuknf/atrium/internal/daemon/home"
	"github.com/dovholuknf/atrium/internal/daemon/roomconf"
	"log"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/address"
	"github.com/dovholuknf/atrium/internal/base/cardproc"
	"github.com/dovholuknf/atrium/internal/base/cardroot"
	"github.com/dovholuknf/atrium/internal/base/claudeconf"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/base/scratch"
	"github.com/dovholuknf/atrium/internal/base/userenv"
	"github.com/dovholuknf/atrium/internal/daemon/launch"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/runnersetup"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// TerminalTemplate wraps a command so it opens in a real terminal window.
// {cwd}, {title} and {cmd} are substituted. Configurable because which
// terminal you want is a preference, not a property of atrium.
//
// Windows Terminal is tried first and falls back to cmd, so this works on a
// bare machine too.
var TerminalTemplate = defaultTerminal()

func defaultTerminal() []string {
	if runtime.GOOS != "windows" {
		return []string{"x-terminal-emulator", "-e", "{cmd}"}
	}
	if _, err := exec.LookPath("wt.exe"); err == nil {
		return []string{"wt.exe", "-w", "atrium", "new-tab", "--title", "{title}", "-d", "{cwd}", "{cmd}"}
	}
	return ownConsole
}

// ownConsole is the runner alone, started in a new console with cmd.Dir as its cwd. The template it replaces,
// `cmd.exe /c start {title} ... cmd.exe /k {cmd}`, parsed the title and the prompt as cmd syntax, twice.
var ownConsole = []string{"{cmd}"}

// windowTemplate is tmpl, or ownConsole when wt.exe would read card text as its own syntax: `;` splits
// wt commands and a `"` does not survive its rejoin of the command line.
func windowTemplate(tmpl []string, cwd, title, cmd string, args []string) []string {
	text := strings.Join(append([]string{cwd, title, cmd}, args...), "")
	if tmpl[0] == "wt.exe" && strings.ContainsAny(text, `;"`) {
		return ownConsole
	}
	return tmpl
}

// expandTemplate builds the argv for the terminal wrapper.
//
// {cmd} expands to the runner's command and each of its arguments as separate
// argv entries. Substituting a single joined string there instead makes the
// terminal look for one executable literally named "cmd.exe /c echo hi", which
// fails with "the system cannot find the file specified".
func expandTemplate(tmpl []string, cwd, title, cmd string, args []string) []string {
	out := make([]string, 0, len(tmpl)+len(args))
	for _, part := range tmpl {
		if part == "{cmd}" {
			out = append(out, cmd)
			out = append(out, args...)
			continue
		}
		part = strings.ReplaceAll(part, "{cwd}", cwd)
		part = strings.ReplaceAll(part, "{title}", title)
		// A template may still embed {cmd} inside a larger string, as a shell
		// wrapper would. That case does want the joined form.
		part = strings.ReplaceAll(part, "{cmd}", shellJoin(append([]string{cmd}, args...)))
		out = append(out, part)
	}
	return out
}

// runnerArgs builds the argument list for one launch, and separately the
// command line worth writing into the audit log.
//
// The two are not the same thing on purpose. A seed prompt is routinely longer
// than everything else on the line put together, and a card raised from a
// support case carries somebody else's words, which docs/runtime/intake-design.md says
// to keep out of atrium's own storage wherever it can be. What the log needs
// to answer is "what was started here", and the prompt is on the card already.
//
// Resuming and prompting are refused together rather than combined. The
// conversation being picked back up already has its instruction, and what a
// runner does with a resume flag and a bare prompt argument at the same time
// is per-runner and mostly undefined. Saying something to a resumed session is
// what the message channel is for.
//
// Every argument stays its own argv element and the prompt is never joined
// into a command string. expandTemplate carries the same rule for the same
// reason: a joined prompt with a quote in it becomes a shell's problem rather
// than the runner's.
func runnerArgs(h *store.Harness, resume, rawPrompt, rawModel string) (args []string, logged string, err error) {
	return runnerArgsWith(h, resume, rawPrompt, launchOptions{Model: rawModel})
}

// launchOptions is what a launch passes to the runner beyond its prompt: the
// two convenience fields each harness row maps, and extra argv used as given.
// See docs/runtime/launch-options-design.md.
type launchOptions struct {
	Model, Effort string
	Args          []string
	// Autocompact is the compaction window in k tokens, as text, for a harness row that
	// declares AutocompactArgs. Empty passes nothing. Computed by autocompactK.
	Autocompact string
	// GitDir is a worktree's git common dir outside its cwd, which a codex launch adds as a writable root.
	GitDir string
	// ControlMCP is the atrium binary a codex launch runs as its atrium-control MCP server, "" for none.
	ControlMCP string
	// Statusline is the atrium binary a codex launch runs as its statusline provider, "" for none.
	Statusline string
	// HookTrust says atrium's hooks are in a codex launch's CODEX_HOME, so codex is told to run them unreviewed.
	HookTrust bool
	// CursorPlugin is the folder of the plugin that gives a cursor launch atrium-control, "" for none.
	CursorPlugin string
	// CursorForce says a cursor launch goes through atrium's gate, so cursor's own prompt is turned off.
	CursorForce bool
}

// runnerArgsWith is runnerArgs with the effort and the extra argv as well.
func runnerArgsWith(h *store.Harness, resume, rawPrompt string, o launchOptions) (args []string, logged string, err error) {
	rawModel := o.Model
	args = h.Args
	if resume != "" {
		if err := optionLike("conversation id", resume); err != nil {
			return nil, "", err
		}
		if len(h.ResumeArgs) == 0 {
			return nil, "", fmt.Errorf("%s has no resume arguments configured", h.Label)
		}
		// THE ID HAS TO GO SOMEWHERE.
		//
		// Resume arguments with no `{resume}` in them run, and resume the
		// wrong conversation. `codex resume --last` is the one found in the
		// wild: it takes the most recent codex session on the machine, which
		// on a board with several cards is somebody else's, and the card whose
		// id was discarded shows a conversation it has nothing to do with.
		//
		// Refused rather than corrected. Which spelling a runner wants is the
		// operator's to write, and a launcher that guessed would be inventing
		// a command line for a program it knows nothing about.
		var carries bool
		for _, a := range h.ResumeArgs {
			if strings.Contains(a, "{resume}") {
				carries = true
			}
		}
		if !carries {
			return nil, "", fmt.Errorf("%s's resume arguments never use the card's id: open the runners page and put "+
				"{resume} where the id goes. %s would pick up whichever conversation that runner saw last",
				h.Label, shellJoin(h.ResumeArgs))
		}
		args = make([]string, 0, len(h.ResumeArgs))
		for _, a := range h.ResumeArgs {
			args = append(args, strings.ReplaceAll(a, "{resume}", resume))
		}
	}
	// THE MODEL GOES ON BEFORE THE PROMPT AND AFTER EVERYTHING ELSE.
	//
	// Before the prompt because a prompt is a bare positional argument for
	// both runners that take one, and a flag after it would be read as part of
	// the instruction rather than as a flag. After the resume arguments
	// because those REPLACE the base arguments: a resumed session keeps the
	// model it was started on, which is the whole point of the card holding
	// it.
	//
	// Effort goes on the same way, after the model. The extra argv goes last
	// before the prompt, so it can override an earlier flag on a runner that
	// takes the last one.
	if args, err = withMapped(h, args, "model", "name", h.ModelArgs, h.ModelEnv, rawModel); err != nil {
		return nil, "", err
	}
	if args, err = withMapped(h, args, "effort", "level", h.EffortArgs, h.EffortEnv, o.Effort); err != nil {
		return nil, "", err
	}
	// Autocompact is skipped, not refused, on a row that has no way to take it: nobody
	// asked for it, atrium adds it where it can.
	if len(h.AutocompactArgs) > 0 {
		if args, err = withMapped(h, args, "autocompact", "size", h.AutocompactArgs, "", o.Autocompact); err != nil {
			return nil, "", err
		}
	}
	if o.GitDir != "" && isCodex(h) {
		if !namesSandbox(args) && !namesSandbox(o.Args) {
			// codex's default sandbox refuses --add-dir and exits at once.
			args = append(append([]string{}, args...), "--sandbox", "workspace-write")
		}
		args = append(append([]string{}, args...), "--add-dir", o.GitDir)
	}
	if o.ControlMCP != "" && isCodex(h) {
		args = withCodexControlMCP(args, o.Args, o.ControlMCP)
	}
	if o.Statusline != "" && isCodex(h) {
		args = withCodexStatusline(args, o.Args, o.Statusline)
	}
	if o.HookTrust && isCodex(h) {
		args = withCodexHookTrust(args, o.Args)
	}
	if isCursor(h) {
		args = withCursorLaunch(args, o.Args, o.CursorPlugin, o.CursorForce)
	}
	if len(o.Args) > 0 {
		args = append(append([]string{}, args...), o.Args...)
	}

	logged = shellJoin(append([]string{h.Cmd}, args...))

	prompt := strings.TrimSpace(rawPrompt)
	if prompt == "" {
		return args, logged, nil
	}
	if resume != "" {
		return nil, "", errors.New("a resumed conversation already has its instruction. " +
			"start it, then say something to it from the card")
	}
	if typesOpeningPrompt(h) {
		return args, logged, nil
	}
	if len(h.PromptArgs) == 0 {
		return nil, "", fmt.Errorf("%s has no way to take an opening prompt. "+
			"set prompt arguments on the runner, using {prompt} where the text goes", h.Label)
	}
	if err := optionLike("opening prompt", prompt); err != nil {
		return nil, "", err
	}
	next := make([]string, 0, len(args)+len(h.PromptArgs))
	next = append(next, args...)
	for _, a := range h.PromptArgs {
		next = append(next, strings.ReplaceAll(a, "{prompt}", prompt))
	}
	return next, logged, nil
}

// optionLike refuses card text that would reach argv starting with "-". Refused for every runner, since which of them
// would parse it as an option of its own is not something atrium can know.
func optionLike(what, value string) error {
	if strings.HasPrefix(strings.TrimSpace(value), "-") {
		return fmt.Errorf("the %s starts with -, so the runner could read it as an option of its own. "+
			"start it with something else", what)
	}
	return nil
}

func namesSandbox(args []string) bool {
	for _, a := range args {
		if a == "-s" || a == "--sandbox" || strings.HasPrefix(a, "--sandbox=") || a == "--dangerously-bypass-approvals-and-sandbox" {
			return true
		}
	}
	return false
}

// outsideGitDir is the git common dir of the worktree at cwd, which lies outside it, else "".
func outsideGitDir(cwd string) string {
	out, err := gitIn(cwd, gitexec.RevParseGitDirs{Absolute: true, GitDir: true, Common: true})
	if err != nil {
		return ""
	}
	dirs := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	if len(dirs) != 2 || filepath.Clean(dirs[0]) == filepath.Clean(dirs[1]) {
		return ""
	}
	return filepath.Clean(filepath.FromSlash(dirs[1]))
}

// claudeTakesMany are Claude Code's options that take every argument after them up to the next option. Written
// `--x=<value>` they take only that one.
var claudeTakesMany = map[string]bool{
	"--add-dir": true, "--allowedtools": true, "--allowed-tools": true, "--betas": true, "--disallowedtools": true,
	"--disallowed-tools": true, "--file": true, "--mcp-config": true, "--tools": true,
}

// claudeTakesMaybe are its options with an optional value, which take the argument right after them.
var claudeTakesMaybe = map[string]bool{
	"--cloud": true, "-d": true, "--debug": true, "--from-pr": true, "--prompt-suggestions": true,
	"--remote-control": true, "-r": true, "--resume": true, "--teleport": true, "-w": true, "--worktree": true,
}

// promptTakenBy is the option of a claude argv that would read its last argument, the opening prompt, as a value
// of its own, or "" when the prompt stays the prompt.
func promptTakenBy(args []string) string {
	for i := len(args) - 2; i >= 0; i-- {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		if a == "--" || strings.Contains(a, "=") {
			return ""
		}
		name := strings.ToLower(a)
		if claudeTakesMany[name] || (claudeTakesMaybe[name] && i == len(args)-2) {
			return a
		}
		return ""
	}
	return ""
}

// withMapped appends one convenience field (model or effort) in the shape the
// harness row declares, or refuses when the row has no shape for it. The
// placeholder is the field's own name in braces.
//
// A row that maps the field by env var only adds no argv here: launchOptionEnv sets
// the variable. Either mapping counts as the runner being able to take it.
func withMapped(h *store.Harness, args []string, field, noun string, tmpl []string, envName, raw string) ([]string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return args, nil
	}
	if err := optionLike(field, value); err != nil {
		return nil, err
	}
	if len(tmpl) == 0 {
		if strings.TrimSpace(envName) != "" {
			return args, nil
		}
		// REFUSED, NOT IGNORED. Starting on the default after being asked
		// for something else is invisible until the output or the bill is
		// wrong, and by then nobody remembers which session was which.
		return nil, fmt.Errorf("%s has no way to be given a%s %s. "+
			"set %s arguments on the runner, using {%s} where the %s goes, or a %s env var",
			h.Label, article(field), field, field, field, noun, field)
	}
	// The same refusal `{resume}` gets, for the same reason: arguments that
	// never mention the value run, and run with the wrong one.
	ph := "{" + field + "}"
	var carries bool
	for _, a := range tmpl {
		if strings.Contains(a, ph) {
			carries = true
		}
	}
	if !carries {
		return nil, fmt.Errorf("%s takes a%s %s as %s, which never uses the %s "+
			"asked for, so it would start on whatever that spells. put %s where "+
			"the %s goes", h.Label, article(field), field, shellJoin(tmpl), noun, ph, noun)
	}
	next := make([]string, 0, len(args)+len(tmpl))
	next = append(next, args...)
	for _, a := range tmpl {
		next = append(next, strings.ReplaceAll(a, ph, value))
	}
	return next, nil
}

func article(word string) string {
	if strings.ContainsRune("aeiou", rune(word[0])) {
		return "n"
	}
	return ""
}

// launchOptionEnv is the environment one launch adds over the harness's own: the
// extra env as given, then the model and effort vars the row maps. See the env
// order in docs/runtime/launch-options-design.md.
//
// Three collisions are refused rather than settled by order, because each
// would run the session on a value nobody can see was chosen. An `ATRIUM_` key
// would lose to atrium's own block, and those are how the session is known. A
// key the row maps for a field that was also asked for is two values for one
// variable. And a row that maps model and effort to one variable cannot carry
// both.
func launchOptionEnv(h *store.Harness, extra map[string]string, model, effort string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range extra {
		k = strings.TrimSpace(k)
		if k == "" || strings.Contains(k, "=") {
			return nil, fmt.Errorf("%q is not an environment variable name", k)
		}
		if strings.HasPrefix(strings.ToUpper(k), "ATRIUM_") {
			return nil, fmt.Errorf("%s is atrium's own, and a launch cannot set it. "+
				"atrium sets the ATRIUM_ variables that say which session this is", k)
		}
		out[k] = v
	}
	model, effort = strings.TrimSpace(model), strings.TrimSpace(effort)
	modelEnv, effortEnv := strings.TrimSpace(h.ModelEnv), strings.TrimSpace(h.EffortEnv)
	if model != "" && effort != "" && modelEnv != "" && strings.EqualFold(modelEnv, effortEnv) {
		return nil, fmt.Errorf("%s takes both model and effort in %s, so it cannot be given "+
			"both. name one of them, or give the runner two variables", h.Label, modelEnv)
	}
	for _, m := range []struct{ name, field, value string }{
		{modelEnv, "model", model}, {effortEnv, "effort", effort},
	} {
		if m.name == "" || m.value == "" {
			continue
		}
		for k := range out {
			if strings.EqualFold(k, m.name) {
				return nil, fmt.Errorf("%s was given in env and is also where %s takes its %s. "+
					"name the %s or set %s, not both", k, h.Label, m.field, m.field, k)
			}
		}
		out[m.name] = m.value
	}
	return out, nil
}

// Launch starts a runner and returns the card it created.
// resumeIsFree refuses to start a second runner on a conversation that one
// atrium already owns.
//
// Two processes resuming the same session id both append to one transcript.
// That file is append only, so nothing is shredded byte by byte; what happens
// is worse to diagnose. Each process resumed with its own snapshot of the
// history and writes turns that do not account for the other's, so the file
// becomes two conversations braided together, and the next resume replays the
// braid as one confused thread. Nothing reports an error at any point.
//
// Claude Code guards its own backgrounded sessions and does NOT guard this
// case: two foreground resumes of the same id both open, silently. So the
// guard has to be here.
//
// Only against runners atrium owns, which is the honest limit. A session
// started in a terminal atrium never saw is not in `sup`, and pretending
// otherwise would be a check that passes for the wrong reason.
//
// A fresh start is always allowed. Two runners in one directory with no shared
// conversation is a real thing to want: they write to the same files, which is
// the operator's business, and they write to different transcripts.
func (d *Daemon) resumeIsFree(resume string) error {
	resume = strings.TrimSpace(resume)
	if resume == "" {
		return nil
	}
	tasks, err := d.st.List()
	if err != nil {
		// The store is the thing that is broken, and it says so elsewhere. A
		// launch is not the place to also report it.
		return nil
	}
	for _, t := range tasks {
		if t.ResumeID != resume || d.sup.Get(t.ID) == nil {
			continue
		}
		return &ResumeBusy{
			HolderID:    t.ID,
			HolderTitle: t.DisplayTitle(),
			Worktree:    t.Worktree,
			Resume:      resume,
		}
	}
	return nil
}

// ResumeBusy is the refusal above, as something a client can act on.
//
// It used to be a `fmt.Errorf` whose text named both ways out and offered
// neither: "braid its transcript into a thread neither of them wrote. attach to
// that one, or start a fresh session here instead", under a single `ok` button.
// Three figures of speech in nine words, and the only actionable sentence in
// the dialog was the tail of the hardest one. The operator then had to work out
// which remedy he wanted and go and perform it somewhere else.
//
// Both remedies are things the daemon already knows how to do, and it knows
// WHICH card is holding the conversation because it just found it. So it says
// so in fields rather than in prose, and the board draws two buttons.
//
// The message stays readable on its own, because a CLI caller and an old board
// both only get `Error()`.
type ResumeBusy struct {
	// HolderID is the card already running this conversation. The board
	// attaches to it directly rather than asking the operator to find it.
	HolderID string `json:"holder_id"`
	// HolderTitle is what that card is called. A display title, so two cards
	// can plausibly wear it, which is why the directory is here too.
	HolderTitle string `json:"holder_title"`
	// Worktree tells them apart when the title does not.
	Worktree string `json:"worktree"`
	// Resume is the conversation id. The operator cannot see it anywhere else
	// and it is the thing they would search for.
	Resume string `json:"resume"`
}

// Error says what happened and what it means, and leaves what to press to the
// buttons. No metaphor: a modal that appears when somebody is blocked is a
// different audience from a comment explaining why the guard exists.
func (e *ResumeBusy) Error() string {
	where := e.HolderTitle
	if e.Worktree != "" {
		where = fmt.Sprintf("%s (%s)", e.HolderTitle, e.Worktree)
	}
	return fmt.Sprintf(
		"%s already has this conversation open. two sessions writing to one "+
			"conversation interleave their turns, and the saved history ends up "+
			"matching neither.", where)
}

// ResumeConflict is what the API sends when it recognises this refusal.
//
// A method rather than a type the API imports, because `internal/daemon`
// already imports `internal/api` and the reverse would be a cycle. The API
// tests for the METHOD, so the daemon can grow a second actionable refusal
// without the API learning its name.
func (e *ResumeBusy) ResumeConflict() map[string]any {
	return map[string]any{
		"kind":         "resume-busy",
		"holder_id":    e.HolderID,
		"holder_title": e.HolderTitle,
		"worktree":     e.Worktree,
		"resume":       e.Resume,
	}
}

// What to do about a card that is already in this directory.
type runningVerdict int

const (
	// startAnyway is the board's behaviour and the default. Two sessions in
	// one repo is something an operator does deliberately.
	startAnyway runningVerdict = iota
	// handBack returns the card that is there and starts nothing.
	handBack
	// startOnto continues that card rather than making a second one.
	startOnto
)

// handOverTo decides, given what the caller asked for and whether a runner is
// live on the card that is already here.
//
// A LIVE RUNNER OVERRIDES `adopt`. Adopting means continuing the work filed
// here, and a second process on one card is not that: both write to the same
// directory and the card ends up describing whichever spoke last. So `adopt`
// with something running degrades to `skip` rather than to `start anyway`,
// which is the direction that cannot surprise anybody.
func handOverTo(ifRunning string, live bool) runningVerdict {
	switch ifRunning {
	case "skip":
		return handBack
	case "adopt":
		if live {
			return handBack
		}
		return startOnto
	}
	return startAnyway
}

// WHAT A LAUNCH ONTO AN EXISTING CARD DOES TO ITS STATUS.
//
// The thing being eliminated is a card whose status disagrees with whether a
// process exists. A daemon restart kills every supervised runner and files its
// card dead, which is correct. The cards are then started again ONTO, with
// `task_id`, and the pid on the card was updated while the status was not. So
// the board drew a dead card, the sweep archived it off the board, and the
// process behind it went on posting activity and raising permission requests
// against a card atrium was drawing as finished.
//
// Some of those cards recovered because their SessionStart hook fired and
// moved them, and some did not, which makes the behaviour "it depends on
// whether a hook fired". That is not a rule. This is:
//
//   - dead:    atrium's own conclusion that there is no process. A launch is
//     proof to the contrary, so the card comes back.
//   - done:    somebody said the work was finished, and starting a runner onto
//     it is picking it back up. It has to come back: `done` is never
//     swept and `turnResumed` only revives a card from a waiting
//     state, so a live runner left under a done card works forever in
//     the finished column with nothing able to move it.
//   - backlog: an offered item nobody had started. Starting it is what the
//     inbox is for, so it comes back.
//   - paused: REFUSED. See ontoRefusal.
//
// It lands in `needs-input` with `started` rather than in `running`, which is
// where session.go puts a session that has only just come up, and for the same
// reason: the process exists and has not done anything yet. Both paths landing
// in the same column is the whole point, since the complaint was that they did
// not.
func statusAfterLaunchOnto(status string) (string, bool) {
	switch status {
	case store.StatusDead, store.StatusDone, store.StatusBacklog:
		return store.StatusNeedsInput, true
	}
	// Already in a column that means a process exists. Nothing to correct, and
	// a session that started and got to work during the settle window must not
	// be dragged back to `needs-input` to announce work it has begun.
	return "", false
}

// ontoRefusal is when a runner may NOT be started onto an existing card.
//
// A SHELVED CARD IS A STANDING NO, and the permission chain in daemon.go is
// where that is spent: every request from a paused card is refused unanswered,
// so a runner started onto one asks, gets a refusal it did not earn, and
// freezes behind a card nobody is looking at. The other way out is worse. A
// launch that quietly moved the card out of paused would overturn the
// operator putting the work down, which is a decision, not a stale value, and
// it is the one status here that somebody chose by hand.
//
// So neither, and the launch is refused with the way through named. Unshelving
// still works: the board moves the card out of paused and THEN asks for the
// runner (see api.patchTask), so by the time this is asked the card is no
// longer paused. This refuses the other callers, which are the adopt path and
// anything posting `task_id` at /v1/launch.
//
// A live runner is refused for the reason `handOverTo` already refuses it: two
// processes on one card write to one directory and the card ends up describing
// whichever spoke last.
func ontoRefusal(t *store.Task, live bool) error {
	if live {
		return fmt.Errorf("%s already has a runner on it. two processes on one card write "+
			"to one directory and the card describes whichever spoke last. attach to that "+
			"one, or terminate it and start again", t.DisplayTitle())
	}
	if t.Status == store.StatusPaused {
		return fmt.Errorf("%s is paused, and a paused card is a standing no: every "+
			"permission request from it is refused unanswered, so a runner started onto it "+
			"freezes behind a card nobody is looking at. resume it, which starts the same "+
			"conversation again", t.DisplayTitle())
	}
	return nil
}

// quitThereFirst refuses to run a conversation here while a terminal atrium does not hold still has it.
func quitThereFirst(t *store.Task) error {
	return fmt.Errorf("%s still runs in a terminal outside atrium. quit it there first, then resume it here",
		t.DisplayTitle())
}

// runnerIsLive answers whether there is a process behind this card right now.
//
// The supervisor first, because it is not a guess: it holds an entry only
// while the process atrium started is running, and drops it in `awaitExit`.
//
// The pid only for a card that is in a column claiming to run, which is the
// same set the reaper vets. A pid is never an identity: the operating system
// recycles them, so the pid on a card that has been dead for an hour can be
// true about somebody else's process entirely, and believing it there would
// refuse the relaunch this whole change exists to make work.
func (d *Daemon) runnerIsLive(t *store.Task) bool {
	if d.sup.Get(t.ID) != nil {
		return true
	}
	switch t.Status {
	case store.StatusRunning, store.StatusNeedsInput, store.StatusNeedsPermission:
		return t.PID > 0 && processAlive(t.PID)
	}
	return false
}

// startedOnto moves a card that now has a process on it, once the process has
// proved it is going to stay.
//
// The card is read again rather than trusted from before the spawn, because
// the runner's own SessionStart hook may have landed during the settle window
// and moved it already. Re-reading makes the two paths agree instead of race.
func (d *Daemon) startedOnto(taskID string) {
	t, err := d.st.Get(taskID)
	if err != nil {
		log.Printf("[atrium] status after starting onto %s: %v", taskID, err)
		return
	}
	want, move := statusAfterLaunchOnto(t.Status)
	if !move {
		return
	}
	if err := d.st.SetStatusBecause(taskID, want, store.WaitingStarted); err != nil {
		log.Printf("[atrium] status after starting onto %s: %v", taskID, err)
		return
	}
	log.Printf("[atrium] %s was %s and now has a runner on it", t.DisplayTitle(), t.Status)
}

// Launch starts a runner, holding the card's and the resume's launch lock across
// the whole call so its check-then-spawn region is atomic against another
// caller. See keyedmutex.go: without this two launches onto one card, or two
// resumes of one conversation, both pass the liveness guard before either
// registers and both spawn.
//
// RestartRunner holds the same lock itself and calls launchLocked, so a restart
// and a launch onto the same card serialize rather than braid.
func (d *Daemon) Launch(req shared.LaunchRequest) (*store.Task, error) {
	// The store keys cards by their bare id. The aggregate board addresses a card
	// as `room~id`, and the hub proxy rewrites that in the request PATH on the way
	// here, but a task id carried in the request BODY is off that path, so a
	// resume-onto can still arrive tagged and miss with `sql: no rows`. Strip the
	// routing prefix here, once, so the lock key and the lookup both see the bare
	// id. A card id is a ULID and carries no `~` of its own, so the first `~` is
	// the tag join. This is a safety net under the board's own untagging.
	if i := strings.IndexByte(req.TaskID, '~'); i > 0 {
		req.TaskID = req.TaskID[i+1:]
	}
	if req.TaskID == "" && req.IfRunning == "" && req.MovedFrom == "" && req.Resume != "" {
		// Adopting a session its own hooks already filed starts onto that card.
		if t := d.conversationCard(req.Resume); t != nil && t.LaunchCmd == nil && !small.IsParked(t) {
			if d.runnerIsLive(t) {
				return nil, quitThereFirst(t)
			}
			req.TaskID = t.ID
		}
	}
	if err := d.launchDiskFull(req); err != nil {
		return nil, err
	}
	if lt := strings.TrimSpace(req.Lifetime); lt != "" && lt != store.LifetimeWork {
		return nil, fmt.Errorf("lifetime %q is not one atrium knows. the only one is %q", lt, store.LifetimeWork)
	}
	// THE ATTACHMENT, as the tag the rest reads. A request that names an id and already carries the tag is left alone.
	if w := strings.TrimSpace(req.WorkItem); w != "" {
		if !workIDRe.MatchString(w) {
			return nil, fmt.Errorf("item %q is not a backlog id: lower case letters, digits, dot, dash and underscore, like f-new-thing", w)
		}
		if workOfTags(req.Tags) == "" {
			req.Tags = append(append([]string{}, req.Tags...), WorkTagPrefix+w)
		}
	}
	// ISOLATED IS ITEM: the same switch, under the name that says what it does.
	if req.Isolated {
		req.Item = true
	}
	// AN ITEM CARRIES ITS TAG, wherever the request came from: the tag is what the rest reads. See item.go.
	if req.Item && !small.HasTag(req.Tags, ItemTag) {
		req.Tags = append(append([]string{}, req.Tags...), ItemTag)
	}
	// AN OWNER THAT CANNOT BE is refused here, before a card or a worktree exists. See item_hub.go.
	if err := checkItemLaunch(req); err != nil {
		return nil, err
	}
	keys := small.LaunchKeys(req.TaskID, req.Resume)
	if req.MovedFrom != "" {
		keys = append(keys, "move:"+req.MovedFrom)
	}
	// A KEYED LAUNCH WAITS FOR ITS OWN EARLIER ATTEMPT, so a retry that arrives while the first is still starting
	// finds the card filed under the key and does not race it.
	lk := strings.TrimSpace(req.LaunchKey)
	if req.TaskID != "" {
		lk = ""
	}
	if lk != "" {
		keys = append(keys, "launchkey:"+lk)
	}
	unlock := d.launching.Lock(keys...)
	defer unlock()
	// A REPEAT FOR ONE MOVE returns the card the first made.
	if req.MovedFrom != "" {
		if t, err := d.st.GetByMovedFrom(req.MovedFrom); err == nil {
			return t, nil
		}
	}
	if t := d.repeatLaunch(req.TaskID); t != nil {
		return t, nil
	}
	if lk != "" {
		if t, err := d.st.GetByLaunchKey(lk); err == nil {
			log.Printf("[atrium] %s: a launch arrived again under its key, answered with the same card", t.DisplayTitle())
			t.LaunchReplay = true
			return t, nil
		}
	}
	req.LaunchKey = lk
	t, err := d.launchLocked(req)
	if err == nil && req.TaskID != "" {
		d.startedAt.Store(req.TaskID, time.Now())
		// A runner started onto a parked card is the card waking up, whoever
		// pressed what. `unpark` itself calls launchLocked, so it never comes here.
		if _, uerr := d.st.Unpark(req.TaskID, "launch"); uerr != nil {
			log.Printf("[atrium] could not clear the parked mark on %s: %v", req.TaskID, uerr)
		}
	}
	return t, err
}

// repeatWindow is how long after a launch onto a card a second launch onto it
// counts as the same press arriving twice.
const repeatWindow = 30 * time.Second

// repeatLaunch answers the card a launch just started, when the same card is
// asked for again while that runner is still up.
//
// A SECOND PRESS IS NOT A SECOND LAUNCH. The resume dialog showed nothing for
// the settle window, so the operator pressed `launch` again. The first press started
// the runner, and the second waited on the card lock above, then met
// `ontoRefusal` ("already has a runner on it") and raised an error over a
// launch that had worked. What the second press asked for is already true, so
// it gets the first one's answer: the card, with its runner.
//
// Only inside the window and only while that runner is live. A launch onto a
// card whose runner has been up for minutes is a different request made on
// purpose, and it keeps its refusal. RestartRunner calls launchLocked
// directly and never comes through here, so a restart is never mistaken for a
// repeat.
func (d *Daemon) repeatLaunch(taskID string) *store.Task {
	if taskID == "" {
		return nil
	}
	at, ok := d.startedAt.Load(taskID)
	if !ok || time.Since(at.(time.Time)) > repeatWindow || d.sup.Get(taskID) == nil {
		return nil
	}
	t, err := d.st.Get(taskID)
	if err != nil {
		return nil
	}
	log.Printf("[atrium] %s: a second launch arrived while the first was starting, answered with the same card",
		t.DisplayTitle())
	return t
}

func (d *Daemon) launchLocked(req shared.LaunchRequest) (*store.Task, error) {
	var made store.CardHome
	t, err := d.launchCore(req, &made)
	if err != nil && made.Path != "" {
		d.ReclaimHome(nil, made, true)
	}
	return t, err
}

func (d *Daemon) launchCore(req shared.LaunchRequest, made *store.CardHome) (*store.Task, error) {
	if strings.TrimSpace(req.Harness) == "" {
		hs, _ := d.st.Harnesses()
		id, looked := api.DefaultRunner(hs, d.hk.runnerFound)
		if id == "" {
			return nil, errors.New(api.NoRunnerFound(looked, d.opts.Room, api.RunnersOff(hs, d.hk.runnerFound)...))
		}
		req.Harness = id
		if id != "claude" {
			// only what the hub defaulted on for claude is dropped, a field the caller asked for is still refused below
			if req.LeanDefaulted {
				req.Lean = nil
			}
			if req.SuperleanDefaulted {
				req.Superlean = nil
			}
		}
	}
	h, err := d.st.Harness(req.Harness)
	if err != nil {
		return nil, fmt.Errorf("unknown harness %q", req.Harness)
	}
	if !h.Enabled {
		return nil, fmt.Errorf("%s is not enabled. turn it on in harness settings first", h.Label)
	}
	// Is there a newer one, asked here because here is the only moment the
	// answer changes anything: updating replaces the binary, so it has to
	// happen while the runner is NOT running, and thirty seconds from now it
	// will be. Never fails a launch, and only holds one up when a person
	// pressed it. See runnerupdate.go.
	d.checkRunnerUpdate(h, req.Interactive)
	if err := d.resumeIsFree(req.Resume); err != nil {
		return nil, err
	}
	cloneSrc, err := d.cloneCheck(req, h)
	if err != nil {
		return nil, err
	}
	// Resolved before anything exists, so an unknown name costs nothing. Its card
	// becomes the launcher as if it had called `atrium_launch` itself.
	reportTo := strings.TrimSpace(req.ReportTo)
	var reportCard *store.Task
	if reportTo != "" {
		if reportCard, err = d.resolveReportTo(req, reportTo); err != nil {
			return nil, err
		}
		req.SpawnedBy, req.SpawnedByID = reportCard.WireName, reportCard.ID
	}

	// The card exists before the process does, and its name is what the runner
	// will report when it first does something. Without this the runner would
	// announce itself as the directory leaf and land on whichever card already
	// claimed that name, which on a repo with two sessions is the wrong one.
	//
	// Resolved first, because a card carries defaults for the rest of this: an
	// offered item knows the directory the work belongs in and the instruction
	// it was raised with, and neither has to be retyped to start it.
	var (
		task      *store.Task
		agentName string
	)
	if req.TaskID != "" {
		// Onto a card that already exists. Its wire name is kept, so the
		// resumed session reports back to the same card rather than splitting
		// the work in two.
		t, err := d.st.Get(req.TaskID)
		if errors.Is(err, sql.ErrNoRows) {
			// Named, with the room, rather than "sql: no rows". A start that lands
			// here reached the wrong room. See backlog-2 item 63.
			return nil, fmt.Errorf("could not start onto it: %w", api.NotOnRoom(req.TaskID, d.opts.Room))
		}
		if err != nil {
			return nil, fmt.Errorf("no card %s to start onto: %w", req.TaskID, err)
		}
		// Before anything is spawned, so a refusal costs nothing and leaves
		// the card exactly as it was.
		if err := ontoRefusal(t, d.runnerIsLive(t)); err != nil {
			return nil, err
		}
		task = t
		agentName = t.WireName
	}

	cwd := strings.TrimSpace(req.Cwd)
	if safepath.Network(cwd) {
		return nil, fmt.Errorf("%s is a network path, not a place to run", cwd)
	}
	if err := home.HomeLaunchRefusal(req, cwd); err != nil {
		return nil, err
	}
	var cardHome *store.CardHome
	var homeDir home.HomeDirs
	if kind := home.HomeRequest(req, cwd, task != nil); kind != "" {
		row, dd, err := d.LaunchHome(kind, &req)
		switch {
		case err == nil:
			cardHome, homeDir, cwd, *made = &row, dd, dd.Work, row
		case kind == store.CardHomeThrowaway && errors.Is(err, cardroot.ErrNone):
		default:
			return nil, err
		}
	} else if task != nil {
		if row, ok := d.HomeOf(task.ID); ok {
			homeDir = d.RowDirs(row)
			cardHome = &row
		}
	} else if req.MovedFrom != "" && cwd != "" {
		// The home moveWorktree made for this card. It is not `made`: a failed launch leaves it to the move's undo.
		if row, ok, _ := d.st.CardHomeByPath(filepath.ToSlash(cwd)); ok && row.Card == "" && row.State == store.CardHomeLive {
			cardHome, homeDir = &row, d.RowDirs(row)
		}
	}
	// Create a temporary directory only for a throwaway without a supplied
	// directory or existing card, and with no cardHome to hold it.
	throwaway := req.Throwaway && cwd == "" && task == nil
	if throwaway {
		tmp, err := makeThrowawayDir()
		if err != nil {
			return nil, err
		}
		cwd = tmp
	}
	throwaway = req.Throwaway && task == nil && (throwaway || (cardHome != nil && cardHome.Kind == store.CardHomeThrowaway))
	if cwd == "" && task != nil {
		cwd = task.Worktree
	}
	if cwd == "" {
		cwd = h.Cwd
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	cwd = filepath.FromSlash(cwd)
	if _, err := os.Stat(cwd); os.IsNotExist(err) && filepath.IsAbs(cwd) && !strings.Contains(cwd, "..") && !safepath.Network(cwd) {
		_ = os.MkdirAll(cwd, 0o755)
	}
	if fi, err := os.Stat(cwd); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", cwd)
	}
	fork := ""
	if cloneSrc != nil {
		var skipped []string
		if fork, skipped, err = d.cloneInto(cloneSrc, cwd, homeDir.Tmp, req.CloneCarry, req.CloneFork); err != nil {
			return nil, err
		}
		if len(skipped) > 0 {
			log.Printf("[atrium] the duplicate of %s did not carry %s", cloneSrc.ID, strings.Join(skipped, ", "))
			req.Brief = strings.TrimRight(req.Brief, "\n") + "\n\nNot carried from the original card, it could not be copied: " +
				strings.Join(skipped, ", ") + "\n"
		}
		if len(req.Env) == 0 {
			req.Env = cloneSrc.LaunchEnv
		}
	}
	// AN AGENT'S OUTPUT BELONGS IN GIT. A fresh agent launch outside a claude/* checkout is refused unless it says
	// `scratch`. A throwaway is a scratch directory by definition, and the board's own launches are not an agent's.
	if task == nil && req.Resume == "" && !throwaway && cardHome == nil && !req.Scratch && small.HasTag(req.Tags, OriginAgentTag) &&
		d.st.CardRootRequiredOn() {
		if root, err := d.CardRoot(); err == nil && !insideRoot(root, cwd) {
			return nil, fmt.Errorf("%s is outside this room's card root %s. launch with repo and branch (or cardHome: true) so the "+
				"room makes the folder, or pass scratch: true if this is throwaway work. to stop this check for the room, run "+
				"`atrium room set card_root_required off` with the room stopped, or untick it in the board's room settings",
				filepath.ToSlash(cwd), filepath.ToSlash(root))
		}
	}
	launchBranch := ""
	if task == nil && req.Resume == "" && !throwaway && cardHome == nil && !req.Scratch && small.HasTag(req.Tags, OriginAgentTag) {
		branch, why := agentCheckoutBranch(cwd)
		launchBranch = branch
		if why != "" {
			return nil, fmt.Errorf("%s. launch it in a worktree on a claude/* branch, or pass scratch: true if this is "+
				"throwaway work", why)
		}
	}

	// A REQUIRED NEED THE ROOM LACKS REFUSES A FRESH LAUNCH before anything starts. The rest is a warning in the brief.
	if req.Resume == "" {
		text, err := setupFor(cwd, os.Getenv("PATH"))
		if err != nil {
			return nil, err
		}
		if text != "" {
			if strings.TrimSpace(req.Brief) != "" {
				req.Brief = strings.TrimRight(req.Brief, "\n") + "\n\n" + text
			} else if strings.TrimSpace(req.Prompt) != "" {
				req.Prompt = strings.TrimRight(req.Prompt, "\n") + "\n\n" + text
			}
		}
	}

	// ONE CARD PER DIRECTORY. A second card in a directory a live or parked card holds would take its hooks, so a
	// launch that did not ask to skip or adopt is refused, naming that card.
	if req.TaskID == "" && req.IfRunning == "" && cardHome == nil && !throwaway {
		for {
			here, err := d.st.AdoptableTask(filepath.ToSlash(cwd))
			if err != nil {
				return nil, err
			}
			if here == "" {
				break
			}
			t, err := d.st.Get(here)
			if err != nil {
				return nil, err
			}
			// An outside session that is gone holds nothing. The reaper has not come round to it yet.
			if t.LaunchCmd == nil && t.PID > 0 && t.Status != store.StatusPaused && t.Status != store.StatusBacklog &&
				!small.IsParked(t) && !d.runnerIsLive(t) {
				if err := d.fileProcessGone(t); err != nil {
					return nil, err
				}
				continue
			}
			return nil, fmt.Errorf("%s already has a card, %s (%s). open that card, or pick another folder",
				filepath.ToSlash(cwd), t.DisplayTitle(), t.ID)
		}
	}
	// ONE SESSION PER DIRECTORY, when the caller asks for it. See `IfRunning`.
	if req.TaskID == "" && req.IfRunning != "" {
		here, err := d.st.AdoptableTask(filepath.ToSlash(cwd))
		if err != nil {
			return nil, err
		}
		if here != "" {
			t, err := d.st.Get(here)
			if err != nil {
				return nil, err
			}
			// A LIVE RUNNER ENDS IT EITHER WAY. `adopt` means continue the
			// work already filed here, and starting a second process onto one
			// card is not that: both would write to the same directory and the
			// card would describe whichever spoke last.
			switch handOverTo(req.IfRunning, d.sup.Get(here) != nil) {
			case handBack:
				log.Printf("[atrium] not starting a second runner in %s, %s is already there",
					cwd, t.DisplayTitle())
				return t, nil
			case startOnto:
				// `AdoptableTask` excludes done and dead and NOT paused, so
				// this is a real way to reach a paused card. Adopting one
				// would start a runner every request of which is refused
				// unanswered, so it is refused here instead, by name.
				if err := ontoRefusal(t, false); err != nil {
					return nil, err
				}
				task = t
				agentName = t.WireName
				req.TaskID = t.ID
			}
		}
	}

	// A card's own prompt is the fallback, not an override. Whoever pressed
	// start may have edited it in the dialog, and what they typed wins over
	// what the source guessed.
	//
	// Not on a resume. The prompt stays on the card after the first start, so
	// that a start which failed can be repeated, and resuming an
	// intake-raised card is a resume onto a conversation that has already been
	// given it. Falling back here would refuse that launch for carrying an
	// instruction the operator never asked to send twice.
	wanted := strings.TrimSpace(req.Prompt)
	if wanted == "" && task != nil && req.Resume == "" {
		wanted = task.Prompt
	}
	// The briefing lands in the directory and the runner is told to read it
	// first. On a fresh start only: a resume continues a conversation and takes
	// no first prompt, and rewriting the file under a session that already read
	// it would be a second source of truth it believes. See writeBriefFile.
	briefPath := ""
	// An outside-code card has no git token, so the room's forwarder is no use to it.
	outside := home.IsOutsideCode(req, task)
	if !outside && req.Resume == "" {
		d.scopeHubRemote(cwd)
	}
	if req.Resume == "" {
		req.Brief, wanted = withBoardLinkHints(req.Brief), withBoardLinkHints(wanted)
	}
	if brief := strings.TrimSpace(req.Brief); brief != "" && req.Resume == "" {
		briefDir, briefName := cwd, briefFileName
		if cardHome != nil {
			briefDir = homeDir.Brief
			briefName = filepath.ToSlash(filepath.Join(homeDir.Brief, briefFileName))
		}
		write := writeBriefFile
		if shared.IsClaude(h) {
			write = func(dir, brief string, _ bool) (string, error) { return writeBrief(dir, brief) }
		}
		p, err := write(briefDir, brief, !outside)
		if err != nil {
			return nil, err
		}
		briefPath = filepath.ToSlash(p)
		// A card opened from a link is the operator's, so its prompt only points at the brief.
		if small.HasTag(req.Tags, InterviewTag) || req.SourceKind != "" {
			wanted = briefPromptEnding(briefName, wanted, "")
		} else {
			if (req.Item || small.HasTag(req.Tags, ItemTag)) && req.Superlean != nil && *req.Superlean {
				wanted = SuperleanItemBriefPrompt(briefName, wanted)
			} else if req.Item || small.HasTag(req.Tags, ItemTag) {
				wanted = ItemBriefPrompt(briefName, wanted)
			} else if isResident(req.Tags) {
				wanted = briefPromptEnding(briefName, wanted, ResidentEndingLine)
			} else {
				wanted = BriefPrompt(briefName, wanted)
			}
			if !outside && !req.Item && !small.HasTag(req.Tags, ItemTag) {
				vctx, vcancel := context.WithTimeout(context.Background(), gitsync.CommandBound)
				if l := d.visibleLauncher(vctx, task, req.SpawnedByID, req.SpawnedBy, req.SpawnedByDir, cwd); l != nil {
					wanted = withCommitVisible(wanted, commitVisibleLine(l.WireName))
				}
				vcancel()
			}
		}
	} else if req.Resume == "" && wanted != "" && !outside && !shared.IsClaude(h) {
		// NO BRIEF, so no BRIEF.md to carry the line. It rides on the prompt
		// instead, on a fresh start only, like the brief.
		wanted = withGitURLLine(wanted)
	}
	// THE RESOURCES LINE rides on every fresh start with a prompt, an outside-code card included: it names a tool
	// and carries no credential. With a brief it is in BRIEF.md already (writeBriefFile). A claude session is told
	// the room's lines at its start instead (roomLines).
	if strings.TrimSpace(req.Brief) == "" && req.Resume == "" && wanted != "" && !shared.IsClaude(h) {
		wanted = withFetchLine(withToolsLine(withResourcesLine(wanted)))
	}
	// THE CARD'S MODEL IS THE FALLBACK, exactly as its prompt is, and for a
	// different reason: a relaunch or an resume of a card that was started
	// on a model has to come back on that model, or the session changes
	// underneath somebody because they pressed start twice.
	//
	// UNLIKE the prompt, this applies on a resume too. Resuming is the case
	// that matters most: `reopenSaved` resumes every card after a restart, and
	// that is where a model silently reverting would otherwise happen.
	model := strings.TrimSpace(req.Model)
	if model == "" && task != nil {
		model = task.Model
	}
	// THE WORKER DEFAULT, last: a launch that named a model, and a card that already has one, both win. See
	// workerpolicy.go.
	if model == "" {
		model = d.workerDefaultModel(h, req, task, reportTo)
	}
	// The effort and the extras fall back to the card the same way, each on
	// its own, so a relaunch naming only a model keeps the card's effort.
	effort, extraArgs, extraEnv := strings.TrimSpace(req.Effort), req.Args, req.Env
	if task != nil {
		if effort == "" {
			effort = task.Effort
		}
		if len(extraArgs) == 0 {
			extraArgs = task.LaunchArgs
		}
		if len(extraEnv) == 0 {
			extraEnv = task.LaunchEnv
		}
	}
	opts := launchOptions{Model: model, Effort: effort, Args: extraArgs}
	if isCodex(h) {
		opts.GitDir = outsideGitDir(cwd)
		opts.ControlMCP = d.hk.AtriumBinary()
		if v, _ := d.st.Setting(api.SettingCodexStatusline); strings.TrimSpace(v) == "on" {
			opts.Statusline = d.hk.AtriumBinary()
		}
		trust := []string{cwd}
		if opts.GitDir != "" {
			trust = append(trust, filepath.Dir(opts.GitDir))
		}
		if err := claudeconf.TrustCodexProjects(overEnv(h.Env, extraEnv)["CODEX_HOME"], trust); err != nil {
			log.Printf("[atrium] could not pre-trust %v for codex: %v", trust, err)
		}
		if runtime.GOOS == "windows" {
			if err := claudeconf.AnswerCodexSandbox(overEnv(h.Env, extraEnv)["CODEX_HOME"]); err != nil {
				log.Printf("[atrium] could not pre-answer codex's sandbox setup: %v", err)
			}
		}
		ok, err := ensureCodexHooks(overEnv(h.Env, extraEnv)["CODEX_HOME"], d.hk.AtriumBinary())
		if err != nil {
			log.Printf("[atrium] could not wire atrium's codex hooks: %v", err)
		}
		opts.HookTrust = ok
	}
	if isCursor(h) {
		dir := filepath.Join(filepath.Dir(d.opts.DBPath), "cursor-plugin")
		if err := writeCursorPlugin(dir, d.hk.AtriumBinary()); err != nil {
			log.Printf("[atrium] atrium-control not wired for cursor: %v", err)
		} else {
			opts.CursorPlugin = dir
			opts.CursorForce = gatedLaunch(overEnv(h.Env, extraEnv))
		}
	}
	if shared.RunsAs(h, "copilot") {
		t := claudeconf.CopilotAt(overEnv(h.Env, extraEnv)["COPILOT_HOME"])
		if _, err := ensureHooks(t, d.hk.AtriumBinary()); err != nil {
			log.Printf("[atrium] could not wire atrium's copilot hooks: %v", err)
		}
	}
	// The compaction window, from the limit this card will be held to. The tags are the
	// request's and the card's, and the agent mark is put on as the launch will.
	probe := &store.Task{Tags: append([]string{}, req.Tags...), Model: model}
	if task != nil {
		probe.Tags = append(probe.Tags, task.Tags...)
	}
	if small.HasTag(req.Tags, OriginAgentTag) || agentLaunched(task) || reportTo != "" {
		probe.Tags = append(probe.Tags, OriginAgentTag)
	}
	if d.autocompactArgsFor(h) != nil {
		opts.Autocompact = fmt.Sprintf("%dk", d.autocompactK(probe))
	}
	args, logged, err := runnerArgsWith(h, req.Resume, wanted, opts)
	if fork != "" {
		args, logged, err = forkArgs(h, fork, wanted, opts)
	}
	if err != nil {
		return nil, err
	}
	addedEnv, err := launchOptionEnv(h, extraEnv, model, effort)
	if err != nil {
		return nil, err
	}
	// An agent-launched claude session gets the Stop hook for itself, so its
	// turn ends are reported even where the operator never installed it. The
	// marker is on the request for a new launch and on the card for a reopen.
	// A card told who to report to gets the Stop hook too, so its silent stops
	// are seen, and still does NOT get the agent marker.
	agent := small.HasTag(req.Tags, OriginAgentTag) || agentLaunched(task) || reportTo != "" ||
		(task != nil && d.reportsToLauncher(task))
	if len(cleanKitNames(req.LeanAgents)) > 0 || len(cleanKitNames(req.LeanSkills)) > 0 {
		if !shared.IsClaude(h) {
			return nil, fmt.Errorf("%s has no agents or skills. lean_agents and lean_skills are claude launch options", h.Label)
		}
		if req.Lean != nil && !*req.Lean {
			return nil, fmt.Errorf("lean_agents and lean_skills keep them on a lean launch, and this one says lean: false")
		}
	}
	gateway := d.st.LeanWorkerGateway()
	lean, leanMCP, kit, superlean := leanOptions(req, task, gateway)
	if req.Superlean != nil && *req.Superlean {
		if req.Lean != nil && !*req.Lean {
			return nil, fmt.Errorf("superlean is a lean launch, and this one says lean: false")
		}
	}
	if superlean {
		if !shared.IsClaude(h) {
			return nil, fmt.Errorf("%s cannot start superlean. superlean is a claude launch option", h.Label)
		}
		if kit.Interview {
			return nil, fmt.Errorf("an interview session cannot start superlean: it carries its own system prompt")
		}
	}
	// A caller's own --tools in args wins over the superlean list, and the launched event says so.
	superleanOwnTools := superlean && hasToolsFlag(args)
	if lean && !shared.IsClaude(h) {
		return nil, fmt.Errorf("%s cannot start lean. lean is a claude launch option", h.Label)
	}
	// finishArgs adds the Stop hook, or for a lean launch the whole lean set,
	// which carries the Stop hook itself.
	finishArgsStdio := func(a []string) ([]string, error) {
		stop := ""
		if agent {
			stop = d.hk.stopHookCommand()
		}
		user, err := d.hk.readUserSettings()
		if lean && err != nil {
			return nil, err
		}
		if !lean {
			return withLaunchHooks(h, a, stop, d.hk.subagentsHookCommand(user)), nil
		}
		return leanArgs(a, user, stop, leanMCP, kit, gateway, os.ReadFile, &d.hk)
	}
	mcpHTTP := d.mcpHTTPFor(h, home.IsOutsideCode(req, task))
	finishArgs := func(a []string) ([]string, error) {
		a, err := finishArgsStdio(a)
		if err == nil && mcpHTTP {
			a = mcpHTTPArgs(a, d.mcpURL(), os.ReadFile)
		}
		return a, err
	}
	if args, err = finishArgs(args); err != nil {
		return nil, err
	}
	if wanted != "" && shared.IsClaude(h) && strings.Join(h.PromptArgs, " ") == "{prompt}" {
		if flag := promptTakenBy(args); flag != "" {
			return nil, fmt.Errorf("the opening prompt would never reach %s: %s takes the argument after it as its "+
				"own value, so the session would open at an empty prompt. write it as %s=<value>, or put another "+
				"flag after it", h.Label, flag, flag)
		}
	}
	// retag writes req.Tags even when it came out empty, which is a lean card
	// whose only tag was the lean one.
	retag := false
	if req.Lean != nil || req.Superlean != nil || req.Chat || len(req.LeanAgents) > 0 || len(req.LeanSkills) > 0 {
		base := req.Tags
		if task != nil {
			// The card's own tags stay under whatever the launch carried.
			base = mergeTags(task.Tags, req.Tags)
		}
		if req.Lean != nil && !*req.Lean {
			if kept, cut := withoutLeanTags(base); cut {
				req.Tags, retag = kept, true
			}
		} else if lean {
			// A new list replaces the card's, so the old marks come off first.
			if len(req.LeanAgents) > 0 || len(req.LeanSkills) > 0 {
				base = withoutKitTags(base)
			}
			// `superlean: false` takes the superlean mark off and leaves the card lean.
			if !superlean {
				base = withoutSuperleanTag(base)
			}
			req.Tags, retag = mergeTags(base, leanTags(leanMCP, kit)), true
		}
	}
	prompt := wanted

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = filepath.Base(cwd)
	}

	// Whether this launch is onto a card that already existed, which is the
	// only case with a status to correct. A card created below is created
	// running.
	onto := task != nil
	claimed := task != nil && task.WireName == ""
	if agentName == "" {
		var err error
		if agentName, err = d.launchedName(req.Title, cwd); err != nil {
			return nil, err
		}
	}
	switch {
	case task == nil:
		t, _, err := d.st.Register(store.Observed{
			WireName: agentName, Worktree: filepath.ToSlash(cwd), Runner: h.ID,
		})
		if err != nil {
			return nil, err
		}
		task = t
		// THE CARD IS ON THE BOARD NOW, NOT AFTER THE SETTLE. The only event for a new card used to be the one at
		// the end of this launch, after the settle window and every write between, so the board heard of it
		// seconds after it existed and a read that raced it saw it before any event had said so.
		d.starting.Store(t.ID, struct{}{})
		defer func() {
			d.starting.Delete(t.ID)
			d.Publish(t.ID)
		}()
		d.Publish(t.ID)
	case claimed:
		// A card offered by a source has never been on the wire, so it has no
		// name for Register to match and no pid for the fallback. Registering
		// the generated name here would find nothing and make a SECOND card,
		// leaving the item in the inbox and its session on a card with no link
		// to what it was for.
		t, err := d.st.Claim(task.ID, store.Observed{
			WireName: agentName, Worktree: filepath.ToSlash(cwd), Runner: h.ID,
		})
		if err != nil {
			return nil, err
		}
		task = t
	case filepath.ToSlash(cwd) != task.Worktree:
		// Launching a card somewhere else is a choice, not a cd, so it is the
		// one time a card that already has a directory is moved. The Register
		// after the spawn only refreshes pid and runner.
		if err := d.st.SetWorktree(task.ID, filepath.ToSlash(cwd)); err != nil {
			return nil, err
		}
		task.Worktree = filepath.ToSlash(cwd)
	}

	if cardHome != nil && cardHome.Card == "" {
		if err := d.st.CardHomeCard(cardHome.Path, task.ID); err != nil {
			return nil, err
		}
		if cardHome.Kind == store.CardHomeWorktree && !shared.HasDotGit(cwd) {
			err := fmt.Errorf("the card's work folder %s is not a git checkout", filepath.ToSlash(cwd))
			d.launchFailed(task.ID, err.Error())
			return nil, err
		}
	}
	// A non-claude runner's brief is written before its card has an id, so the walk link is added once it has one.
	if briefPath != "" && !outside && !shared.IsClaude(h) {
		if err := appendBriefLine(briefPath, d.walkLinkLine(task)); err != nil {
			log.Printf("[atrium] %v", err)
		}
	}
	// A prompt with no brief is built before the card has an id too, so the walk link is added to it here.
	if briefPath == "" && prompt != "" && req.Resume == "" && !outside && !shared.IsClaude(h) {
		args, prompt = withPromptLine(args, prompt, d.walkLinkLine(task))
	}
	if prompt != "" {
		promptDir := cwd
		if cardHome != nil {
			promptDir = homeDir.Dir
		}
		args, prompt = cmdSafePrompt(h.Exe(), promptDir, args, prompt)
	}

	// Mark the card before spawning so even an immediate exit cleans up its
	// temporary directory. Use the default cleanup note unless the operator
	// supplied their own reason for the session.
	if throwaway {
		if err := d.st.SetThrowaway(task.ID, true); err != nil {
			return nil, err
		}
		if err := d.st.SetWhy(task.ID, throwawayWhy); err != nil {
			return nil, err
		}
	}

	// A prepare command runs first, in the directory the runner will use, and
	// the runner inherits whatever environment it left. Failing here fails the
	// launch: the point of preparing is that the runner needs what it sets up,
	// so starting without it produces an agent that cannot find its tools and
	// no explanation of why.
	base := userenv.Refresh(os.Environ())
	if h.Prepare != "" {
		prepared, err := captureEnv(h.Prepare, cwd)
		if err != nil {
			d.launchFailed(task.ID, err.Error())
			return nil, err
		}
		base = base[:0]
		for k, v := range prepared {
			base = append(base, k+"="+v)
		}
		log.Printf("[atrium] prepared the environment for %s with: %s",
			h.ID, small.FirstLine(h.Prepare))
	}

	atrium := map[string]string{
		"ATRIUM_AGENT_NAME": agentName,
		"ATRIUM_TASK_ID":    task.ID,
		"ATRIUM_CARD":       d.cardLabel(task.ID),
		// Which harness this is, for the hooks it will run.
		//
		// A hook knows which file it was registered in and nothing else, and
		// the hooks file is per runner while this row is per harness: two rows
		// can both run codex with different models and both read the same
		// hooks.json. The launcher is the only thing that knows which row it
		// started, so it says so, and the hook prefers this over the runner
		// name baked into its own command line.
		"ATRIUM_RUNNER": h.ID,
	}
	d.TellWhereIAm(atrium)
	if u, ok := d.hubURLDefault(overEnv(h.Env, addedEnv)); ok {
		atrium["ATRIUM_HUB_URL"] = u
	}
	// A HOME'S TEMP FOLDER, over the harness and the machine, so nothing the runner starts writes outside it.
	if cardHome != nil {
		for k, v := range home.HomeEnv(homeDir) {
			atrium[k] = v
		}
		if v, _ := d.st.Setting(api.SettingGuardCardRoot); strings.TrimSpace(v) == "on" {
			if root, err := d.CardRoot(); err == nil {
				atrium["ATRIUM_CARD_ROOT"] = filepath.ToSlash(root)
			}
		}
	}
	if dir := d.scratchFor(task, cwd); dir != "" {
		atrium[scratch.Env] = dir
	}
	// THE CARD'S GIT TOKEN for the room's hub forwarder, scoped to the forwarder's URL. Nothing for a card that runs
	// outside code. See hubGitEnv.
	d.HubGitEnv(task.ID, home.IsOutsideCode(req, task), overEnv(h.Env, addedEnv), atrium)
	if mcpHTTP {
		atrium[MCPTokenEnv] = d.mcpToken(task.ID, agentName)
	}
	// WHICH ROOM THIS SESSION BELONGS TO, so its HTTP control MCP registration
	// resolves ${ATRIUM_ROOM} and the hub scopes control calls to this room.
	// Only set when this daemon is a room: a plain daemon with no hub has no
	// room to name, and an empty value would leave every session's control
	// calls to the aggregate view, which is the honest answer there.
	if room := strings.TrimSpace(d.opts.Room); room != "" {
		atrium["ATRIUM_ROOM"] = room
	}
	// The cache keep-alive's switch for a new Claude card, from the room default,
	// and the 1h cache pin when it is on. See keepalive.go.
	d.KeepaliveAtLaunch(task.ID, h, atrium)
	// The usage record flags the first turn of a resumed runner. See usage.go.
	d.usage.launched(task.ID, req.Resume != "")
	if lean {
		leanEnv(atrium)
	}
	// ROUTE A LAUNCHED SESSION'S OWN PERMISSION PROMPTS THROUGH ATRIUM'S GATE.
	//
	// A launched runner is a claude session that never ran `atrium join`, so
	// with the gate unset the permission hook lets it through and its Bash and
	// edit approvals are claude's OWN prompts, in a terminal nobody is sitting in
	// front of. The board-wide switch lives in atrium's gate and only reaches
	// requests that arrive there, so those prompts sit unanswered while "accept
	// everything" is on and the operator wonders why a session he turned loose
	// is still asking.
	//
	// `on` makes the runner's PreToolUse gate post every tool call to
	// /permission, where the same chain every joined session runs decides it: a
	// standing rule, a paused card, per-session auto and board-wide auto all
	// apply. With auto off it still gates to the operator exactly as a joined
	// session does, so this routes the approvals without weakening them.
	//
	// A DEFAULT, not an override. The harness's own env wins, so an operator can
	// set ATRIUM_PERM_GATE=off on a runner that should never gate, and only the
	// default is supplied here.
	if gate, ok := permGateDefault(h.Env); ok {
		atrium["ATRIUM_PERM_GATE"] = gate
	}
	// No fullscreen renderer dialog to eat the first say. See firstrun.go.
	launchEnv := overEnv(h.Env, addedEnv)
	if v, ok := classicRendererDefault(h, launchEnv); ok {
		atrium[classicRendererEnv] = v
	}
	d.roomAuthEnv(h, launchEnv, atrium)
	env := withToolDirs(childEnvFrom(base, launchEnv, atrium), os.Getenv("PATH"))
	// Before anything is spawned: a runner that cannot run a tool must not make
	// a card that looks alive. See gitbash.go.
	if add, err := launch.CheckGitBash(h.ID, env); err != nil {
		d.launchFailed(task.ID, err.Error())
		return nil, err
	} else if add != "" {
		env = append(env, add)
	}
	d.checkToolchain(task.ID, cwd, env)
	d.prepareRunnerSetup(h, cwd, env)
	via := ""
	// The runner a PTY launch started, nil in window mode. See spawnPTYRunner.
	var spawned *runner

	if h.LaunchMode == store.LaunchPTY {
		// Atrium owns the process. That is what makes terminate, the liveness
		// reaper and browser attach work, and it is also why this runner dies
		// with the daemon rather than outliving it the way window mode does.
		// What to run if the resume id turns out to be stale: the same thing
		// without it. Supplied only when this launch used one, so a plain
		// start has nothing to fall back to and nothing to retry.
		var fresh *launchSpec
		if req.Resume != "" {
			// The same model, effort and extras as the resume, which is what
			// the card asked for. Built from `h.Args` alone this came back on
			// the runner's default model.
			base, _, err := runnerArgsWith(h, "", "", opts)
			if err != nil {
				d.launchFailed(task.ID, err.Error())
				return nil, err
			}
			freshArgs, err := finishArgs(base)
			if err != nil {
				d.launchFailed(task.ID, err.Error())
				return nil, err
			}
			fresh = &launchSpec{cmd: h.Exe(), args: freshArgs, cwd: cwd, env: env}
		}
		sp, err := d.spawnPTYRunner(task.ID, h.Exe(), args, cwd, env, req.Resume != "" || req.Respawn, fresh)
		if err != nil {
			// The card was created before the process, so a failure to start
			// has to move it. Left in `running` it describes a process that
			// never existed.
			d.launchFailed(task.ID, err.Error())
			return nil, err
		}
		spawned = sp
		if prompt != "" {
			sp.owedPrompt.Store(&prompt)
			if typesOpeningPrompt(h) && fork == "" {
				sp.openingPrompt.Store(&prompt)
			}
		}
		pid := sp.pid
		via = "pty"
		// Terminate and the liveness reaper both key off the pid. A window mode
		// launch never has one.
		if _, _, err := d.st.Register(store.Observed{
			WireName: agentName, Worktree: filepath.ToSlash(cwd), Runner: h.ID, PID: pid,
		}); err != nil {
			return nil, err
		}
	} else {
		// Resolve the command before handing it to a terminal, for the same
		// reason pty mode does: a tool installed through npm is a `.cmd`, and
		// neither Windows Terminal nor CreateProcess can start one. Without
		// this, `codex` reaches wt.exe as a bare name and comes back as
		// 0x80070002, "the system cannot find the file specified", about a
		// file that is on PATH.
		cmdName, cmdArgs := d.hk.agentSpawn(h.Exe(), args)
		if resolved, err := exec.LookPath(cmdName); err == nil {
			if cmdName, cmdArgs, err = viaShellIfScript(resolved, cmdArgs); err != nil {
				d.launchFailed(task.ID, err.Error())
				return nil, err
			}
		}
		argv := expandTemplate(windowTemplate(d.hk.terminal, cwd, title, cmdName, cmdArgs), cwd, title, cmdName, cmdArgs)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = cwd
		cmd.Env = env
		if argv[0] == cmdName {
			d.hk.newConsole(cmd)
		}
		if err := cmd.Start(); err != nil {
			d.launchFailed(task.ID, err.Error())
			return nil, fmt.Errorf("could not start %s: %w", h.Label, err)
		}
		// The terminal wrapper exits as soon as it has handed off, so reap it
		// rather than leaving a zombie. The runner keeps running, which is also
		// why atrium never learns its pid.
		since := oslog.Started(cmd, "launch terminal")
		go func() { _ = cmd.Wait(); oslog.Exited(cmd, "launch terminal", since) }()
		via = argv[0]
	}

	created, err := d.st.Get(task.ID)
	if err != nil {
		return nil, err
	}
	if req.Title != "" {
		if err := d.st.SetOverrides(created.ID, map[string]string{"title": req.Title}); err != nil {
			return nil, err
		}
	}
	if req.Why != "" {
		if err := d.st.SetWhy(created.ID, req.Why); err != nil {
			return nil, err
		}
	}
	if len(req.Tags) > 0 || retag {
		// A launch is a machine writing, so it ADDS to the tags the card has now, read here and not at the top of the
		// launch. Replacing them dropped atrium:interview off a card relaunched with only fresh launch tags. Only the
		// lean marks are the launch's to take off, and req.Tags already holds the ones that stay.
		tags := req.Tags
		if cur, err := d.st.Get(created.ID); err == nil {
			kept := cur.Tags
			if req.Lean != nil || req.Superlean != nil || req.Chat || len(req.LeanAgents) > 0 || len(req.LeanSkills) > 0 {
				kept, _ = withoutLeanTags(kept)
			}
			tags = mergeTags(kept, req.Tags)
		}
		if err := d.st.SetTags(created.ID, tags); err != nil {
			return nil, err
		}
	}
	// What the launcher knew. See `store.SetPlace`: empty never overwrites, so
	// a caller that sends three of six leaves the other three alone.
	if err := d.st.SetPlace(created.ID, store.Place{
		Repo: req.Repo, Org: req.Org, Host: req.Host,
		Branch: req.Branch, Window: req.Window, Theme: req.Theme,
	}); err != nil {
		return nil, err
	}
	if err := d.st.SetLaunchKey(created.ID, req.LaunchKey); err != nil {
		return nil, err
	}
	if req.MovedFrom != "" {
		if err := d.st.SetMovedFrom(created.ID, req.MovedFrom); err != nil {
			return nil, err
		}
		if req.Pinned {
			if err := d.st.SetPinSlot(created.ID, req.PinOrder); err != nil {
				return nil, err
			}
		}
	}
	// WHO LAUNCHED IT, so a worker's report and a silent stop have somewhere to
	// go. Written once: `SetLineage` leaves a card that already has a parent
	// alone, so a reopen cannot rename it. The parent's card is looked up here
	// on a best-effort basis, and a handle that resolves to nothing still names
	// it. See docs/runtime/a2a-reliability-design.md.
	// The name is kept only on a card with no launcher yet, which is the one
	// SetLineage below will write. A reopen names nothing new.
	reportedTo := ""
	if reportCard != nil && created.SpawnedBy == "" && created.SpawnedByID == "" {
		if err := d.st.SetReportTo(created.ID, reportTo); err != nil {
			return nil, err
		}
		reportedTo = reportCard.ID
	}
	if err := d.st.SetLaunchBranch(created.ID, launchBranch); err != nil {
		return nil, err
	}
	if by := strings.TrimSpace(req.SpawnedBy); by != "" {
		parentID := ""
		if by != store.HumanLauncher {
			if p, err := d.st.GetByWireName(d.st.Qualify(by)); err == nil && p.ID != created.ID {
				parentID = p.ID
			}
		}
		// A launcher on another room, named by its tagged card, so a notice
		// held for it reaches that card and not a later one with its handle.
		if _, room, err := address.SplitAddress(by); err == nil && d.otherRoom(room) != "" {
			if tag := strings.TrimSpace(req.SpawnedByID); strings.Contains(tag, "~") {
				parentID = tag
			}
		}
		if err := d.st.SetLineage(created.ID, by, parentID); err != nil {
			return nil, err
		}
		if err := d.st.SetSpawnedByDir(created.ID, req.SpawnedByDir); err != nil {
			return nil, err
		}
	}
	// AN ALIAS TO MENTION IT BY, from the title's prefix: `sa89` from
	// `sa89: typing gate`, `saorch` from `saorch: merger`. A fresh start on a
	// card with none only, so a reopen keeps whatever the operator chose. One
	// another live card holds already is not a reason to refuse the launch, so
	// the card starts without one and its `alias_note` says who has it. See
	// store/alias.go.
	if req.Resume == "" {
		// With none from the title, the card's git branch: `claude/u-foo` gives
		// `@u-foo`. The branch is read back after SetPlace, which may have just
		// written it.
		d.defaultAlias(created.ID, req.Title)
	}
	// A WORK ITEM, for a card another session launched: the brief, the
	// launcher, and a work state only a report, a verdict or the session
	// ending moves. A fresh start only, so a resume or a reopen of an older
	// card does not put it on the ledger after the fact. The board's own
	// dialog gets none: the operator did not ask for a queue of verdicts. See
	// internal/store/ledger.go.
	madeItem := false
	if req.Resume == "" && (small.HasTag(req.Tags, OriginAgentTag) || reportTo != "") {
		if t, err := d.st.Get(created.ID); err == nil {
			if _, err := d.st.CreateWorkItem(t, store.NewWorkItem{
				Brief: briefHead(req.Brief, req.Prompt), BriefPath: briefPath,
			}); err != nil {
				return nil, err
			}
			madeItem = true
		}
	}
	// AN ITEM, for a fresh item launch: its mirror row, its owner and the push the hub is owed. See item_hub.go.
	if req.Resume == "" && (req.Item || small.HasTag(req.Tags, ItemTag) || workOfTags(req.Tags) != "") {
		if t, err := d.st.Get(created.ID); err == nil {
			if _, err := d.createItem(t, itemOwnerSpec(req.Tags)); err != nil {
				return nil, err
			}
		}
	}
	// WHICH MODEL THIS CARD IS RUNNING ON, written after the runner is up
	// rather than before, so a launch that was refused leaves nothing behind.
	//
	// `model` and not `req.Model`: the card's own value is the fallback, so a
	// relaunch that named nothing keeps what it was started on. Writing the
	// request instead would clear it, which is the restart bug in miniature.
	if err := d.st.SetModel(created.ID, model); err != nil {
		return nil, err
	}
	if err := d.st.SetLaunchOptions(created.ID, effort, extraArgs, extraEnv); err != nil {
		return nil, err
	}
	if err := d.st.SetLifetime(created.ID, req.Lifetime); err != nil {
		return nil, err
	}
	// THE COMMAND LINE, for the card details: the argv this launch started, less the opening prompt, and the
	// names of the environment it was started with.
	shown := args
	if prompt != "" {
		if base, _, err := runnerArgsWith(h, req.Resume, "", opts); err == nil {
			if a, err := finishArgs(base); err == nil {
				shown = a
			}
		}
	}
	keys := map[string]bool{}
	for k := range launchEnv {
		keys[k] = true
	}
	for k := range atrium {
		keys[k] = true
	}
	envKeys := make([]string, 0, len(keys))
	for k := range keys {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	if err := d.st.SetLaunchCommand(created.ID, store.LaunchCmd{Exe: h.Exe(), Args: shown, EnvKeys: envKeys}); err != nil {
		return nil, err
	}
	source, url := req.Source, req.URL
	if req.SourceKind != "" {
		source = req.SourceKind
	}
	if req.SourceURL != "" {
		url = req.SourceURL
	}
	if err := d.st.SetOrigin(created.ID, source, req.ExternalID, url); err != nil {
		return nil, err
	}
	// A LAUNCH UNDOES AN ASKED EXIT: whatever was asked before, it runs now.
	if err := d.st.ClearExitAsked(created.ID); err != nil {
		return nil, err
	}
	// A closed card that runs again is open, so a later restart reopens it (reopenCandidate skips closed cards).
	if cur, err := d.st.Get(created.ID); err == nil && small.HasTag(cur.Tags, api.ClosedTag) {
		open := make([]string, 0, len(cur.Tags))
		for _, g := range cur.Tags {
			if g != api.ClosedTag {
				open = append(open, g)
			}
		}
		if err := d.st.SetTags(created.ID, open); err != nil {
			return nil, err
		}
	}
	if err := d.st.AppendEvent(created.ID, store.EventLaunched, map[string]any{
		"harness": h.ID, "cmd": logged, "cwd": cwd, "resume": req.Resume,
		"via": via, "mode": h.LaunchMode, "prompted": prompt != "", "model": model,
		"source": source, "external_id": req.ExternalID, "window": req.Window,
		// `cmd` is the command before the lean flags, which carry the whole
		// settings copy. These two say what was added.
		"lean": lean, "superlean": superlean, "superlean_own_tools": superleanOwnTools, "mcp": leanMCP, "lean_agents": kit.Agents, "lean_skills": kit.Skills,
		// `cmd` carries the effort and extra args already. The env is keys
		// only, because its values never leave the room's database.
		"effort": effort, "env_keys": slices.Sorted(maps.Keys(extraEnv)),
		// What was named and the card it resolved to at launch. See reportto.go.
		"report_to": reportTo, "report_to_id": reportedTo,
		"item_made": madeItem,
	}); err != nil {
		return nil, err
	}
	// The opening prompt is a prompt. It goes on the command line rather than
	// through a door that records one, so without this a worker's FIRST turn
	// owed its launcher nothing, and one that ended it without a report was
	// never a silent stop (item 62, sa42). Before the settle, so it is on the
	// card before the runner can have ended a turn on it.
	if prompt != "" {
		// `from_peer` is whoever asked for this launch, which is what decides
		// whether the prompt is owed to a launcher. A reopen by the operator
		// asks as nobody. See store.promptOwes.
		ev := map[string]any{"text": prompt, "via": "launch"}
		if by := openingSender(req); by != "" {
			ev["from_peer"] = by
		}
		if err := d.st.AppendEvent(created.ID, store.EventPrompted, ev); err != nil {
			return nil, err
		}
	}

	// Starting is not running. A command on PATH still falls over on a bad
	// flag, a missing key or a broken config, and does so within a moment.
	if out, alive := d.settleFor(spawned, d.hk.settleWindow); !alive {
		d.launchFailed(created.ID, out)
		msg := fmt.Sprintf("%s exited as soon as it started", h.Label)
		if out != "" {
			msg += ":\n" + out
		}
		return nil, errors.New(msg)
	}

	// The process is real and staying, so the card stops saying it is not.
	// After the settle, because a runner that fell over in the first two
	// seconds is what `launchFailed` files as dead, and moving the card before
	// that would have it announce a session that never was.
	if onto {
		d.startedOnto(created.ID)
	}

	d.Publish(created.ID)
	out, err := d.st.Get(created.ID)
	if err == nil {
		out.BriefPath = briefPath
	}
	return out, err
}

// launchedName is the wire name a launched runner reports itself under.
//
// PREFER THE TITLE, THEN DISAMBIGUATE. The board shows a card's title, and a
// launcher that passed one has already said what to call this work. A name
// slugged from that title reads the same as the card. The old fallback -- the
// directory leaf with a random number stapled on -- did not: it produced
// `unique-names-84523`, matched nothing on the board, and changed every launch,
// so a session had no stable handle a peer could name. With no title the
// directory leaf is the base, which is what a session joining on its own would
// have called itself.
//
// UNIQUE AGAINST WHAT IS LIVE, not against everything ever registered. A wire
// name is the key registration matches on, so two live sessions sharing one
// silently hand the second the first's card, its history and its permission
// rules (see store/tenant.go). A dead card's name is free to take back:
// relaunching into the same worktree should land on the same name and the same
// card, which is the point of a stable, title-derived name.
func (d *Daemon) launchedName(title, cwd string) (string, error) {
	return launchedName(title, cwd, d.wireNameTaken())
}

// wireNameTaken reports, for a local name, whether any card, live, done or archived, wears
// it. The store qualifies the name, because the argument is the unqualified name a
// launch is about to hand out, while a stored wire name carries this atrium's
// tenant prefix.
func (d *Daemon) wireNameTaken() func(string) (bool, error) { return d.st.WireNameHeld }

// maxNameSuffix bounds the search for a free name. A store that answers "held"
// to everything must fail the launch, not spin holding the launch path.
const maxNameSuffix = 1000

// launchedName is the testable core of the method above: base from the title
// when there is one, otherwise the directory leaf, then a numeric suffix until
// no card holds it. A store error fails the launch before any card exists.
func launchedName(title, cwd string, taken func(string) (bool, error)) (string, error) {
	base := nameSlug(title)
	if base == "" {
		base = filepath.Base(cwd)
	}
	name := base
	for n := 2; ; n++ {
		held, err := taken(name)
		// THE RESERVED HANDLE IS TAKEN: a launch with no title in a folder called `atrium` (this
		// repository's own checkout) moves on to atrium-2 rather than failing at Register.
		held = held || store.IsReserved(name)
		if err != nil {
			return "", fmt.Errorf("checking wire name %q: %w", name, err)
		}
		if !held {
			return name, nil
		}
		if n > maxNameSuffix {
			return "", fmt.Errorf("no free wire name for %q after %d suffixes", base, maxNameSuffix)
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
}

// nameSlug reduces a launch title to something usable as a wire name: lower
// case, runs of anything else collapsed to a single dash, capped so a sentence
// of a title does not become a sentence of a name. Empty when the title has no
// usable characters, which is the signal to fall back to the directory leaf.
func nameSlug(title string) string {
	const max = 40
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if b.Len() >= max {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// launchFailed moves a card whose runner never got going, and records why.
//
// The reason goes on the card, not only in the event log: the board shows the
// card, and a dead card with no explanation sends you to a terminal to find
// out.
func (d *Daemon) launchFailed(taskID, reason string) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "the runner exited immediately and said nothing"
	}
	if err := d.st.AppendEvent(taskID, store.EventExited, map[string]any{
		"by": "launch", "detected": "never started", "output": reason,
	}); err != nil {
		log.Printf("[atrium] record launch failure for %s: %v", taskID, err)
	}
	// Prefixed so it reads as atrium reporting rather than as something typed
	// into the why field.
	if err := d.st.SetWhy(taskID, "failed to start: "+small.FirstLine(reason)); err != nil {
		log.Printf("[atrium] note launch failure for %s: %v", taskID, err)
	}
	if err := d.st.SetStatus(taskID, store.StatusDead); err != nil {
		log.Printf("[atrium] status after launch failure for %s: %v", taskID, err)
	}
	log.Printf("[atrium] %s never started: %s", taskID, small.FirstLine(reason))
	d.Publish(taskID)
}

// inheritedTaint names environment variables that must not reach a launched
// runner. The list lives in runnersetup so the setup checks read the same one.
func inheritedTaint(key string) bool { return runnersetup.InheritedTaint(key) }

// permGateDefault is the ATRIUM_PERM_GATE value a launch supplies, and whether
// to supply one at all.
//
// A launched session should route its tool approvals through atrium's gate so
// the one board-wide switch controls them. `on` is that default. It is skipped
// only when the harness already names the variable, so an operator who set
// ATRIUM_PERM_GATE=off on a runner keeps that runner ungated. Matched
// case-insensitively because it is a shell variable and its name is the only
// thing that decides which env entry wins.
func permGateDefault(harnessEnv map[string]string) (string, bool) {
	for k := range harnessEnv {
		if strings.EqualFold(k, "ATRIUM_PERM_GATE") {
			return "", false
		}
	}
	return "on", true
}

// hubURLDefault is this room's agent listener for ATRIUM_HUB_URL, which a hook reads ahead of the machine's address
// file: a second room on a machine records no address there, so without it its runners' hooks reach the first room.
// A harness that names the variable keeps its own.
func (d *Daemon) hubURLDefault(harnessEnv map[string]string) (string, bool) {
	for k := range harnessEnv {
		if strings.EqualFold(k, "ATRIUM_HUB_URL") {
			return "", false
		}
	}
	a := d.AgentAddr()
	if _, port, err := net.SplitHostPort(a); err != nil || port == "0" {
		return "", false
	}
	return roomconf.AddressOf(a), true
}

// briefFileName is what a briefing is called in the new session's directory.
//
// One fixed name so a second launch into the same directory replaces the
// briefing rather than littering it with dated copies nobody reads. A stale
// brief is worse than a missing one: the session believes it. Not CLAUDE.md,
// deliberately: that file loads into every session in the directory forever,
// including ones nobody meant to brief.
const briefFileName = "BRIEF.md"

// writeBriefFile puts the briefing where the new session will find it, and
// returns the path written.
//
// Overwrites. See briefFileName. The directory is expected to exist already:
// Launch has stat'd cwd by the time this runs, so a missing one is a launch
// failure that happened earlier and not here.
func writeBriefFile(cwd, brief string, gitURL bool) (string, error) {
	body := brief
	if gitURL {
		body = withGitURLLine(brief)
	}
	return writeBrief(cwd, withFetchLine(withToolsLine(withResourcesLine(body))))
}

// writeBrief is writeBriefFile without the room's lines, for a claude session, which is told them at its start.
func writeBrief(cwd, body string) (string, error) {
	path := filepath.Join(cwd, briefFileName)
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return "", fmt.Errorf("could not write the briefing to %s: %w", path, err)
	}
	return filepath.ToSlash(path), nil
}

// appendBriefLine adds line to the brief at path, once.
func appendBriefLine(path, line string) error {
	raw, err := os.ReadFile(path)
	if err != nil || line == "" || strings.Contains(string(raw), line) {
		return err
	}
	_, err = writeBrief(filepath.Dir(path), strings.TrimRight(string(raw), "\n")+"\n\n"+line)
	return err
}

// withPromptLine adds line to the opening prompt, once, in the prompt and in every argument carrying it.
func withPromptLine(args []string, prompt, line string) ([]string, string) {
	p := strings.TrimSpace(prompt)
	if line == "" || p == "" || strings.Contains(p, line) {
		return args, prompt
	}
	lined := p + "\n\n" + line
	next := make([]string, len(args))
	for i, a := range args {
		next[i] = strings.ReplaceAll(a, p, lined)
	}
	return next, lined
}

// gitURLLine is the line a launched card's brief carries, worded "if you have" because a runner
// without atrium's control MCP cannot see the tool (and never on an outside-code card, which has no git token) (hub-forge design,
// section 4): where to read code that is not in its directory. The hub's
// atrium_git_url answers it.
const gitURLLine = "If you have `atrium_git_url`: to read code that is not in your cwd, call it, then fetch it from the " +
	"URL it gives. Never ask for a paste."

// withGitURLLine appends gitURLLine to a brief or prompt, once: text that already
// has it (any capitalisation of the first word) is returned as it is.
func withGitURLLine(text string) string {
	if strings.Contains(strings.ToLower(text), strings.ToLower(gitURLLine)) {
		return text
	}
	return strings.TrimRight(text, "\n") + "\n\n" + gitURLLine
}

// resourcesLine is the one framing line every launched card carries, lean or not, so a worker finds the build
// machines and environments without its prompt naming them. It names the tool and never what the file holds, so
// the brief stays small and the answer is current when it is asked. See docs/fabric/f-003-resources-design.md.
const resourcesLine = "`atrium resources` lists the machines and environments you may use."

// withResourcesLine appends resourcesLine to a brief or prompt, once.
func withResourcesLine(text string) string {
	if strings.Contains(text, resourcesLine) {
		return text
	}
	return strings.TrimRight(text, "\n") + "\n\n" + resourcesLine
}

// briefPrompt puts the instruction to read the briefing ahead of the task.
//
// AHEAD, because the order is what makes it work: a session that reads the task
// first starts answering it, and the briefing arrives as correction. The task
// still has to be in the prompt rather than only in the file, or the session
// reads a briefing and sits there waiting to be told what to do with it.
func briefPrompt(prompt string) string { return BriefPrompt(briefFileName, prompt) }

// LaunchEndingLine is how a launched session is told to end: the same text link.reportLine ends a launch prompt
// with, kept equal by a test in internal/link.
const LaunchEndingLine = "Before you end your turn, tell your launcher either:\n" +
	"- atrium_done <sha or artifact> [one line] when the work is finished\n" +
	"- atrium_blocked <up to 50 words> when something stops you, such as a question you need answered, a tool you need installed, or a permission you need. When it waits on the human, set human=true so the board shows a real question, or call atrium_ask to ask the human and carry on.\n" +
	"Then stop. Say nothing more.\n" +
	"Run tests and builds in the foreground, with a longer command timeout if needed. If a command must run in the background, wait for it in the same turn. Never end a turn while a command you started is still running. Shell rules the guard enforces: no `find` (use Glob), no `git -C` or `--git-dir` (cd there first, as its own command or as `cd <dir> && cmd` inside your working dirs), no sleep-and-poll.\n" +
	"A link for the human is ALWAYS the url atrium_link answers, sent as it is, never one made by hand: no localhost, other port, file:// or new server. A mock is static files in your card with relative paths. Render it headless through that link and read the PNG before you report it. atrium_done, atrium_blocked and atrium_say refuse anything else.\n" +
	"Report to your launcher, never to the operator, unless your launcher is the operator. Your commit is read from your worktree or any hub branch, so never ask where to push and never offer a push to origin. A launcher's \"stop\" is a valid end: answer it with atrium_done and your last sha."

// ResidentEndingLine is how a resident card is told to end a task, kept equal to link.residentReportLine by a test in
// internal/link.
const ResidentEndingLine = "You are resident: your card stays open between tasks. When a task is finished, call atrium_done <sha or artifact> [one line]. When something stops you, call atrium_blocked <up to 50 words>. Either one tells your launcher and leaves your card open. Then wait for the next message. Never call atrium_exit on yourself.\n" +
	"Run tests and builds in the foreground, with a longer command timeout if needed. If a command must run in the background, wait for it in the same turn. Never end a turn while a command you started is still running. Shell rules the guard enforces: no `find` (use Glob), no `git -C` or `--git-dir` (cd there first, as its own command or as `cd <dir> && cmd` inside your working dirs), no sleep-and-poll.\n" +
	"A link for the human is ALWAYS the url atrium_link answers, sent as it is, never one made by hand: no localhost, other port, file:// or new server. A mock is static files in your card with relative paths. Render it headless through that link and read the PNG before you report it. atrium_done, atrium_blocked and atrium_say refuse anything else.\n" +
	"Report to your launcher, never to the operator, unless your launcher is the operator. Never ask where to push."

// BriefPrompt is the launch text of a session with a brief file: read it, do what it describes, and how to end.
// ONE CODE for the room's launch and the stdio atrium_launch. A launcher's prompt that only says to read the brief
// and do it is not repeated after "Then:", and the ending is never doubled.
func BriefPrompt(file, prompt string) string {
	return briefPromptEnding(file, prompt, LaunchEndingLine)
}

// ResidentBriefPrompt is BriefPrompt for a resident card, which closes on ResidentEndingLine.
func ResidentBriefPrompt(file, prompt string) string {
	return briefPromptEnding(file, prompt, ResidentEndingLine)
}

// briefPromptEnding is BriefPrompt with the ending it closes on. An interview closes on none: its turns end on a
// question, and its rules for finishing are in the brief.
func briefPromptEnding(file, prompt, ending string) string {
	body := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(prompt), LaunchEndingLine), ResidentEndingLine), ItemEndingLine))
	then := "Then: do as " + file + " describes."
	if body != "" && !onlyReadTheBrief(body, file) {
		then = "Then: " + body
	}
	where := " in this directory first."
	if filepath.IsAbs(filepath.FromSlash(file)) {
		where = " first."
	}
	out := "Read " + file + where + " It holds everything you are expected to know. " +
		"Re-read it whenever you lose the thread rather than guessing.\n" + then
	if ending != "" {
		out += "\n\n" + ending
	}
	return out
}

// onlyReadTheBrief says whether a prompt is just "read BRIEF.md and do it".
func onlyReadTheBrief(prompt, file string) bool {
	p := strings.ToLower(strings.TrimRight(strings.TrimSpace(prompt), ".! "))
	f := strings.ToLower(file)
	switch p {
	case "read " + f + " and do it", "read " + f + " and do what it says", "read " + f + " and do what it asks",
		"read " + f + " and do the job it describes":
		return true
	}
	return false
}

// childEnv builds the environment for a launched runner: everything inherited
// except the tainted keys, then the harness's own settings, then atrium's.
func childEnv(harnessEnv map[string]string, atrium map[string]string) []string {
	return childEnvFrom(os.Environ(), harnessEnv, atrium)
}

// overEnv is the harness env with one launch's additions over it. A copy, so
// the harness row is never written to.
func overEnv(harnessEnv, added map[string]string) map[string]string {
	if len(added) == 0 {
		return harnessEnv
	}
	out := make(map[string]string, len(harnessEnv)+len(added))
	for k, v := range harnessEnv {
		out[k] = v
	}
	for k, v := range added {
		out[k] = v
	}
	return out
}

// childEnvFrom is childEnv over a given base rather than this process's own.
//
// The base is what a prepare command left behind when there is one, which is
// how a shell function that puts a toolchain on PATH reaches the runner.
func childEnvFrom(base []string, harnessEnv map[string]string, atrium map[string]string) []string {
	out := make([]string, 0, len(base)+len(harnessEnv)+len(atrium))
	for _, kv := range base {
		if i := strings.Index(kv, "="); i > 0 && inheritedTaint(kv[:i]) {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, gitexec.NoPromptEnv...)
	for k, v := range harnessEnv {
		out = append(out, k+"="+v)
	}
	for k, v := range atrium {
		out = append(out, k+"="+v)
	}
	return out
}

// hookPID is the pid the card's hooks last reported on a launch, which a report from another conversation takes off
// the card. Taken only while that process still runs in the card's worktree, so a reused pid is never stopped.
func (d *Daemon) hookPID(t *store.Task) int {
	evs, err := d.st.Events(t.ID, 0)
	if err != nil {
		return 0
	}
	for _, e := range evs {
		var p struct {
			PID int `json:"pid"`
		}
		if e.Kind != store.EventLaunched || json.Unmarshal(e.Payload, &p) != nil || p.PID <= 0 {
			continue
		}
		if _, in := cardproc.InDir(t.Worktree)[p.PID]; in {
			return p.PID
		}
		return 0
	}
	return 0
}

// Kill stops the runner behind a card. A window-mode launch has no pid atrium owns, so it takes the one its hook
// last reported.
func (d *Daemon) Kill(taskID string) error {
	t, err := d.st.Get(taskID)
	if err != nil {
		return err
	}
	if t.PID <= 0 {
		if r := d.sup.get(taskID); r != nil && r.tm() != nil {
			t.PID = r.tm().Pid()
		}
	}
	if t.PID <= 0 {
		t.PID = d.hookPID(t)
	}
	if t.PID <= 0 {
		return errors.New("atrium does not know this runner's process. " +
			"a window-mode launch is handed to the terminal and owns itself, so close it there")
	}
	gone := false
	proc, err := os.FindProcess(t.PID)
	if err == nil {
		killTree(t.PID)
	}
	if err != nil {
		gone = true
	} else if err := proc.Kill(); err != nil {
		if !processAlive(t.PID) {
			gone = true
		} else {
			return fmt.Errorf("could not stop process %d: %w", t.PID, err)
		}
	}
	for end := time.Now().Add(5 * time.Second); processAlive(t.PID) && time.Now().Before(end); {
		time.Sleep(25 * time.Millisecond)
	}

	// Recorded only once the process is stopped or gone: a failed kill must not keep the card down.
	if err := d.st.SetExitAsked(taskID); err != nil {
		return err
	}
	detected := "you"
	if gone {
		detected = "already gone"
	}
	if err := d.st.AppendEvent(taskID, store.EventExited, map[string]any{
		"pid": t.PID, "by": detected, "cause": store.CauseKilled,
	}); err != nil {
		return err
	}
	d.act.forget(taskID)
	if err := d.st.SetStatus(taskID, store.StatusDead); err != nil {
		return err
	}
	d.recordUsage(taskID)
	d.Publish(taskID)
	oslog.Warn("supervisor", "kill", t.PID, "killed from the board or cli", detected)
	return nil
}

// shellJoin quotes what needs quoting so a path with spaces survives being
// handed to a terminal as one string.
func shellJoin(parts []string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		if strings.ContainsAny(p, " \t\"") {
			out = append(out, `"`+strings.ReplaceAll(p, `"`, `\"`)+`"`)
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, " ")
}

// roomAuthEnv adds the sign-in scripts/room-auth.ps1 stored for this account to a launch of the runner it belongs
// to, unless the harness's own env names it. It is the only way CLAUDE_CODE_OAUTH_TOKEN reaches a runner, because
// childEnvFrom drops every CLAUDE_CODE_ variable the room inherited.
func (d *Daemon) roomAuthEnv(h *store.Harness, launchEnv, atrium map[string]string) {
	a := runnersetup.For(h)
	home, err := os.UserHomeDir()
	if a == nil || err != nil {
		return
	}
	owner := map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "claude", "GEMINI_API_KEY": "gemini"}
	for k, v := range runnersetup.RoomAuthEnv(home) {
		if _, own := launchEnv[k]; !own && owner[k] == a.ID {
			atrium[k] = v
		}
	}
}
