package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/claudeconf"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// A LEAN WORKER is a claude session started with only what a worker needs: its
// brief, the repo, the tools, atrium's hooks and two MCP servers, atrium-control
// and mercurius.
//
// A worker inherits none of its launcher's conversation, yet by default it boots
// with the operator's whole setup: the global CLAUDE.md, auto-memory, every user
// and claude.ai skill, every agent type, the operator's prompt-time hook
// reminders and every MCP server in the harness's config. Measured on 2.1.283,
// that is ~40k tokens on the first request of a worker in a worktree, and ~27k
// of it is setup the worker never reads. See docs/runtime/lean-workers-design.md.
//
// What lean changes, and nothing else:
//
//   - `--setting-sources project,local`. The user source is dropped, and with it
//     the global CLAUDE.md, user skills and agents, claude.ai-synced skills and
//     the output style. The project source stays, so a repo that checks in a
//     CLAUDE.md or .claude/settings.json keeps it.
//   - `--settings`, a copy of the user settings.json that keeps what a worker
//     needs from it: permissions, env (the gate switch lives there) and every
//     hook, except the operator's own SessionStart and UserPromptSubmit hooks,
//     which print into the context. Atrium's own reporters on those two events
//     stay. The Stop hook is added when the operator has none.
//   - `--strict-mcp-config --mcp-config`, the harness's own MCP config cut down
//     to atrium-control and mercurius plus whatever the launch named.
//   - `--disallowedTools`, the tools a worker has no use for.
//   - `--append-system-prompt`, the worker rules the dropped CLAUDE.md files
//     used to carry.
//   - CLAUDE_CODE_DISABLE_AUTO_MEMORY=1, so the operator's memory index is not
//     loaded. The brief carries what the worker needs to know.

// LeanTag marks a card launched lean, so a reopen or a resume starts it lean
// again. A tag rather than a column, the way OriginAgentTag is.
const LeanTag = "atrium:lean"

// SuperleanTag marks a card launched superlean, beside LeanTag: superlean implies lean, so everything that reads
// LeanTag keeps working. See docs/runtime/superlean-design.md.
const SuperleanTag = "atrium:superlean"

// leanMCPTagPrefix marks each extra MCP server a lean card asked for, as
// `atrium:mcp:<name>`.
const leanMCPTagPrefix = "atrium:mcp:"

// leanDefaultServers are the MCP servers every lean worker keeps when the
// runner's config has them: atrium-control to report, and mercurius for
// reviews. One missing from the config is left out, not refused, because
// nobody asked for it by name.
var leanDefaultServers = []string{"atrium-control", "mercurius"}

func isLeanDefault(name string) bool {
	for _, d := range leanDefaultServers {
		if name == d {
			return true
		}
	}
	return false
}

// leanConfigServers is every server the runner's MCP config files hold.
func leanConfigServers(configs []string, readFile func(string) ([]byte, error)) (map[string]json.RawMessage, error) {
	all := map[string]json.RawMessage{}
	for _, c := range configs {
		raw := []byte(c)
		if !strings.HasPrefix(strings.TrimSpace(c), "{") {
			b, err := readFile(c)
			if err != nil {
				return nil, fmt.Errorf("lean launch could not read the runner's MCP config %s: %w", c, err)
			}
			raw = b
		}
		var doc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("lean launch could not parse the runner's MCP config %s: %w", c, err)
		}
		for k, v := range doc.MCPServers {
			all[k] = v
		}
	}
	return all, nil
}

// checkLeanGateway refuses a lean_worker_gateway name that no enabled claude
// runner's MCP config holds, with the names they do hold, so a typo is caught on
// save and not by every lean launch after it. The launch checks again, because
// the file can change after the save.
func checkLeanGateway(st *store.Store, name string, readFile func(string) ([]byte, error)) error {
	hs, err := st.Harnesses()
	if err != nil {
		return err
	}
	have := map[string]bool{}
	checked := false
	for _, h := range hs {
		if !h.Enabled || !shared.IsClaude(h) {
			continue
		}
		args, _, err := runnerArgsWith(h, "", "", launchOptions{})
		if err != nil {
			continue
		}
		var configs []string
		for i := 0; i < len(args); i++ {
			if args[i] != "--mcp-config" {
				continue
			}
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				configs = append(configs, args[i])
			}
		}
		if len(configs) == 0 {
			continue
		}
		all, err := leanConfigServers(configs, readFile)
		if err != nil {
			return err
		}
		checked = true
		for k := range all {
			have[k] = true
		}
	}
	if !checked || have[name] {
		return nil
	}
	names := make([]string, 0, len(have))
	for k := range have {
		names = append(names, k)
	}
	sort.Strings(names)
	return fmt.Errorf("no MCP server named %s in this runner's config. it has: %s", name, strings.Join(names, ", "))
}

// leanDisallowed are the tools a lean worker is started without. Each is either
// the orchestrator's job (Agent, Workflow, the cron and remote tools), a thing
// a worker in its own worktree must not do (EnterWorktree, plan mode), or a
// channel that goes to the human instead of the launcher (AskUserQuestion,
// PushNotification). A worker asks with atrium_say.
var leanDisallowed = []string{
	"Agent", "Task", "Workflow", "Skill", "NotebookEdit",
	"CronCreate", "CronDelete", "CronList", "RemoteTrigger", "ScheduleWakeup",
	"PushNotification", "DesignSync", "ShareOnboardingGuide", "SendFeedback", "ReportFindings",
	"SendMessage", "ListAgents", "EnterWorktree", "ExitWorktree",
	"EnterPlanMode", "ExitPlanMode", "AskUserQuestion",
}

// leanSystemPrompt is what a lean worker is told in place of the CLAUDE.md files
// it no longer loads. Only rules a worker breaks without being told.
const leanSystemPrompt = `You are a worker launched by another agent through atrium. Your BRIEF.md is your whole task.
- End with atrium_done (a sha or an artifact) when you finish, or atrium_blocked when something stops you. That is the one message your launcher gets: do not also atrium_say it. Ask a question with atrium_say. A plain reply in the terminal reaches nobody.
- Never commit on claude/main or main. Commit on your own branch.
- Never restart atrium, the hub or a room, and never deploy, unless the brief says to.
- Commit messages: one short subject line. No body unless asked, no Co-Authored-By or other trailer.
- Go builds go to build.claude/.
- Run tests in ONE foreground call with a long timeout (up to 600000 ms), scoped to the package or section you touched. Never in the background, never with sleep, never poll a log. A hook refuses sleep-and-poll. If a command must run in the background, wait for it in the same turn: never end a turn while a command you started is still running.
- Known failing, not yours, do not chase: TestReposIsOpenLikeGrowlsAndExactlyShaped, TestRealSessionsKeepTheirText (docs/known-failing-tests.md).
- Do not edit CLAUDE.md files.
- Ask with atrium_say rather than guessing on anything consequential.
- You have no Claude subagents. Do short checks and edits yourself with tool calls. Start another card, when you are able to, only for work that is independent of yours, so it shows on the board and keeps its history.
- When the brief has you wait on the human (a page to approve or try, a question only they can answer), call atrium_gate as the last call of that turn.
- Before atrium_gate or an ask to the human, end your last message with a line "<Verb> this: <what> <link>", the verb one of Approve, Answer, Try, Sign or Unblock.
- If you lack a skill, agent, tool or MCP server you need, call atrium_need with what and why, then end your turn.
Report to your launcher, never to the operator, unless your launcher is the operator. Your commit is read from your worktree or any hub branch, so never ask where to push and never offer a push to origin. A launcher's "stop" is a valid end: answer it with atrium_done, or with nothing.`

// superleanSystemPrompt is appended in place of leanSystemPrompt for a superlean worker.
const superleanSystemPrompt = `You are a worker launched through atrium. BRIEF.md is your whole task. End with atrium_done (a sha or an artifact) when you finish, or atrium_blocked when something stops you: that is the one message your launcher gets. Ask with atrium_say. Commit on your own branch, never on claude/main or main, with a one-line subject and no trailer. Never restart atrium or deploy unless the brief says to. Run tests in one foreground call, scoped to what you touched. If you lack a skill, agent, tool or MCP server you need, call atrium_need with what and why, then end your turn.`

// superleanItemSystemPrompt is superleanSystemPrompt for an item worker, which has no atrium_say and no backlog tool.
const superleanItemSystemPrompt = `You are a worker launched through atrium. BRIEF.md is your whole task, and the item it is for is at its top. End with atrium_done (a sha or an artifact) when you finish, or atrium_blocked when something stops you. You have no backlog tool: put leftovers in atrium_done, what you left out in skipped and what you did not exercise in unverified. Ask the human with atrium_ask. Commit on your own branch, never on claude/main or main, with a one-line subject and no trailer. Never restart atrium or deploy unless the brief says to. Run tests in one foreground call, scoped to what you touched. If you lack a skill, agent, tool or MCP server you need, call atrium_need with what and why, then end your turn.`

// superlean tools: the built-ins a superlean worker keeps. ToolSearch stays, or every MCP tool loads its full schema.
var superleanBase = []string{"Read", "Edit", "Write", "Grep", "Glob", "Bash", "PowerShell", "ToolSearch"}

// superleanTools is the `--tools` list: the base, plus Agent with a granted tool:Agent, and Skill with lean_skills or tool:Skill.
func superleanTools(k leanKit) []string {
	if k.Chat {
		return chatTools(k)
	}
	out := append([]string{}, superleanBase...)
	if small.HasTag(k.Tools, "Agent") {
		out = append(out, "Agent")
	}
	if len(k.Skills) > 0 || small.HasTag(k.Tools, "Skill") {
		out = append(out, "Skill")
	}
	return out
}

// hasToolsFlag says whether args already carries `--tools`, as two tokens or `--tools=...`.
func hasToolsFlag(args []string) bool {
	for _, a := range args {
		if a == "--tools" || strings.HasPrefix(a, "--tools=") {
			return true
		}
	}
	return false
}

// leanOptions says whether a launch is lean and which extra MCP servers it
// keeps, from the request for a new launch and from the card's tags for a
// reopen.
//
// A request that says `lean: false` wins over the card. A card an agent
// launched lean can become somebody's own session, and they want their whole
// setup back (backlog-2 item 64). Absent leaves it to the card, so a reopen, a
// restart and an resume keep what the card was started with.
//
// The card's tags are the one list the room keeps for them. A tag edit writes
// that list, so a card whose tags no longer carry LeanTag starts with the full
// setup.
//
// kit is the `lean_agents` and `lean_skills` the session keeps. A request that
// names some replaces the card's list of that kind and starts lean; the launch
// refuses one that also says `lean: false`.
//
// gateway is the lean_worker_gateway setting. With it set, `mercurius` named in
// the request or carried by a tag is the WIDE-server override and is kept, where
// with it empty `mercurius` is a default server and is dropped as it always was.
func leanOptions(req shared.LaunchRequest, task *store.Task, gateway string) (lean bool, mcp []string, kit leanKit, superlean bool) {
	if req.Lean != nil && !*req.Lean {
		return false, nil, leanKit{}, false
	}
	lean = req.Lean != nil && *req.Lean
	mcp = append(mcp, req.MCP...)
	kit = leanKit{Agents: cleanKitNames(req.LeanAgents), Skills: cleanKitNames(req.LeanSkills)}
	superlean = req.Superlean != nil && *req.Superlean
	kit.Chat = req.Chat || small.HasTag(req.Tags, ChatTag)
	superlean = superlean || kit.Chat
	lean = lean || !kit.empty() || superlean
	kit.Interview = small.HasTag(req.Tags, InterviewTag) || (task != nil && small.HasTag(task.Tags, InterviewTag))
	if task != nil && small.HasTag(task.Tags, LeanTag) {
		lean = true
		kit.Chat = kit.Chat || small.HasTag(task.Tags, ChatTag)
		superlean = superlean || kit.Chat
		// The request says `superlean: false` to bring a superlean card back lean. Absent leaves it to the card.
		superlean = superlean || (req.Superlean == nil && small.HasTag(task.Tags, SuperleanTag))
		var agents, skills []string
		for _, t := range task.Tags {
			t = strings.TrimSpace(t)
			if name, ok := strings.CutPrefix(t, leanMCPTagPrefix); ok {
				mcp = append(mcp, name)
			}
			if name, ok := strings.CutPrefix(t, leanAgentTagPrefix); ok {
				// Tags are stored lowercased, and a built-in agent's name is case sensitive.
				for _, b := range builtinAgents {
					if strings.EqualFold(name, b) {
						name = b
					}
				}
				agents = append(agents, name)
			}
			if name, ok := strings.CutPrefix(t, leanSkillTagPrefix); ok {
				skills = append(skills, name)
			}
			if name, ok := strings.CutPrefix(t, leanToolTagPrefix); ok {
				kit.Tools = append(kit.Tools, name)
			}
		}
		if len(kit.Agents) == 0 {
			kit.Agents = cleanKitNames(agents)
		}
		if len(kit.Skills) == 0 {
			kit.Skills = cleanKitNames(skills)
		}
	}
	// kit is what leanArgs reads, so it carries the flag too.
	kit.Superlean = superlean
	kit.Item = req.Item || small.HasTag(req.Tags, ItemTag) || isItem(task)
	return lean, cleanNames(mcp, gateway != ""), kit, superlean
}

// leanTags are the tags that record a lean launch on its card.
func leanTags(mcp []string, kit leanKit) []string {
	out := []string{LeanTag}
	if kit.Superlean {
		out = append(out, SuperleanTag)
	}
	if kit.Chat {
		out = append(out, ChatTag)
	}
	for _, m := range mcp {
		out = append(out, leanMCPTagPrefix+m)
	}
	for _, a := range kit.Agents {
		out = append(out, leanAgentTagPrefix+a)
	}
	for _, sk := range kit.Skills {
		out = append(out, leanSkillTagPrefix+sk)
	}
	// A reviewer is a card the worker launches, so lean_agents grants atrium_launch.
	if len(kit.fileAgents()) > 0 {
		out = append(out, ElevatedTag)
	}
	return out
}

// withoutLeanTags is tags without LeanTag, SuperleanTag, ChatTag and the `atrium:mcp:` marks, for a
// launch that turned lean off. It says whether anything was taken out.
func withoutLeanTags(tags []string) ([]string, bool) {
	out := []string{}
	for _, t := range tags {
		c := strings.TrimSpace(t)
		if c == LeanTag || c == SuperleanTag || c == ChatTag || strings.HasPrefix(c, leanMCPTagPrefix) || strings.HasPrefix(c, leanAgentTagPrefix) ||
			strings.HasPrefix(c, leanSkillTagPrefix) || strings.HasPrefix(c, leanToolTagPrefix) || c == ElevatedTag {
			continue
		}
		out = append(out, t)
	}
	return out, len(out) != len(tags)
}

// withoutSuperleanTag is tags without SuperleanTag, for a launch that says `superlean: false` and keeps lean.
func withoutSuperleanTag(tags []string) []string {
	out := []string{}
	for _, t := range tags {
		if strings.TrimSpace(t) != SuperleanTag {
			out = append(out, t)
		}
	}
	return out
}

// mergeTags is base with add appended, dropping repeats and keeping order.
func mergeTags(base, add []string) []string {
	out := append([]string{}, base...)
	for _, t := range add {
		if !small.HasTag(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func cleanNames(in []string, keepWide bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range in {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] || (isLeanDefault(n) && !(keepWide && n == store.LeanWideServer)) {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// leanArgs rewrites a claude launch's arguments to start lean. userSettings is
// the operator's settings.json, read by the caller, and stopHook is the Stop
// hook command to add when those settings have none.
//
// The harness's own MCP, settings-source and settings flags are taken out and
// replaced, and the lean flags go IN FRONT, so the positional prompt stays last.
//
// kit is the named agents and skills to keep. Non-empty, the Agent tool (agents)
// or the Skill tool (skills) comes out of --disallowedTools and `--plugin-dir`
// carries just those files. See leanPluginDir.
func leanArgs(args []string, userSettings []byte, stopHook string, mcp []string, kit leanKit, gateway string,
	readFile func(string) ([]byte, error), hk *hooks) ([]string, error) {

	var kept, configs []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--mcp-config":
			// Takes one or more values, up to the next flag.
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				configs = append(configs, args[i])
			}
		case "--setting-sources", "--settings":
			i++
		case "--strict-mcp-config":
		default:
			kept = append(kept, args[i])
		}
	}
	servers, err := leanServers(configs, mcp, gateway, kit.Superlean, readFile)
	if err != nil {
		return nil, err
	}
	if kit.Chat {
		servers = chatServers(servers)
	}
	settings, err := leanSettings(userSettings, stopHook, hk)
	if err != nil {
		return nil, err
	}
	pluginDir := ""
	if kit.needsPlugin() {
		if pluginDir, err = leanPluginDir(kit, hk); err != nil {
			return nil, err
		}
	}
	systemPrompt := leanSystemPrompt
	if files := kit.fileAgents(); len(files) > 0 && !kit.Superlean && !kit.Chat && !kit.Interview {
		systemPrompt += leanAgentsPrompt(pluginDir, files)
	}
	if kit.Superlean {
		systemPrompt = superleanSystemPrompt
	}
	if kit.Superlean && kit.Item {
		systemPrompt = superleanItemSystemPrompt
	}
	if kit.Chat {
		systemPrompt = chatSystemPrompt
	}
	if kit.Interview {
		systemPrompt = interviewSystemPrompt
	}
	out := []string{
		"--setting-sources", "project,local",
		"--settings", settings,
		"--strict-mcp-config", "--mcp-config", servers,
		"--disallowedTools", strings.Join(leanDisallowedFor(kit), ","),
		"--append-system-prompt", systemPrompt,
	}
	if kit.Chat && !kit.Interview {
		// Replaces Claude Code's default prompt, which is most of a chat card's first request.
		out[len(out)-2] = "--system-prompt"
	}
	// A caller's own --tools in args wins: two on one command line leave the answer to Claude Code's parser.
	if kit.Superlean && !hasToolsFlag(kept) {
		// One token: a bare `--tools` is variadic and takes the opening prompt after it as one more tool.
		out = append(out, "--tools="+strings.Join(superleanTools(kit), ","))
	}
	if pluginDir != "" {
		out = append(out, "--plugin-dir", pluginDir)
	}
	return append(out, kept...), nil
}

// leanServers is the `--mcp-config` value for a lean launch: the default
// servers and the named extras, taken from the harness's own config files.
//
// A named server that no config holds is REFUSED, the way a model a runner
// cannot take is: a worker told it has a server and started without it finds
// out mid-task.
//
// gateway, when set, names the runner's server that stands in under the key
// `mercurius` for a launch that did not ask for the wide one. It is a NAME,
// never a URL, so atrium never holds a header or a token. An unknown name is
// refused with the names the config has.
func leanServers(configs, extra []string, gateway string, superlean bool, readFile func(string) ([]byte, error)) (string, error) {
	all, err := leanConfigServers(configs, readFile)
	if err != nil {
		return "", err
	}
	keep := map[string]json.RawMessage{}
	for _, name := range leanDefaultServers {
		// Superlean keeps atrium-control and nothing else by default: no mercurius.
		if superlean && name != "atrium-control" {
			continue
		}
		if v, ok := all[name]; ok {
			keep[name] = v
		}
	}
	unknown := func(missing []string) error {
		have := make([]string, 0, len(all))
		for k := range all {
			have = append(have, k)
		}
		sort.Strings(have)
		return fmt.Errorf("no MCP server named %s in this runner's config. it has: %s",
			strings.Join(missing, ", "), strings.Join(have, ", "))
	}
	// Superlean adds no gateway either: it keeps no wide or narrow mercurius unless `mcp` names it.
	if gateway != "" && !superlean {
		wide := false
		for _, name := range extra {
			wide = wide || name == store.LeanWideServer
		}
		v, ok := all[gateway]
		if !ok {
			return "", unknown([]string{gateway})
		}
		if !wide {
			keep[store.LeanWideServer] = v
		}
	}
	var missing []string
	for _, name := range extra {
		v, ok := all[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		keep[name] = v
	}
	if len(missing) > 0 {
		return "", unknown(missing)
	}
	b, err := json.Marshal(map[string]any{"mcpServers": keep})
	return string(b), err
}

// wrapStatusLine rewrites a status line command of the shape `<bash> <script>` to
// `<bash> -c '<script>'`. On sg3 claude draws nothing when bash.exe is handed the script as
// an argument, quoted or not, and draws the full line when bash runs it with -c, which
// executes the script by its shebang. Measured there on Claude Code 2.1.301, see
// docs/runtime/statusline-telemetry.md. Anything else is returned as it came: other
// programs, a command that already has flags, a script path with a space or a shell
// character, a command it cannot read.
func wrapStatusLine(raw json.RawMessage) json.RawMessage {
	var sl map[string]json.RawMessage
	if json.Unmarshal(raw, &sl) != nil {
		return raw
	}
	var cmd string
	if json.Unmarshal(sl["command"], &cmd) != nil {
		return raw
	}
	prog, rest, ok := statusLineToken(strings.TrimSpace(cmd))
	if !ok {
		return raw
	}
	script, rest, ok := statusLineToken(rest)
	if !ok || strings.TrimSpace(rest) != "" || script == "" || strings.ContainsAny(script, " \t'\"$`&|;<>()\\") {
		return raw
	}
	base := strings.ToLower(prog[strings.LastIndexAny(prog, `/\`)+1:])
	if base != "bash" && base != "bash.exe" && base != "sh" && base != "sh.exe" {
		return raw
	}
	if strings.ContainsAny(prog, "\t$`&|;<>()'\"") {
		return raw
	}
	if strings.Contains(prog, " ") {
		prog = `"` + prog + `"`
	}
	b, err := json.Marshal(prog + " -c '" + script + "'")
	if err != nil {
		return raw
	}
	sl["command"] = b
	out, err := json.Marshal(sl)
	if err != nil {
		return raw
	}
	return out
}

// statusLineToken takes the first word of s, bare or in double quotes, and the rest after it.
func statusLineToken(s string) (tok, rest string, ok bool) {
	if s == "" {
		return "", "", false
	}
	if s[0] == '"' {
		end := strings.Index(s[1:], `"`)
		if end < 0 {
			return "", "", false
		}
		return s[1 : end+1], strings.TrimSpace(s[end+2:]), true
	}
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], strings.TrimSpace(s[i:]), true
	}
	return s, "", true
}

// leanContextHooks are the hook events whose output lands in the context.
var leanContextHooks = []string{"SessionStart", "UserPromptSubmit"}

// leanSettings is the `--settings` value for a lean launch, built from the
// operator's settings.json. Unknown keys are dropped, which is the point: the
// output style and the attribution text cost tokens or do nothing for a worker.
//
// THE STATUS LINE IS KEPT (r-001). It costs no model tokens, since it runs
// outside the conversation, and it is what posts a card's context figures to
// atrium (docs/runtime/statusline-telemetry.md). Dropping it left every lean card, and so
// every worker, with no status line and no context size on the board.
func leanSettings(user []byte, stopHook string, hk *hooks) (string, error) {
	doc := map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(user))) > 0 {
		if err := json.Unmarshal(user, &doc); err != nil {
			return "", fmt.Errorf("lean launch could not parse the user settings: %w", err)
		}
	}
	out := map[string]any{
		// Empty attribution: no Co-Authored-By trailer and no reminder about one.
		"attribution": map[string]string{"commit": "", "pr": ""},
	}
	for k, v := range noAgentViewSettings {
		out[k] = v
	}
	for k, v := range claudeconf.RunnerSettings {
		out[k] = v
	}
	for _, k := range []string{"permissions", "env", "model", "effortLevel", "statusLine"} {
		if v, ok := doc[k]; ok {
			out[k] = v
		}
	}
	if raw, ok := out["statusLine"].(json.RawMessage); ok && runtime.GOOS == "windows" {
		out["statusLine"] = wrapStatusLine(raw)
	}
	hooks := map[string]any{}
	if raw, ok := doc["hooks"]; ok {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return "", fmt.Errorf("lean launch could not parse the user hooks: %w", err)
		}
	}
	for _, ev := range leanContextHooks {
		if entries, ok := hooks[ev].([]any); ok {
			if kept := atriumOnly(entries); len(kept) > 0 {
				hooks[ev] = kept
			} else {
				delete(hooks, ev)
			}
		}
	}
	// stopHookCommand is empty exactly when the operator's settings already
	// register atrium's Stop hook, and that one was copied above.
	if stopHook != "" {
		stop, _ := hooks["Stop"].([]any)
		hooks["Stop"] = append(stop, map[string]any{
			"matcher": "",
			"hooks":   []any{map[string]any{"type": "command", "command": stopHook}},
		})
	}
	// The no-poll gate: refuses sleep-and-poll and a backgrounded test. See
	// internal/cli/hook_nopoll.go. It fails open, so a missing binary only loses the nudge.
	if cmd := hk.noPollHookCommand(); cmd != "" {
		pre, _ := hooks["PreToolUse"].([]any)
		hooks["PreToolUse"] = append(pre, map[string]any{
			"matcher": "Bash|PowerShell",
			"hooks":   []any{map[string]any{"type": "command", "command": cmd}},
		})
	}
	// Plain Claude subagents, refused on every card whatever the user's settings hold. See guardhook.go.
	if hk.subagentsHookCommand != nil {
		if cmd := hk.subagentsHookCommand(user); cmd != "" {
			pre, _ := hooks["PreToolUse"].([]any)
			hooks["PreToolUse"] = append(pre, subagentsHookEntry(cmd))
		}
	}
	// The time line, one per prompt, in place of the operator's own prompt hooks that were dropped above.
	if hk.nowHookCommand != nil {
		if cmd := hk.nowHookCommand(); cmd != "" {
			ups, _ := hooks["UserPromptSubmit"].([]any)
			hooks["UserPromptSubmit"] = append(ups, map[string]any{
				"matcher": "",
				"hooks":   []any{map[string]any{"type": "command", "command": cmd}},
			})
		}
	}
	out["hooks"] = hooks
	b, err := json.Marshal(out)
	return string(b), err
}

// nowHookCommand is the command of the UserPromptSubmit hook that prints the `now:` line, or empty when there is no
// binary to run. A variable so a test can say what it wants.
var nowHookCommand = func() string {
	exe := claudeconf.HookExe("")
	if exe == "" {
		return ""
	}
	return exe + " hook --event now"
}

// noPollHookCommand is the command of the no-poll PreToolUse hook, or empty when
// there is no binary to run. A variable so a test can say what it wants.
var noPollHookCommand = func() string {
	exe := claudeconf.HookExe("")
	if exe == "" {
		return ""
	}
	return exe + " hook --event no-poll"
}

// atriumOnly keeps the matcher entries' hooks that are atrium's own reporters.
func atriumOnly(entries []any) []any {
	var out []any
	for _, e := range entries {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		list, _ := m["hooks"].([]any)
		var kept []any
		for _, h := range list {
			hm, _ := h.(map[string]any)
			cmd, _ := hm["command"].(string)
			if isAtriumReporter(cmd) {
				kept = append(kept, h)
			}
		}
		if len(kept) == 0 {
			continue
		}
		c := map[string]any{}
		for k, v := range m {
			c[k] = v
		}
		c["hooks"] = kept
		out = append(out, c)
	}
	return out
}

// isAtriumReporter recognises atrium's own hook commands by their subcommand,
// the same spellings stopHookCommand looks for.
func isAtriumReporter(cmd string) bool {
	for _, sub := range []string{" session --event ", " hook --event ", " turn --event "} {
		if strings.Contains(cmd, sub) {
			return true
		}
	}
	return false
}

// leanEnv is what a lean launch adds to the runner's environment.
func leanEnv(atrium map[string]string) {
	atrium["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
}

// readUserSettings is the operator's settings.json, or nothing when there is none. A file that exists and cannot be
// read is an error, since a lean launch built from nothing would drop the deny rules and the guard. A variable so a
// test can say what it wants.
var readUserSettings = func() ([]byte, error) {
	p, err := claudeconf.UserSettingsPath()
	if err != nil {
		return nil, nil
	}
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("lean launch could not read the user settings %s: %w", p, err)
	}
	return b, nil
}

// leanHooks are the seams of lean cards.
type leanHooks struct {
	readUserSettings func() ([]byte, error)
	userAgentsDir    func() string
	userSkillsDir    func() string
	// leanPluginRoot is where the plugin directories are written: in atrium's own state, set from the database's
	// directory when a daemon starts. Never a worktree, which has to stay clean for the cull.
	leanPluginRoot       string
	noPollHookCommand    func() string
	nowHookCommand       func() string
	stopHookCommand      func() string
	subagentsHookCommand func(user []byte) string
}

func defaultLeanHooks() leanHooks {
	return leanHooks{
		readUserSettings:     readUserSettings,
		userAgentsDir:        userAgentsDir,
		userSkillsDir:        userSkillsDir,
		noPollHookCommand:    noPollHookCommand,
		nowHookCommand:       nowHookCommand,
		stopHookCommand:      stopHookCommand,
		subagentsHookCommand: subagentsHookCommand,
	}
}
