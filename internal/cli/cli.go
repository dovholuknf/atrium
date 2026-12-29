// Package cli wires the cobra subcommands.
package cli

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/base/rolebin"
	"github.com/dovholuknf/atrium/internal/daemon"
)

// errAlreadySaid marks a failure the command has already explained, so cobra does not print it again under twenty lines
// of usage.
var errAlreadySaid = errors.New("already reported")

// alreadySaid tags an error as already printed. Its text is for tests and callers, not the terminal.
func alreadySaid(format string, a ...any) error {
	return fmt.Errorf("%s: %w", fmt.Sprintf(format, a...), errAlreadySaid)
}

// speaksForItself wraps a RunE that may return an already-reported error. Cobra reads the Silence fields after RunE
// returns, so this silences only that failure.
func speaksForItself(run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		err := run(cmd, args)
		if errors.Is(err, errAlreadySaid) {
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
		}
		return err
	}
}

// Execute runs the cobra root. Returns the exit code.
func Execute() int {
	if code, ok := runAsService(os.Args[1:]); ok {
		return code
	}
	return run(os.Args[1:])
}

// run is Execute for any argument list, so a test can run the exact command a
// hooks file holds through the same exit-code rule.
func run(args []string) int {
	return runRoot(newRoot(), args)
}

// runRoot is run for any root.
func runRoot(root *cobra.Command, args []string) int {
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	if err == nil {
		return 0
	}
	// A runner shows a non-zero hook as failed, or blocks the call, so the session goes on whatever was wrong.
	if isRunnerHook(cmd) {
		return 0
	}
	// A command that ends with a code of its own (room setup's 13 and 3) has said why already.
	var ec exitCodeError
	if errors.As(err, &ec) {
		return ec.Code
	}
	// Still a failure, still exit 1. The command said why already.
	if !errors.Is(err, errAlreadySaid) {
		fmt.Fprintln(root.ErrOrStderr(), root.Name()+":", err)
	}
	return 1
}

// runnerHook marks a subcommand a runner's hooks file runs. See isRunnerHook.
const runnerHook = "atrium/runner-hook"

// isRunnerHook reports whether cmd is one a runner runs as a hook. Its children are typed by people and keep their
// failures.
func isRunnerHook(cmd *cobra.Command) bool {
	return cmd != nil && cmd.Annotations[runnerHook] == "true"
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:   "atrium",
		Short: "Single pane of glass for many coding-agent sessions.",
		Long: "Atrium runs coding-agent sessions (claude, codex and others) in real terminals, keeps their state durable, and " +
			"shows every one of them on one board.",
		// runRoot prints the one `atrium: ...` line, so cobra's `Error: ...` would say it twice.
		SilenceErrors: true,
	}
	root.AddCommand(newDaemon(), newZrokCmd(),
		newRestartCmd(), newDeployCmd(), dropCmd(), newRecordCmd(), newPromptCmd(), newProcCmd(), newPortCmd(), newOwnCmd(),
		newOverlayCmd(), newAliasCmd(), newModelCmd(), newPRSyncCmd(), flowCmd(), journalCmd(),
		newJoin(), newLeave(), newStop(), newRestartPtyHost(), newLaunch(), newTaskCmd(), newCdCmd(), newExitCmd(), newParkCmd(), newPauseCmd(), newNewContextCmd(), newPreview(), newHook(), newSession(), newTurn(),
		newName(), newFinish(), newReady(), newWait(), newPeers(), newTell(), newControl(), newMCPRelay(), newVersion(), newAsk(),
		newAnswer(), newOpen(), newTangent(), newNew(), newMove(), newTwig(), newClose(), newDispatch(), newReplayCmd(), newRequirements(), newMerged(), newLandCheck(), newArchiveWorkers(),
		newPtyHost(), newLogs(), newResources(), newSSH(), newSSHProxy(), backlogCmd(), reportsCmd(), newMetrics(), newShepherd(), ciCmd(), capabilitiesCmd(), statusCmd(), mergeCmd(), newWorktree(), newUpdate(), newStatusline(), newAdopt(), newUninstall(), newDoctor())
	// The atrium and its rooms, which were `atrium2` until the two binaries
	// became one.
	backups := hubBackupsCmd("atrium-")
	backups.AddCommand(hubRestoreCmd("atrium-"))
	root.AddCommand(newRun(), roomCmd(), newServiceCmd(), hubRoomsCmd("rooms", "atrium-"), newCIHookCmd(), newSubscribe(), newUnsubscribe(), newSubscriptions(), backups, dbCmd(), ledgerCmd(), usageCmd(), newAdapter())
	// Set after flags and arguments parse, so a mistyped flag still shows usage and a refusal does not.
	root.PersistentPreRun = func(cmd *cobra.Command, _ []string) { cmd.SilenceUsage = true }
	root.AddGroup(&cobra.Group{ID: "start", Title: "Start here:"}, &cobra.Group{ID: "cards", Title: "Cards:"},
		&cobra.Group{ID: "session", Title: "Inside a session:"}, &cobra.Group{ID: "git", Title: "Git and CI:"},
		&cobra.Group{ID: "rooms", Title: "Rooms and the hub:"}, &cobra.Group{ID: "runners", Title: "Runners and hooks:"})
	for _, c := range root.Commands() {
		c.GroupID = helpGroup(c.Name())
		if c.GroupID == "" || c.Hidden {
			c.GroupID, c.Hidden = "", true
		}
		if c.GroupID == "more" && !root.ContainsGroup("more") {
			root.AddGroup(&cobra.Group{ID: "more", Title: "More commands:"})
		}
		switch c.Name() {
		case "run", "room":
			quietUsage(c)
		}
	}
	return root
}

// helpGroup is the root help's group for a subcommand, "" for one only a harness runs, which help leaves out.
func helpGroup(name string) string {
	switch name {
	case "run", "launch", "adopt", "doctor", "stop", "uninstall", "version":
		return "start"
	case "new", "open", "tangent", "twig", "move", "close", "exit", "park", "pause", "new-context", "task", "cd", "dispatch", "preview", "alias", "model", "pr-sync",
		"archive-workers":
		return "cards"
	case "join", "leave", "peers", "tell", "ask", "answer", "finish", "ready", "subscribe", "unsubscribe",
		"subscriptions", "proc", "port", "own", "overlay":
		return "session"
	case "worktree", "update", "merge", "land-check", "ci", "ci-hook", "flow", "record":
		return "git"
	case "room", "rooms", "service", "logs", "name", "wait", "status", "resources", "ssh", "restart-pty-host", "restart", "deploy", "drop", "prompt", "capabilities",
		"backups", "db", "ledger", "usage", "backlog", "reports", "metrics", "zrok", "daemon", "journal":
		return "rooms"
	case "hook", "adapter", "requirements", "replay":
		return "runners"
	case "session", "turn", "statusline", "control", "mcp-relay", "merged", "ssh-proxy":
		return ""
	}
	return "more"
}

// quietUsage keeps a long-running command's failure to the one line that says why. A flag that does not parse still
// prints the usage.
func quietUsage(c *cobra.Command) {
	for _, sub := range append([]*cobra.Command{c}, c.Commands()...) {
		if sub.RunE == nil {
			continue
		}
		run := sub.RunE
		sub.RunE = func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			return run(cmd, args)
		}
	}
}

// ── daemon ──────────────────────────────────────────────────────────────────

func newDaemon() *cobra.Command {
	var agentAddr, humanAddr, dbPath, shutdownToken, locationFile, boardDir, startedBy string
	var timeoutSec int
	c := &cobra.Command{
		Use:   "daemon",
		Short: "Run the v2 daemon: durable state, an agent listener, and the board.",
		Long: "Serves two listeners. Hooks POST to the agent address. Humans get the JSON API, " +
			"the SSE stream, and the board on the human address. State is durable, so restarting " +
			"does not wipe what you were doing.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			exe, _ := rolebin.Executable()
			return runDaemon(cmd.Context(), daemon.Options{
				AgentAddr:     agentAddr,
				HumanAddr:     humanAddr,
				DBPath:        dbPath,
				LongPoll:      time.Duration(timeoutSec) * time.Second,
				ShutdownToken: shutdownToken,
				LocationFile:  locationFile,
				BoardDir:      boardDir,
				StartedBy:     startedBy,
				HostBuild:     VersionLine(),
				AtriumExe:     exe,
			})
		},
	}
	startedByFlag(c, &startedBy)
	c.Flags().StringVar(&agentAddr, "addr", "127.0.0.1:7777",
		"agent-facing listen address, loopback only (a non-loopback address is refused, it has no login)")
	c.Flags().StringVar(&humanAddr, "http", "127.0.0.1:7778",
		"human-facing listen address, API and board (loopback by default; a wider address starts with a warning)")
	c.Flags().StringVar(&dbPath, "db", "", "sqlite path (default: alongside the rest of atrium's state)")
	c.Flags().IntVar(&timeoutSec, "long-poll", 60, "longest shutdown waits on parked agent requests, in seconds (capped at 5)")
	c.Flags().StringVar(&shutdownToken, "shutdown-token", "",
		"require this token on POST /v1/shutdown (default: loopback only, no token accepted)")
	// Hooks read the location file to find the daemon, so a second daemon must name another file or it takes the hooks
	// of the first.
	c.Flags().StringVar(&locationFile, "location-file", "",
		"where to record this daemon's address (default: the machine's one place for it). "+
			"name another to run a second daemon without stealing the first one's hooks")
	// Serving the board from disk makes a stylesheet change a refresh, not a rebuild and a restart of every terminal.
	c.Flags().StringVar(&boardDir, "board-dir", "",
		"serve the board from this directory instead of the copy built into the binary, "+
			"so a change to the page needs a refresh rather than a restart")
	return c
}

// warnWideBoard says so when the board is bound beyond loopback, since it has no login. Not a refusal: a restart keeps
// the bind the operator chose, and refusing would leave no daemon.
func warnWideBoard(addr string) {
	addr = strings.TrimSpace(addr)
	if addr == "" || addr == "-" {
		return
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || (host != "" && isLoopbackHost(host)) {
		return
	}
	log.Printf("[atrium] WARNING: the board is bound to %q, which is not loopback. "+
		"The board has no login, so anything that can reach it can launch commands as you. "+
		"Bind 127.0.0.1 and reach it through an overlay instead.", addr)
}

func runDaemon(ctx context.Context, opts daemon.Options) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Checked here, because a wrong directory would only show as a 404 for every file.
	if dir := strings.TrimSpace(opts.BoardDir); dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(abs, "index.html")); err != nil {
			return fmt.Errorf("--board-dir %s has no index.html in it, so it is not a board", abs)
		}
		opts.BoardDir = abs
		fmt.Printf("board served from %s\n", filepath.ToSlash(abs))
	}

	warnWideBoard(opts.HumanAddr)
	agent, err := loopbackAgent("--addr", opts.AgentAddr)
	if err != nil {
		return err
	}
	opts.AgentAddr = agent

	d, err := daemon.New(opts)
	if err != nil {
		// Tier one: a store that will not open is not something to run without.
		return fmt.Errorf("refusing to start: %w", err)
	}
	defer func() {
		if err := d.Close(); err != nil {
			log.Printf("[atrium] closing the room: %v", err)
		}
	}()
	return d.Run(ctx)
}
