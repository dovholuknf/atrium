package cli

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/cardproc"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/spf13/cobra"
)

// `atrium preview` runs a second, throwaway daemon on its own ports with a copy of the database, so a board change can
// be seen without restarting the daemon every live session is attached to.

// previewDir is where a preview keeps its state, inside the worktree so it goes when the worktree does.
const previewDir = ".atrium/preview"

func newPreview() *cobra.Command {
	var dir, dbPath, from string
	var live bool
	var httpPort, agentPort int
	var fresh bool

	c := &cobra.Command{
		Use:   "preview",
		Short: "Run a throwaway board for this worktree, without disturbing the real one.",
		Long: "Starts a SECOND atrium: its own database, its own ports, and its own address file, " +
			"so nothing about the daemon you actually use is touched.\n\n" +
			"For looking at a change to the board. Build this worktree, run this, open the " +
			"address it prints, and judge the change by using it rather than by reading a diff.\n\n" +
			"It does NOT take over the hooks. Every claude session on this machine still reports " +
			"to the real daemon, which is what makes running one of these harmless and also what " +
			"stops it being a second place to work.\n\n" +
			"Ports are picked by the operating system unless you name them, so several of these " +
			"can run at once.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPreview(cmd.Context(), previewOpts{
				Dir: dir, DBPath: dbPath, From: from,
				HTTPPort: httpPort, AgentPort: agentPort,
				Fresh: fresh, LiveBoard: live,
			})
		},
	}
	c.Flags().StringVar(&dir, "dir", "", "the worktree this previews (default: the current directory)")
	c.Flags().StringVar(&dbPath, "db", "",
		"where to keep its cards (default: .atrium/preview inside that directory)")
	c.Flags().StringVar(&from, "from", "",
		"copy this database to start from, so the board has real cards on it. "+
			"`live` means the one the running daemon opened. never opened in place")
	c.Flags().IntVar(&httpPort, "http", 0, "board port (default: whatever is free)")
	c.Flags().IntVar(&agentPort, "agent", 0, "agent listener port (default: whatever is free)")
	c.Flags().BoolVar(&fresh, "fresh", false,
		"throw away this preview's previous cards before starting")
	// Serves the worktree's own `internal/api/web`, so a change is a refresh and not a build.
	c.Flags().BoolVar(&live, "live-board", false,
		"serve the board out of this worktree's internal/api/web rather than the "+
			"copy built into the binary, so editing the page needs only a refresh")
	return c
}

type previewOpts struct {
	Dir, DBPath, From   string
	HTTPPort, AgentPort int
	Fresh               bool
	LiveBoard           bool
}

func runPreview(ctx context.Context, o previewOpts) error {
	dir := strings.TrimSpace(o.Dir)
	if dir == "" {
		got, err := os.Getwd()
		if err != nil {
			return err
		}
		dir = got
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}

	state := filepath.Join(dir, filepath.FromSlash(previewDir))
	if o.Fresh {
		// The whole directory, because sqlite leaves a `-wal` and a `-shm` beside the file.
		if err := os.RemoveAll(state); err != nil {
			return fmt.Errorf("could not clear the previous preview: %w", err)
		}
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}

	db := strings.TrimSpace(o.DBPath)
	if db == "" {
		db = filepath.Join(state, "preview.db")
	}

	if from := strings.TrimSpace(o.From); from != "" {
		copied, err := copyForPreview(from, db)
		if err != nil {
			return err
		}
		if copied {
			fmt.Printf("copied %s\n", from)
		}
	}

	// Asked for now, because the address has to be printed. Held open until the daemon binds.
	human, closeHuman, err := freePort(o.HTTPPort)
	if err != nil {
		return err
	}
	agent, closeAgent, err := freePort(o.AgentPort)
	if err != nil {
		closeHuman()
		return err
	}
	closeHuman()
	closeAgent()

	opts := daemon.Options{
		AgentAddr: fmt.Sprintf("127.0.0.1:%d", agent),
		HumanAddr: fmt.Sprintf("127.0.0.1:%d", human),
		DBPath:    filepath.ToSlash(db),
		LongPoll:  60 * time.Second,
		// Without its own location file this daemon would record itself as the machine's, and every live hook would
		// arrive here.
		LocationFile: filepath.Join(state, "daemon.json"),
		// Passive, because the copied rows are real: an ordinary start would spawn fixtures and touch the operator's
		// shares.
		Passive: true,
	}
	if o.LiveBoard {
		opts.BoardDir = filepath.Join(dir, "internal", "api", "web")
	}

	fmt.Printf("preview of %s\n", filepath.ToSlash(dir))
	fmt.Printf("  board   http://127.0.0.1:%d\n", human)
	fmt.Printf("  cards   %s\n", filepath.ToSlash(db))
	fmt.Printf("  hooks   untouched. this is not the machine's atrium.\n")
	fmt.Printf("  stop    ctrl-c\n\n")

	return runDaemon(ctx, opts)
}

// copyForPreview duplicates a database, with its `-wal` and `-shm`, which hold recent writes. The source is only read,
// never opened.
func copyForPreview(from, to string) (bool, error) {
	if from == "live" {
		loc, ok := daemon.ReadLocation()
		if !ok || strings.TrimSpace(loc.DB) == "" {
			return false, fmt.Errorf("no running daemon said which database it opened, " +
				"so `--from live` has nothing to copy. name the file instead")
		}
		from = loc.DB
	}
	from = filepath.FromSlash(from)
	if _, err := os.Stat(from); err != nil {
		return false, fmt.Errorf("nothing to copy at %s: %w", from, err)
	}
	if _, err := os.Stat(to); err == nil {
		// Said, or stale cards would be a puzzle later.
		fmt.Printf("  (keeping the cards this preview already had. --fresh to start over)\n")
		return false, nil
	}

	for _, ext := range []string{"", "-wal", "-shm"} {
		src, err := os.ReadFile(from + ext)
		if err != nil {
			// Only the database itself has to be there. A cleanly closed
			// sqlite has no sidecars at all.
			if ext == "" {
				return false, err
			}
			continue
		}
		if err := os.WriteFile(to+ext, src, 0o600); err != nil {
			return false, err
		}
	}
	return true, nil
}

// freePort answers a port that is free now, or checks the one asked for. The caller closes the listener, so two ports
// can be held at once and never be the same.
func freePort(want int) (int, func(), error) {
	listen := func() (net.Listener, error) { return net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", want)) }
	if want == 0 {
		listen = cardproc.ListenLoopback
	}
	ln, err := listen()
	if err != nil {
		if want != 0 {
			return 0, nil, fmt.Errorf("port %d is not free: %w", want, err)
		}
		return 0, nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	return port, func() { _ = ln.Close() }, nil
}
