// Package packlayout is where each runner keeps the agents and skills an agent pack installs, and the variables that move them.
package packlayout

import "path/filepath"

// Layout is where one runner reads the operator's agents and skills from, for `atrium room setup`'s agent pack. Measured,
// not assumed:
//
//   - claude reads ~/.claude/agents/*.md and ~/.claude/skills/<name>/SKILL.md. CLAUDE_CONFIG_DIR moves the folder.
//   - gemini (gemini-cli 0.60.0, `Storage.getUserAgentsDir` and `getUserSkillsDir` in its bundle) reads ~/.gemini/agents/*.md
//     and ~/.gemini/skills/<name>/SKILL.md. GEMINI_CLI_HOME moves the folder that holds .gemini.
//   - codex reads ~/.codex/skills/<name>/SKILL.md, and has no markdown agents (its own are TOML in config), so a codex pack is
//     skills alone. CODEX_HOME moves the folder.
type Layout struct {
	// Dir is the runner's folder, forward slashes.
	Dir string
	// Agents and Skills say which of the pack's two kinds of file the runner reads.
	Agents, Skills bool
	// Memory is whether the runner reads a global CLAUDE.md and the files it names, which the pack carries beside the agents.
	Memory bool
}

// For is the layout of a runner's pack, and false for a runner with no pack adapter. Only home and the variables lookup
// answers are read, never the disk.
func For(id, home string, lookup func(string) string) (Layout, bool) {
	switch id {
	case "claude":
		dir := filepath.Join(home, ".claude")
		if d := lookup("CLAUDE_CONFIG_DIR"); d != "" {
			dir = d
		}
		return Layout{Dir: filepath.ToSlash(dir), Agents: true, Skills: true, Memory: true}, true
	case "gemini":
		return Layout{Dir: filepath.ToSlash(GeminiDir(home, lookup)), Agents: true, Skills: true}, true
	case "codex":
		dir := filepath.Join(home, ".codex")
		if d := lookup("CODEX_HOME"); d != "" {
			dir = d
		}
		return Layout{Dir: filepath.ToSlash(dir), Skills: true}, true
	}
	return Layout{}, false
}

// GeminiDir is gemini's own folder, GEMINI_CLI_HOME's .gemini when that is set.
func GeminiDir(home string, lookup func(string) string) string {
	if h := lookup("GEMINI_CLI_HOME"); h != "" {
		return filepath.Join(h, ".gemini")
	}
	return filepath.Join(home, ".gemini")
}
