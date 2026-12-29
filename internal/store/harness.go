package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Harness is a runner atrium knows how to start: claude, codex, ollama, or anything else you add. It is a command line,
// a working directory, an environment, and a way to resume. Nothing about one is special-cased in code.
type Harness struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
	Cmd     string `json:"cmd"`
	// BinPath is an explicit path to this runner's binary on this room, used instead of resolving Cmd against the room
	// process's PATH, which may not have it. Empty means resolve Cmd. See docs/fabric/runner-scoping-design.md.
	BinPath string            `json:"bin_path"`
	Args    []string          `json:"args"`
	Cwd     string            `json:"cwd"`
	Env     map[string]string `json:"env"`
	// LaunchMode is "window" to open a real terminal, or "pty" for atrium to
	// own the process and stream it to the browser.
	LaunchMode string `json:"launch_mode"`
	// ResumeArgs replaces Args when picking a conversation back up. {resume}
	// is substituted with the runner's own session id.
	ResumeArgs []string `json:"resume_args"`
	// ForkArgs replaces ResumeArgs when a clone forks a conversation. {resume} is the original's session id. Empty
	// means this runner has no fork recipe and a clone of its card starts fresh.
	ForkArgs []string `json:"fork_args"`
	// ForkCopy says where the runner keeps a session, so a fork can find it from the clone's folder. "claude" is a
	// transcript under a project folder named for the cwd, copied to the clone's. Empty is a session found by its id
	// from any folder, so nothing is copied.
	ForkCopy string `json:"fork_copy"`
	// PromptArgs are appended to Args to hand the runner an opening instruction. {prompt} is substituted with the text.
	// Empty means this runner cannot take one, and a launch that supplies one is refused.
	PromptArgs []string `json:"prompt_args"`
	// ModelArgs name a model for one launch. {model} is substituted with it. Empty means this runner cannot be asked
	// for one, and a launch that names one is refused, because a session on the wrong model is hard to notice.
	//
	// This is the shape of the argument, never a list of models.
	ModelArgs []string `json:"model_args"`
	// EffortArgs name a thinking effort for one launch, with {effort} where the level goes. The rules are those of
	// ModelArgs.
	EffortArgs []string `json:"effort_args"`
	// AutocompactArgs name the size at which the runner compacts its own context, with {autocompact} where the value
	// goes, in the form the runner reads (claude takes `--autocompact 330k`). Atrium computes the value from the card's
	// context limit, as a backstop behind its own new context. Empty means nothing is passed.
	AutocompactArgs []string `json:"autocompact_args"`
	// ContextLimitK is not read: the hub's context_limits, keyed by harness, decides. Kept so an old row still loads.
	ContextLimitK int `json:"context_limit_k"`
	// ModelEnv and EffortEnv name an environment variable that carries the
	// value, for a runner that takes it that way rather than as a flag. Empty
	// on every seeded row. A runner may map a field by args, by env or both.
	ModelEnv  string `json:"model_env"`
	EffortEnv string `json:"effort_env"`
	// ExitKeys is what to send to ask this runner to exit, in order. A wrong one leaves the process running. They are
	// tokens and not bytes. See ExitBytes.
	ExitKeys []string `json:"exit_keys"`
	// Prepare is a shell command run before the runner starts, whose resulting environment the runner inherits.
	//
	// The runner is not started under that shell, because then atrium would not own its process: exit keys, the
	// liveness check and terminate would fail.
	Prepare string `json:"prepare"`
	// BracketedPaste enables markers for runners that keep the mode on throughout
	// their session. The startup enable sequence can fall out of scrollback, so
	// the board also needs this configuration. Shells use stream detection
	// because they toggle the mode around each prompt.
	BracketedPaste bool `json:"bracketed_paste"`
	// MidTurnInput says this runner reads a line typed while it is mid-turn at
	// its next step, so a message can be typed in without waiting for the turn
	// to end. Off means every message to it waits for the turn to end, as
	// `when: "done"` asks for one. Seeded from `runnerprofile`.
	MidTurnInput bool `json:"mid_turn_input"`
	// QueuesMidTurn says a line typed into this runner mid-turn lands in its own queued-message box and is not
	// read until its next step, so atrium leaves such a line to the runner's hooks and does not type it.
	// Seeded from `runnerprofile`. See saywhen.go.
	QueuesMidTurn bool `json:"queues_mid_turn"`
	// Package is the npm package this runner is installed from, so atrium can ask whether a newer one is published. The
	// installed version is read from the package's own metadata. Empty means do not ask.
	Package string `json:"package"`
	// LoginRead names the reader for this runner's login store, so the room can say when the login is out or about
	// to expire. "claude" and "codex" are the readers there are. Empty means the room reads nothing and says nothing.
	LoginRead string `json:"login_read"`
	// LoginFix is the command a person runs on the room to log this runner in, shown and copied as written.
	LoginFix string `json:"login_fix"`
	// RulesSource names the importer that can read this runner's own
	// permission config. Empty means atrium's JSON is the only exchange format.
	RulesSource string    `json:"rules_source"`
	Notes       string    `json:"notes"`
	Sort        int       `json:"sort"`
	CreatedAt   time.Time `json:"created_at"`
}

// LaunchWindow opens a real terminal window. LaunchPTY has atrium own the
// process instead.
const (
	LaunchWindow = "window"
	LaunchPTY    = "pty"
)

// DefaultHarnesses are seeded once, on first run, and never rewritten, because the operator may have edited them. Only
// claude is enabled.
func DefaultHarnesses() []Harness {
	return []Harness{
		// Use a PTY by default so atrium can attach, terminate, and check liveness.
		// Window mode remains available for runners that need to outlive the daemon.
		//
		// Start Claude without MCP servers to avoid prompts blocking unattended launches.
		// --strict-mcp-config without --mcp-config does this without requiring a file.
		// Atrium communicates through hooks and the CLI. Set the flag in both argument
		// lists because resume_args replaces args.
		{
			ID: "claude", Label: "claude code", Enabled: true, Cmd: "claude",
			LaunchMode: LaunchPTY, Args: []string{"--strict-mcp-config"},
			ResumeArgs:      []string{"--resume", "{resume}", "--strict-mcp-config"},
			ForkArgs:        []string{"--resume", "{resume}", "--fork-session", "--strict-mcp-config"},
			ForkCopy:        "claude",
			ExitKeys:        []string{"ctrl-d", "ctrl-d"},
			PromptArgs:      []string{"{prompt}"},
			ModelArgs:       []string{"--model", "{model}"},
			EffortArgs:      []string{"--effort", "{effort}"},
			AutocompactArgs: []string{"--autocompact", "{autocompact}"},
			RulesSource:     "claude", Sort: 10, BracketedPaste: true, MidTurnInput: true, QueuesMidTurn: true,
			Package:   "@anthropic-ai/claude-code",
			LoginRead: "claude", LoginFix: "claude auth login",
			Notes: "resume needs a session id, which only a runner that reports one can supply",
		},
		{
			// `codex resume <SESSION_ID>` takes the uuid codex puts in `session_id` on every hook payload. It is a
			// subcommand, so `resume_args` is the whole argument list.
			ID: "codex", Label: "codex", Enabled: false, Cmd: "codex",
			LaunchMode: LaunchPTY, Sort: 20, ExitKeys: []string{"ctrl-d"},
			// --no-alt-screen keeps codex in the normal buffer, the only one xterm.js scrolls back.
			Args:       []string{"--no-alt-screen"},
			ResumeArgs: []string{"resume", "--no-alt-screen", "{resume}"},
			// `codex fork <SESSION_ID>` opens a copy of the session. codex finds it by id under
			// $CODEX_HOME/sessions from any folder, so nothing is copied.
			ForkArgs:   []string{"fork", "--no-alt-screen", "{resume}"},
			PromptArgs: []string{"{prompt}"},
			ModelArgs:  []string{"--model", "{model}"},
			// A config override, because codex has no effort flag. The key is
			// in codex-cli 0.156.1.
			EffortArgs:     []string{"-c", "model_reasoning_effort={effort}"},
			BracketedPaste: true, MidTurnInput: true, Package: "@openai/codex",
			LoginRead: "codex", LoginFix: "codex login --device-auth",
			RulesSource: "", Notes: "hooks live in $CODEX_HOME/hooks.json, not in atrium's " +
				"settings, and codex will not run one it has not been shown once",
		},
		{
			ID: "ollama", Label: "ollama", Enabled: false, Cmd: "ollama",
			Args: []string{"run", "llama3"}, LaunchMode: LaunchPTY, Sort: 30,
			ExitKeys: []string{"ctrl-d"},
			Notes:    "set the model in args. ollama has no permission config to import",
		},
		// There is no `shell` runner. A shell belongs to the machine: the `shell_command` setting, else
		// internal/shellpick, read each time one is opened. See shellFor in internal/daemon/shell.go.
	}
}

func (s *Store) scanHarness(sc interface{ Scan(...any) error }) (*Harness, error) {
	var (
		h                                      Harness
		args, env, resume, exit, prompt, model string
		effort, autocompact, fork              string
		created                                string
		enabled                                int
		bracketed, midTurn, queuesMid          int
	)
	if err := sc.Scan(&h.ID, &h.Label, &enabled, &h.Cmd, &args, &h.Cwd, &env,
		&h.LaunchMode, &resume, &exit, &h.Prepare, &h.RulesSource, &h.Notes,
		&h.Sort, &created, &prompt, &model, &bracketed, &h.Package, &h.BinPath, &midTurn,
		&effort, &h.ModelEnv, &h.EffortEnv, &autocompact, &h.ContextLimitK, &queuesMid, &fork, &h.ForkCopy,
		&h.LoginRead, &h.LoginFix); err != nil {
		return nil, err
	}
	h.Enabled = enabled != 0
	h.BracketedPaste = bracketed != 0
	h.MidTurnInput = midTurn != 0
	h.QueuesMidTurn = queuesMid != 0
	if err := json.Unmarshal([]byte(orDefault(args, "[]")), &h.Args); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(resume, "[]")), &h.ResumeArgs); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(fork, "[]")), &h.ForkArgs); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(prompt, "[]")), &h.PromptArgs); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(model, "[]")), &h.ModelArgs); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(effort, "[]")), &h.EffortArgs); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(autocompact, "[]")), &h.AutocompactArgs); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(exit, "[]")), &h.ExitKeys); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(orDefault(env, "{}")), &h.Env); err != nil {
		return nil, err
	}
	var err error
	if h.CreatedAt, err = parseTS(created); err != nil {
		return nil, err
	}
	return &h, nil
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

const harnessColumns = `id, label, enabled, cmd, args, cwd, env, launch_mode,
	resume_args, exit_keys, prepare, rules_source, notes, sort, created_at, prompt_args,
	model_args, bracketed_paste, package, bin_path, mid_turn_input,
	effort_args, model_env, effort_env, autocompact_args, context_limit_k, queues_mid_turn, fork_args, fork_copy,
	login_read, login_fix`

// Harnesses lists every configured runner.
func (s *Store) Harnesses() ([]*Harness, error) {
	var out []*Harness
	err := s.guard(func() error {
		out = nil
		rows, err := s.db.Query(`SELECT ` + harnessColumns + ` FROM harness ORDER BY sort ASC, id ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			h, err := s.scanHarness(rows)
			if err != nil {
				return err
			}
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, err
}

// Harness returns one runner by id.
func (s *Store) Harness(id string) (*Harness, error) {
	if h, ok := s.memo.runner(id); ok {
		return h, nil
	}
	var h *Harness
	err := s.guard(func() error {
		row := s.db.QueryRow(`SELECT `+harnessColumns+` FROM harness WHERE id = ?`, id)
		got, err := s.scanHarness(row)
		if err != nil {
			return err
		}
		h = got
		return nil
	})
	if err == nil {
		s.memo.keepRunner(id, h)
	}
	return h, err
}

// SaveHarness creates or replaces a runner.
func (s *Store) SaveHarness(h Harness) (*Harness, error) {
	defer s.memo.drop()
	h.ID = strings.TrimSpace(h.ID)
	if h.ID == "" {
		return nil, errors.New("a harness needs an id")
	}
	if strings.TrimSpace(h.Cmd) == "" {
		return nil, errors.New("a harness needs a command to run")
	}
	if h.LaunchMode != LaunchWindow && h.LaunchMode != LaunchPTY {
		h.LaunchMode = LaunchWindow
	}
	if h.Label == "" {
		h.Label = h.ID
	}
	args, err := json.Marshal(orEmptySlice(h.Args))
	if err != nil {
		return nil, err
	}
	resume, err := json.Marshal(orEmptySlice(h.ResumeArgs))
	if err != nil {
		return nil, err
	}
	if err := CheckContextLimitK(h.ContextLimitK); err != nil {
		return nil, err
	}
	exit, err := json.Marshal(orEmptySlice(h.ExitKeys))
	if err != nil {
		return nil, err
	}
	prompt, err := json.Marshal(orEmptySlice(h.PromptArgs))
	if err != nil {
		return nil, err
	}
	model, err := json.Marshal(orEmptySlice(h.ModelArgs))
	if err != nil {
		return nil, err
	}
	effort, err := json.Marshal(orEmptySlice(h.EffortArgs))
	if err != nil {
		return nil, err
	}
	autocompact, err := json.Marshal(orEmptySlice(h.AutocompactArgs))
	if err != nil {
		return nil, err
	}
	fork, err := json.Marshal(orEmptySlice(h.ForkArgs))
	if err != nil {
		return nil, err
	}
	if h.Env == nil {
		h.Env = map[string]string{}
	}
	env, err := json.Marshal(h.Env)
	if err != nil {
		return nil, err
	}

	err = s.guard(func() error {
		existing, err := s.db.Query(`SELECT created_at FROM harness WHERE id = ?`, h.ID)
		if err != nil {
			return err
		}
		created := ts(s.now())
		if existing.Next() {
			if err := existing.Scan(&created); err != nil {
				existing.Close()
				return err
			}
		}
		existing.Close()

		enabled := 0
		if h.Enabled {
			enabled = 1
		}
		bracketed := 0
		if h.BracketedPaste {
			bracketed = 1
		}
		midTurn := 0
		if h.MidTurnInput {
			midTurn = 1
		}
		queuesMid := 0
		if h.QueuesMidTurn {
			queuesMid = 1
		}
		_, err = s.db.Exec(`INSERT INTO harness (`+harnessColumns+`)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET
				label = excluded.label, enabled = excluded.enabled, cmd = excluded.cmd,
				args = excluded.args, cwd = excluded.cwd, env = excluded.env,
				launch_mode = excluded.launch_mode, resume_args = excluded.resume_args,
				exit_keys = excluded.exit_keys, prepare = excluded.prepare,
				rules_source = excluded.rules_source, notes = excluded.notes,
				sort = excluded.sort, prompt_args = excluded.prompt_args,
				model_args = excluded.model_args,
				bracketed_paste = excluded.bracketed_paste,
				package = excluded.package, bin_path = excluded.bin_path,
				mid_turn_input = excluded.mid_turn_input,
				effort_args = excluded.effort_args, model_env = excluded.model_env,
				effort_env = excluded.effort_env,
				autocompact_args = excluded.autocompact_args,
				context_limit_k = excluded.context_limit_k,
				queues_mid_turn = excluded.queues_mid_turn,
				fork_args = excluded.fork_args, fork_copy = excluded.fork_copy,
				login_read = excluded.login_read, login_fix = excluded.login_fix`,
			h.ID, h.Label, enabled, h.Cmd, string(args), h.Cwd, string(env),
			h.LaunchMode, string(resume), string(exit), h.Prepare,
			h.RulesSource, h.Notes, h.Sort, created, string(prompt), string(model),
			bracketed, strings.TrimSpace(h.Package), strings.TrimSpace(h.BinPath), midTurn,
			string(effort), strings.TrimSpace(h.ModelEnv), strings.TrimSpace(h.EffortEnv), string(autocompact),
			h.ContextLimitK, queuesMid, string(fork), strings.TrimSpace(h.ForkCopy),
			strings.TrimSpace(h.LoginRead), strings.TrimSpace(h.LoginFix))
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Harness(h.ID)
}

// ExitBytes turns the configured exit tokens into what to write to a terminal. A token is a control key by name or
// literal text to type.
//
// It returns one entry per token, because claude needs two separate control-d presses and not one write of both.
func (h *Harness) ExitBytes() [][]byte {
	var out [][]byte
	for _, k := range h.ExitKeys {
		key := strings.ToLower(strings.TrimSpace(k))
		switch key {
		case "":
			continue
		case "enter", "return", "cr":
			out = append(out, []byte("\r"))
		case "ctrl-c", "^c":
			out = append(out, []byte{0x03})
		case "ctrl-d", "^d", "eof":
			out = append(out, []byte{0x04})
		case "ctrl-z", "^z":
			out = append(out, []byte{0x1a})
		case "esc", "escape":
			out = append(out, []byte{0x1b})
		default:
			// Literal text. A shell's `exit` needs a newline after it, and
			// expecting the operator to add "enter" as a second token would be
			// a rule they discover by it not working.
			out = append(out, []byte(k+"\r"))
		}
	}
	return out
}

// Exe is the command to actually run: the explicit BinPath when set, otherwise
// Cmd for the caller to resolve against PATH. An explicit path is used verbatim,
// which is what lets a runner start on a room where its binary is installed but
// not on the room process PATH. See docs/fabric/runner-scoping-design.md.
func (h *Harness) Exe() string {
	if p := strings.TrimSpace(h.BinPath); p != "" {
		return p
	}
	return h.Cmd
}

func orEmptySlice(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// DeleteHarness removes a runner.
func (s *Store) DeleteHarness(id string) error {
	defer s.memo.drop()
	return s.guard(func() error {
		_, err := s.db.Exec(`DELETE FROM harness WHERE id = ?`, id)
		return err
	})
}

// SeedHarnesses inserts the defaults, leaving any the operator already has
// alone. Run on every open so a new default appears without wiping edits.
func (s *Store) SeedHarnesses() error {
	for _, h := range DefaultHarnesses() {
		var existing string
		err := s.db.QueryRow(`SELECT id FROM harness WHERE id = ?`, h.ID).Scan(&existing)
		if err == nil {
			continue
		}
		if err != sql.ErrNoRows {
			return err
		}
		if _, err := s.SaveHarness(h); err != nil {
			return err
		}
	}
	return nil
}
