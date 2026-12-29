package api

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/claudeconf"
	"github.com/dovholuknf/atrium/internal/base/userenv"
	"github.com/dovholuknf/atrium/internal/runnersetup"
	"github.com/dovholuknf/atrium/internal/store"
)

// Finding out which runners this machine has, by the same PATH lookup launching uses.

// harnessView is a configured runner plus whether its command is really there.
type harnessView struct {
	*store.Harness
	// Found is the resolved path of Cmd, or "" when it is not on PATH.
	Found string `json:"found"`
	// Setup is what stops this runner working where atrium launches it, for a
	// runner with an adapter. See internal/runnersetup.
	Setup *runnersetup.Report `json:"setup,omitempty"`
}

// candidate is a runner this machine has that is not configured to use it.
type candidate struct {
	// ID and Label are what the row would be called.
	ID    string `json:"id"`
	Label string `json:"label"`
	Cmd   string `json:"cmd"`
	Found string `json:"found"`
	// Filled in only where the invocation is known: a guessed flag makes a runner that fails on first use.
	Args       []string `json:"args"`
	ResumeArgs []string `json:"resume_args"`
	ForkArgs   []string `json:"fork_args"`
	// ExitKeys is how this runner is asked to quit. Known for the ones here,
	// since it is the same everywhere the tool runs.
	ExitKeys []string `json:"exit_keys"`
	// Confirm is what still needs a human, or "" when nothing does.
	Confirm string `json:"confirm"`
}

// knownRunners are the command names worth probing for.
var knownRunners = []candidate{
	{
		ID: "claude", Label: "claude code", Cmd: "claude",
		// Disable MCP servers so connection prompts cannot block unattended launches.
		// See DefaultHarnesses.
		Args:       []string{"--strict-mcp-config"},
		ResumeArgs: []string{"--resume", "{resume}", "--strict-mcp-config"},
		ForkArgs:   []string{"--resume", "{resume}", "--fork-session", "--strict-mcp-config"},
		ExitKeys:   []string{"ctrl-d", "ctrl-d"},
	},
	{
		ID: "opencode", Label: "opencode", Cmd: "opencode",
		ResumeArgs: []string{"--session", "{resume}"},
		ForkArgs:   []string{"--session", "{resume}", "--fork"},
		ExitKeys:   []string{"ctrl-d"},
		Confirm: "opencode resumes with --session and forks with --session --fork, from its documentation and " +
			"not yet tried on this machine. it finds a session by id, so a fork copies nothing.",
	},
	{
		ID: "crush", Label: "crush", Cmd: "crush",
		ExitKeys: []string{"ctrl-c"},
		Confirm:  "crush needs a provider set in its own config before a card can do anything. resume is not wired here.",
	},
	{
		ID: "qwen", Label: "qwen code", Cmd: "qwen",
		ExitKeys: []string{"ctrl-d", "ctrl-d"},
		Confirm:  "qwen needs a provider set in ~/.qwen/settings.json before a card can do anything. resume is not wired here.",
	},
	{
		ID: "codex", Label: "codex", Cmd: "codex",
		ExitKeys: []string{"ctrl-d"},
		Confirm: "codex takes no arguments to open interactively. its resume flag is not " +
			"known here, so picking a conversation back up needs that filled in.",
	},
	{
		ID: "ollama", Label: "ollama", Cmd: "ollama",
		Args: []string{"run"}, ExitKeys: []string{"ctrl-d"},
		Confirm: "ollama needs a model after run, and has no concept of resuming a " +
			"conversation, so a paused ollama card starts fresh.",
	},
	{
		ID: "aider", Label: "aider", Cmd: "aider",
		Confirm: "aider's arguments depend on how you use it, so nothing is assumed, " +
			"including how it wants to be asked to exit.",
	},
	{
		ID: "shell", Label: "a shell", Cmd: shellName(),
		ExitKeys: []string{"exit"},
		Confirm: "a bare shell reports nothing about itself, so its card shows the " +
			"terminal and nothing else.",
	},
}

// LookPath resolves a command the way launching will. Empty when it is not there.
func LookPath(cmd string) string {
	if strings.TrimSpace(cmd) == "" {
		return ""
	}
	p, err := userenv.LookPath(cmd)
	if err != nil {
		return ""
	}
	return filepath.ToSlash(p)
}

// RunnerFound is where a runner's binary is on this machine, or "". An explicit BinPath is checked directly, so one off
// PATH still counts.
func RunnerFound(h *store.Harness) string {
	if p := strings.TrimSpace(h.BinPath); p != "" {
		return LookPath(p)
	}
	return LookPath(h.Cmd)
}

// DefaultRunner is the runner to start when none was named: claude when on and found, else the first one on and found.
// looked is every enabled id, for the refusal.
func DefaultRunner(hs []*store.Harness, found func(*store.Harness) string) (id string, looked []string) {
	for _, h := range hs {
		if h.Enabled && h.ID == "claude" && found(h) != "" {
			return h.ID, nil
		}
	}
	for _, h := range hs {
		if !h.Enabled {
			continue
		}
		if found(h) != "" {
			return h.ID, nil
		}
		looked = append(looked, h.ID)
	}
	return "", looked
}

// RunnersOff are the runners found on PATH but turned off, which a fresh room's codex is.
func RunnersOff(hs []*store.Harness, found func(*store.Harness) string) []string {
	var off []string
	for _, h := range hs {
		if !h.Enabled && found(h) != "" {
			off = append(off, h.ID)
		}
	}
	return off
}

// NoRunnerFound is the refusal when DefaultRunner found none on the room called where.
func NoRunnerFound(looked []string, where string, off ...string) string {
	msg := "no runner is installed and turned on on " + where
	if len(looked) > 0 {
		msg = "no runner was named and none of " + strings.Join(looked, ", ") + " was found on PATH on " + where +
			". install one or name another"
	}
	if len(off) > 0 {
		msg += ". " + strings.Join(off, ", ") + " is on PATH but turned off: turn it on in the board's runner settings"
	}
	return msg
}

// listHarnesses returns the configured runners, whether each is on this machine, and the model names typed before.
// Atrium holds no list of models: one written here ships wrong.
func (s *Server) listHarnesses(w http.ResponseWriter, r *http.Request) {
	hs, err := s.st.Harnesses()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]harnessView, 0, len(hs))
	for _, h := range hs {
		v := harnessView{Harness: h, Found: RunnerFound(h)}
		if a := runnersetup.For(h); a != nil {
			rep := runnersetup.Inspect(a, s.setupEnv(h, v.Found))
			v.Setup = &rep
		}
		out = append(out, v)
	}
	models, err := s.st.ModelsUsed()
	if err != nil {
		s.fail(w, err)
		return
	}
	// The operator's own picker, read from the settings file Claude Code reads. See internal/base/claudeconf/models.go.
	writeJSON(w, http.StatusOK, map[string]any{
		"harnesses": out, "models": models, "model_picker": claudeconf.Models(),
	})
}

// discoverRunners reports runners on PATH that have no row yet.
func (s *Server) discoverRunners(w http.ResponseWriter, r *http.Request) {
	hs, err := s.st.Harnesses()
	if err != nil {
		s.fail(w, err)
		return
	}
	// Matched on the command as well as the id, since another row may run the same binary.
	haveID := map[string]bool{}
	haveCmd := map[string]bool{}
	for _, h := range hs {
		haveID[strings.ToLower(h.ID)] = true
		if h.Cmd != "" {
			haveCmd[strings.ToLower(filepath.Base(h.Cmd))] = true
		}
	}

	found := make([]candidate, 0, len(knownRunners))
	for _, c := range knownRunners {
		if haveID[strings.ToLower(c.ID)] || haveCmd[strings.ToLower(c.Cmd)] {
			continue
		}
		if p := LookPath(c.Cmd); p != "" {
			c.Found = p
			found = append(found, c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": found})
}
