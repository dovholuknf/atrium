package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/claudeconf"
	"github.com/dovholuknf/atrium/internal/small"
)

// A lean launch may keep the Agent tool and a NAMED list of the operator's
// agents (`lean_agents`), and the Skill tool and a named list of skills
// (`lean_skills`), so a lean review manager can start the reviewers it exists to
// run. Everything else lean drops stays dropped.

// leanAgentTagPrefix and leanSkillTagPrefix mark each named agent and skill a
// lean card asked to keep, as `atrium:agent:<name>` and `atrium:skill:<name>`.
// Tags, like `atrium:mcp:`, so a restart, a resume and the keep-alive fork come
// back with the same lists and no column is needed.
const (
	leanAgentTagPrefix = "atrium:agent:"
	leanSkillTagPrefix = "atrium:skill:"
	// leanToolTagPrefix is the Skill or Agent tool granted by atrium_need with no file named, as `atrium:tool:Skill`.
	leanToolTagPrefix = "atrium:tool:"
)

// leanPluginName is the session-only plugin the named files ride in. Claude Code
// namespaces a plugin's agents and skills, so they are started as
// `atrium:<name>`.
const leanPluginName = "atrium"

// leanKit is what a lean launch keeps beyond the default: the operator's agents
// and skills, by name.
type leanKit struct {
	Agents, Skills []string
	// Interview swaps the worker's system prompt for the interviewer's. It is not a kit: empty() ignores it.
	Interview bool
	// Superlean cuts the tool list, mercurius and the worker prompt further. Not a kit: empty() ignores it.
	Superlean bool
	// Item is an isolated item worker, which has no atrium_say. Not a kit: empty() ignores it.
	Item bool
	// Chat starts with no built-in tools, and only the built-ins granted in Tools. Not a kit: empty() ignores it.
	Chat bool
	// Tools is the Skill or Agent tool granted with no file named. Not a kit: empty() ignores it.
	Tools []string
}

func (k leanKit) empty() bool { return len(k.Agents) == 0 && len(k.Skills) == 0 }

// nameRE is what a `lean_agents` or `lean_skills` name may be. It is a file or
// directory name under the operator's ~/.claude, so no separator or dot-dot gets
// through.
var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// The operator's definitions. Variables so a test can say where.
var (
	userAgentsDir = func() string { return userClaudeSub("agents") }
	userSkillsDir = func() string { return userClaudeSub("skills") }
)

func userClaudeSub(sub string) string {
	dir, err := claudeconf.ConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, sub)
}

// cleanKitNames is names trimmed, without blanks and repeats, sorted.
func cleanKitNames(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range in {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// withoutKitTags is tags without the agent and skill marks, for a launch that
// names new lists.
func withoutKitTags(tags []string) []string {
	out := []string{}
	for _, t := range tags {
		c := strings.TrimSpace(t)
		if !strings.HasPrefix(c, leanAgentTagPrefix) && !strings.HasPrefix(c, leanSkillTagPrefix) {
			out = append(out, t)
		}
	}
	return out
}

// builtinAgents are the agent types Claude Code ships. The Agent tool offers them
// next to the plugin's, so keeping the tool for `lean_agents` would let a worker
// start any of them. A lean_agents name that is one of these is the built-in, not a
// file in ~/.claude/agents, and it is the one way to allow it.
var builtinAgents = []string{"Explore", "Plan", "general-purpose", "statusline-setup", "claude-code-guide"}

func isBuiltinAgent(name string) bool {
	for _, b := range builtinAgents {
		if name == b {
			return true
		}
	}
	return false
}

// fileAgents is the kit's agents that are files in ~/.claude/agents.
func (k leanKit) fileAgents() []string {
	var out []string
	for _, a := range k.Agents {
		if !isBuiltinAgent(a) {
			out = append(out, a)
		}
	}
	return out
}

// needsPlugin says whether the session-only plugin has anything to carry.
func (k leanKit) needsPlugin() bool { return len(k.fileAgents()) > 0 || len(k.Skills) > 0 }

// leanDisallowedFor is leanDisallowed, less the Agent tool (and its old name,
// Task) for a granted tool:Agent, and less Skill for a launch that names skills.
// lean_agents never keeps Agent: a reviewer is a card the worker launches.
func leanDisallowedFor(k leanKit) []string {
	var out []string
	for _, t := range leanDisallowed {
		if (t == "Agent" || t == "Task") && small.HasTag(k.Tools, "Agent") {
			continue
		}
		if t == "Skill" && (len(k.Skills) > 0 || small.HasTag(k.Tools, "Skill")) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// leanAgentsPrompt tells a worker where its lean_agents definitions are. It has no Agent tool, so a reviewer is a
// card: atrium_launch with that file's text as the brief, visible on the board and in history.
func leanAgentsPrompt(dir string, names []string) string {
	var b strings.Builder
	b.WriteString("\nlean_agents gave you these agent definitions. To run one, read the file and atrium_launch a card with its text as the brief plus the task. Do not run one for a check you can do yourself:")
	for _, n := range names {
		b.WriteString("\n  " + filepath.ToSlash(filepath.Join(dir, "agents", n+".md")))
	}
	return b.String()
}

// leanPluginDir writes the session-only plugin for kit and returns its
// directory, for `--plugin-dir`.
//
// THE MECHANISM. Claude Code loads agents and skills from the user source, which
// lean cuts with `--setting-sources project,local`. `--agents` takes them inline
// only, and the real agents are tens of KB where a Windows command line takes
// 32 KB in all. `--plugin-dir` loads a directory for one session, so the named
// files are copied into one, byte for byte and following links, and nothing else
// of ~/.claude comes with them. The price is the namespace: a plugin's agents
// and skills are `atrium:<name>`.
//
// The directory is named by a hash of what it holds and is written once. Two
// cards with the same kit share one, and a live session's directory is never
// rewritten under it. A restart, a resume and the keep-alive fork all come here
// again from the card's tags and find or rebuild it.
//
// A name with no file is REFUSED, like a missing MCP server: a review manager
// told it has reviewers and started without them finds out mid-task.
func leanPluginDir(k leanKit, hk *hooks) (string, error) {
	if hk.leanPluginRoot == "" {
		return "", fmt.Errorf("atrium has no state directory to write the lean plugin in")
	}
	files := map[string][]byte{
		".claude-plugin/plugin.json": []byte(`{"name":"` + leanPluginName +
			`","description":"named agents and skills for a lean atrium session","version":"1.0.0"}` + "\n"),
	}
	var missing []string
	for _, name := range k.fileAgents() {
		if !nameRE.MatchString(name) {
			return "", fmt.Errorf("lean_agents name %q is not an agent's file name", name)
		}
		b, err := os.ReadFile(filepath.Join(hk.userAgentsDir(), name+".md"))
		if err != nil {
			missing = append(missing, "agent "+name)
			continue
		}
		files["agents/"+name+".md"] = b
	}
	for _, name := range k.Skills {
		if !nameRE.MatchString(name) {
			return "", fmt.Errorf("lean_skills name %q is not a skill's directory name", name)
		}
		if err := readTree(filepath.Join(hk.userSkillsDir(), name), "skills/"+name, files); err != nil {
			missing = append(missing, "skill "+name)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("no %s in %s or %s. lean_agents names a file there without .md, lean_skills a directory",
			strings.Join(missing, ", no "), hk.userAgentsDir(), hk.userSkillsDir())
	}
	dir := filepath.Join(hk.leanPluginRoot, pluginHash(files))
	manifest := filepath.Join(dir, ".claude-plugin", "plugin.json")
	if _, err := os.Stat(manifest); err == nil {
		return dir, nil
	}
	if err := os.MkdirAll(hk.leanPluginRoot, 0o755); err != nil {
		return "", fmt.Errorf("could not write the lean plugin: %w", err)
	}
	tmp, err := os.MkdirTemp(hk.leanPluginRoot, "tmp-")
	if err != nil {
		return "", fmt.Errorf("could not write the lean plugin: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for rel, b := range files {
		p := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return "", err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		// Another launch wrote the same directory first, which holds the same bytes.
		if _, serr := os.Stat(manifest); serr != nil {
			return "", fmt.Errorf("could not write the lean plugin: %w", err)
		}
	}
	return dir, nil
}

// readTree reads every file under src into files, under rel, following links.
// A skill is a directory with a SKILL.md, so the top of one without it is an error.
func readTree(src, rel string, files map[string][]byte) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", src)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(src, e.Name())
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			if err := readTree(p, path.Join(rel, e.Name()), files); err != nil {
				return err
			}
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[path.Join(rel, e.Name())] = b
	}
	if _, ok := files[path.Join(rel, "SKILL.md")]; !ok && strings.Count(rel, "/") == 1 {
		return fmt.Errorf("%s has no SKILL.md", src)
	}
	return nil
}

// pluginHash names a plugin directory by its contents.
func pluginHash(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(files[n]))
		h.Write(files[n])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
