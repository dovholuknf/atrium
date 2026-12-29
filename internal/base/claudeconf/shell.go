package claudeconf

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Which shell Claude Code runs a hook command in.
//
// On Windows that is Git Bash. Without it every tool call is blocked unless the hook entry says `"shell":
// "powershell"`. So the installer looks for Git Bash where Claude Code does, in this order:
//
//  1. CLAUDE_CODE_GIT_BASH_PATH, when it names a file.
//  2. git.exe on PATH: its folder's sibling, ..\bin\bash.exe.
//  3. C:\Program Files\Git\bin\bash.exe.
//
// A bash.exe on PATH does not count: the one in C:\Windows\System32 is WSL's launcher.

// gitBashEnv is the override Claude Code reads for the bash.exe it should use.
const gitBashEnv = "CLAUDE_CODE_GIT_BASH_PATH"

// powershellShell is the value of the `shell` key.
const powershellShell = "powershell"

// GitBashFound reports whether Claude Code would find a bash.exe on this
// machine. It is the real probe, and Target.NeedsPowerShell is the seam tests
// use to stand in for it.
func GitBashFound() bool {
	return findGitBash(os.Getenv, exec.LookPath, fileExists) != ""
}

// findGitBash is GitBashFound with its three inputs passed in. It returns the
// bash.exe it found, or empty.
func findGitBash(getenv func(string) string, lookPath func(string) (string, error), exists func(string) bool) string {
	if p := strings.TrimSpace(getenv(gitBashEnv)); p != "" && exists(p) {
		return p
	}
	if git, err := lookPath("git.exe"); err == nil && git != "" {
		p := filepath.Join(filepath.Dir(git), "..", "bin", "bash.exe")
		if exists(p) {
			return filepath.Clean(p)
		}
	}
	for _, root := range []string{getenv("ProgramFiles"), `C:\Program Files`} {
		if root == "" {
			continue
		}
		if p := filepath.Join(root, "Git", "bin", "bash.exe"); exists(p) {
			return p
		}
	}
	return ""
}

// GitBash is the bash.exe a room runs a script with: where Claude Code looks, then a Git atrium installed itself.
// Empty when there is none, and never a bash.exe that is only on PATH.
func GitBash() string {
	if p := findGitBash(os.Getenv, exec.LookPath, fileExists); p != "" {
		return p
	}
	var tools []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		tools = append(tools, filepath.Join(home, ".local", "share", "atrium-tools", "git", "bin", "bash.exe"))
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		tools = append(tools, filepath.Join(la, "atrium-tools", "git", "bin", "bash.exe"))
	}
	for _, p := range tools {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// needsPowerShell says whether hook entries for this target carry
// `"shell": "powershell"`. Only claude, only on Windows, only without bash.
func needsPowerShell(t Target) bool {
	if t.ID != Claude.ID {
		return false
	}
	if t.NeedsPowerShell != nil {
		return t.NeedsPowerShell()
	}
	return runtime.GOOS == "windows" && !GitBashFound()
}
