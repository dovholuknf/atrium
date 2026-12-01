package cli

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dovholuknf/atrium/internal/guard"
)

// guardRunsSilently says whether Claude Code would have run the original command with no prompt, so a rewrite of it
// may too: a mode that prompts for no command, or an allow rule in the settings files that matches it with no deny or
// ask rule that might. Anything it cannot read for certain answers no, which only costs a prompt.
func guardRunsSilently(in guard.Input, env guard.Env) bool {
	switch in.PermissionMode {
	case "bypassPermissions", "auto":
		return true
	}
	tool := in.ToolName
	cmd := strings.TrimSpace(in.ToolInput.Command)
	shell := "bash"
	if strings.EqualFold(tool, "PowerShell") {
		shell = "pwsh"
	}
	s := guard.Parse(cmd, shell, "", env)
	// Claude Code checks each part of a compound command, so only a rule for every command allows one.
	single := len(s.Chain) == 1 && s.Chain[0].Cmd != nil
	allowed := false
	for _, path := range guardSettingsPaths(in, env) {
		raw, err := env.ReadFile(path)
		if err != nil {
			continue
		}
		var sf struct {
			Permissions struct {
				Allow []string `json:"allow"`
				Deny  []string `json:"deny"`
				Ask   []string `json:"ask"`
			} `json:"permissions"`
		}
		if json.Unmarshal(raw, &sf) != nil {
			return false
		}
		for _, r := range append(sf.Permissions.Deny, sf.Permissions.Ask...) {
			if p, all, ok := guardRuleFor(r, tool); ok && (all || !single || guardRuleMatches(p, cmd)) {
				return false
			}
		}
		for _, r := range sf.Permissions.Allow {
			if p, all, ok := guardRuleFor(r, tool); ok && (all || single && guardRuleMatches(p, cmd)) {
				allowed = true
			}
		}
	}
	return allowed
}

// guardSettingsPaths are the settings files Claude Code reads permissions from: managed, user, project, local.
func guardSettingsPaths(in guard.Input, env guard.Env) []string {
	out := []string{
		"C:/Program Files/ClaudeCode/managed-settings.json",
		"/Library/Application Support/ClaudeCode/managed-settings.json",
		"/etc/claude-code/managed-settings.json",
	}
	user := env.Getenv("CLAUDE_CONFIG_DIR")
	if user == "" {
		home := env.Getenv("USERPROFILE")
		if home == "" {
			home = env.Getenv("HOME")
		}
		if home != "" {
			user = filepath.Join(home, ".claude")
		}
	}
	if user != "" {
		out = append(out, filepath.Join(user, "settings.json"))
	}
	project := env.Getenv("CLAUDE_PROJECT_DIR")
	if project == "" {
		project = in.CWD
	}
	if project != "" {
		out = append(out, filepath.Join(project, ".claude", "settings.json"), filepath.Join(project, ".claude", "settings.local.json"))
	}
	return out
}

// guardRuleFor reads a permission rule for tool: its pattern, or all when it names the tool alone.
func guardRuleFor(raw, tool string) (pattern string, all, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == tool {
		return "", true, true
	}
	if !strings.HasPrefix(raw, tool+"(") || !strings.HasSuffix(raw, ")") {
		return "", false, false
	}
	p := strings.TrimSpace(raw[len(tool)+1 : len(raw)-1])
	return p, p == "" || p == "*", true
}

// guardRuleMatches is Claude Code's command pattern: `prefix:*` is the prefix as whole words, a `*` matches anything,
// and anything else is the whole command.
func guardRuleMatches(p, cmd string) bool {
	if prefix, ok := strings.CutSuffix(p, ":*"); ok {
		return cmd == prefix || strings.HasPrefix(cmd, prefix+" ")
	}
	if !strings.Contains(p, "*") {
		return cmd == p
	}
	parts := strings.Split(p, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	re, err := regexp.Compile(`^(?s:` + strings.Join(parts, ".*") + `)$`)
	return err == nil && re.MatchString(cmd)
}
