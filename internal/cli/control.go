package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/base/rolebin"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/link/ctl"
)

// An MCP server that restarts atrium from inside a session atrium runs. Apart from the daemon, because stopping the
// daemon ends the runner that asked.

// restartDelay lets the tool result reach the model and the turn end before anything stops.
const restartDelay = 4 * time.Second

// stopGrace is how long to wait for the old daemon to be gone. Starting before the port is free gives a second daemon
// that exits.
const stopGrace = 20 * time.Second

func newControl() *cobra.Command {
	var restartNow, chat bool
	var db, delay string

	c := &cobra.Command{
		Use:   "control",
		Short: "MCP server with the peer tools, for a session that does not reach the hub.",
		Long: "A stdio MCP server with the peer tools, for a session that does not reach the hub, run as a subprocess " +
			"of a claude session or as an mcp-gateway backend. Restarting the room is `atrium restart`.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if restartNow {
				// The detached half, in this binary so it is never a version behind.
				return runRestart(db, delay)
			}
			if os.Getenv(controlChildEnv) == "" {
				if exe, err := rolebin.Executable(); err == nil {
					return superviseControl(cmd.Context(), exe, os.Args[1:])
				}
			}
			go warnIfControlOlderThanRoom(cmd.ErrOrStderr())
			if chat {
				return chatControlServer().Run(cmd.Context(), &mcp.StdioTransport{})
			}
			return controlServer().Run(cmd.Context(), &mcp.StdioTransport{})
		},
	}
	// Hidden: by hand it stops your daemon on a timer with no way to call it off.
	c.Flags().BoolVar(&restartNow, "restart-now", false, "internal: perform the restart")
	c.Flags().StringVar(&db, "db", "", "internal: database the restarted daemon should open")
	c.Flags().StringVar(&delay, "delay", "", "internal: how long to wait first")
	c.Flags().BoolVar(&chat, "chat", false, "serve atrium_need and nothing else, for a chat: true card")
	_ = c.Flags().MarkHidden("restart-now")
	_ = c.Flags().MarkHidden("db")
	_ = c.Flags().MarkHidden("delay")

	return c
}

// ── the server ──────────────────────────────────────────────────────────────

// chatControlServer is a chat card's whole atrium-control: atrium_need.
func chatControlServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "atrium-control", Version: "v0.0.0-dev"}, nil)
	ctl.OpenOutputs(s)
	addNeedTool(s)
	return s
}

// controlServer builds the MCP server with both tools attached.
func controlServer() *mcp.Server { return controlServerFor(context.Background()) }

// controlServerFor is controlServer for the card on ctx. See cardEnv.
func controlServerFor(ctx context.Context) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "atrium-control", Version: "v0.0.0-dev"}, nil)
	ctl.OpenOutputs(s)
	s.AddReceivingMiddleware(classFilter(newStdioClass(ctx)))

	// The other agents on this board: finding them, talking to them, starting
	// one, and asking one to leave. See control_peers.go.
	addPeerTools(s)
	addGitTools(s)
	addBacklogTools(ctx, s)
	addCloseTool(s)
	addNeedTool(s)
	addRemindTool(s)

	return s
}

// ── status ──────────────────────────────────────────────────────────────────

type StatusOutput struct {
	Running bool   `json:"running"`
	Board   string `json:"board,omitempty"`
	DB      string `json:"db,omitempty"`
	PID     int    `json:"pid,omitempty"`
	// Halted is the store having failed: the daemon is up and the agent listener is closed.
	Halted bool   `json:"halted,omitempty"`
	Cause  string `json:"cause,omitempty"`
	Cards  int    `json:"cards,omitempty"`
	// Waiting is how many want you right now, which is the only number worth
	// reading without opening the board.
	Waiting int    `json:"waiting,omitempty"`
	Note    string `json:"note,omitempty"`
}

// roomStatus is `atrium status`: this room's daemon, asked directly, so it answers with the hub down too.
func roomStatus() StatusOutput {
	out := StatusOutput{}
	loc, err := readLocation()
	if err != nil || strings.TrimSpace(loc.Board) == "" {
		out.Note = "no daemon is running. nothing has recorded an address."
		if db, ok := lastDatabase(); ok {
			out.DB = db
			out.Note = "no daemon is running. the last one was on " + db + "."
		}
		return out
	}
	out.Board, out.DB, out.PID = loc.Board, loc.DB, loc.PID

	// A recorded address is not a running daemon: the file survives a kill, so ask.
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get(loc.Board + "/v1/health")
	if err != nil {
		out.Note = "an address is recorded but nothing answers there. " +
			"the daemon was probably killed rather than stopped."
		return out
	}
	defer res.Body.Close()
	var health struct {
		Halted bool   `json:"halted"`
		Cause  string `json:"cause"`
	}
	_ = json.NewDecoder(res.Body).Decode(&health)
	out.Running = true
	out.Halted, out.Cause = health.Halted, health.Cause

	if tasks, err := client.Get(loc.Board + "/v1/tasks"); err == nil {
		defer tasks.Body.Close()
		var body struct {
			Tasks []struct {
				Status string `json:"status"`
			} `json:"tasks"`
		}
		if json.NewDecoder(tasks.Body).Decode(&body) == nil {
			out.Cards = len(body.Tasks)
			for _, t := range body.Tasks {
				if t.Status == "needs-input" || t.Status == "needs-permission" {
					out.Waiting++
				}
			}
		}
	}
	return out
}

// ── restart ─────────────────────────────────────────────────────────────────

type RestartInput struct {
	// Why is logged, and is what the other agents are told.
	Why string `json:"why,omitempty" jsonschema:"what this restart is for"`
	// Force skips waiting for other agents to reach a stopping point. A restart closes every terminal atrium owns, so
	// it is for a board that is already broken.
	Force bool `json:"force,omitempty" jsonschema:"restart even if other agents are still working"`
	// WaitSeconds bounds how long to wait for them. Zero uses the default.
	WaitSeconds int `json:"wait_seconds,omitempty" jsonschema:"how long to wait for other agents, in seconds"`
}

type RestartOutput struct {
	Scheduled bool   `json:"scheduled"`
	InSeconds int    `json:"in_seconds"`
	DB        string `json:"db,omitempty"`
	Note      string `json:"note"`
	// Parked is who was asked to stop and did. Named rather than counted,
	// because the next question is always which ones.
	Parked []string `json:"parked,omitempty"`
	// Busy is who was still working when the wait ran out. Non-empty means
	// nothing was scheduled, unless force was set.
	Busy []busyCard `json:"busy,omitempty"`
}

func restartHandler(ctx context.Context, _ *mcp.CallToolRequest, in RestartInput) (
	*mcp.CallToolResult, RestartOutput, error) {

	// Captured while the daemon is up, because `atrium stop` deletes the address file.
	db := ""
	if loc, err := readLocation(); err == nil {
		db = strings.TrimSpace(loc.DB)
		if loc.Service {
			return nil, RestartOutput{}, fmt.Errorf("this room runs as a Windows service, and a detached respawn " +
				"would fight the service manager for its ports. restart it from the board or the hub, which " +
				"restarts it through the service manager, or with net stop and net start")
		}
	}
	if db == "" {
		if prev, ok := lastDatabase(); ok {
			db = prev
		}
	}
	if db == "" {
		return nil, RestartOutput{}, fmt.Errorf(
			"cannot tell which database to reopen. start the daemon once with --db and try again")
	}

	// A restart ends every supervised process, so the working ones are told and given a chance to stop. Skipped when
	// the board is not answering.
	var parked []string
	if loc, err := readLocation(); err == nil && strings.TrimSpace(loc.Board) != "" {
		wait := parkWait
		if in.WaitSeconds > 0 {
			wait = time.Duration(in.WaitSeconds) * time.Second
		}
		busy, told, perr := parkAgents(ctx, loc.Board, in.Why, wait)
		parked = told
		if perr == nil && len(busy) > 0 && !in.Force {
			return nil, RestartOutput{
				Busy:   busy,
				Parked: told,
				Note: "NOT restarted. these sessions are still working and the restart would " +
					"close their terminals: " + describe(busy) + ". they have been asked to " +
					"stop. wait and try again, or pass force if you accept interrupting them.",
			}, nil
		}
	}

	exe, err := rolebin.Executable()
	if err != nil {
		return nil, RestartOutput{}, fmt.Errorf("cannot find my own binary: %w", err)
	}

	args := []string{"control", "--restart-now", "--db", db,
		"--delay", restartDelay.String()}
	if err := spawnDetached(exe, args); err != nil {
		return nil, RestartOutput{}, fmt.Errorf("could not schedule the restart: %w", err)
	}

	note := "the daemon goes down in a few seconds and comes back on the same database. " +
		"if you are a supervised session you will be taken down with it. say nothing " +
		"further this turn."
	if len(parked) > 0 {
		note = "parked " + strings.Join(parked, ", ") + " first. " + note
	}
	return nil, RestartOutput{
		Scheduled: true,
		InSeconds: int(restartDelay.Seconds()),
		DB:        db,
		Parked:    parked,
		Note:      note,
	}, nil
}

// runRestart is the detached half: wait, stop, wait for the port, start. `atrium status` afterwards says whether it
// worked.
func runRestart(db, delay string) error {
	wait := restartDelay
	if d, err := time.ParseDuration(delay); err == nil && d > 0 {
		wait = d
	}
	time.Sleep(wait)

	board := "http://localhost:7778"
	loc, locErr := readLocation()
	if locErr == nil && strings.TrimSpace(loc.Board) != "" {
		board = loc.Board
	}
	// Best effort. A daemon that is already gone is not a failure: the point is
	// to end with one running, not to have stopped one.
	_ = stopDaemon(board, "", true, false)

	// Wait for it to be gone: runners get ten seconds, and a start during that cannot bind.
	deadline := time.Now().Add(stopGrace)
	client := &http.Client{Timeout: time.Second}
	for time.Now().Before(deadline) {
		res, err := client.Get(board + "/v1/health")
		if err != nil {
			break
		}
		res.Body.Close()
		time.Sleep(500 * time.Millisecond)
	}

	exe, err := daemonExe()
	if err != nil {
		return err
	}
	// The daemon is down, the only moment its binary can be replaced.
	swapAllStaged(exe)
	return spawnDetached(exe, restartDaemonArgs(db, loc, locErr == nil))
}

// restartDaemonArgs is the command line the daemon comes back with. The bind is carried from the location file: the
// flag default would open a loopback board to the LAN.
func restartDaemonArgs(db string, loc daemon.Location, haveLoc bool) []string {
	args := []string{"daemon", "--db", db}
	agentFlag := "--addr"
	// A room comes back as a room: `atrium daemon` would drop the hub link.
	if haveLoc && strings.TrimSpace(loc.Room) != "" {
		args = []string{"room"}
		if strings.TrimSpace(loc.RoomDir) != "" {
			args = append(args, "--dir", loc.RoomDir)
		}
		if strings.TrimSpace(loc.DB) != "" {
			args = append(args, "--db", loc.DB)
		}
		agentFlag = "--agent"
	}
	if !haveLoc {
		return args
	}
	if a := keepBind(loc.AgentListen, loc.Agent); a != "" {
		args = append(args, agentFlag, a)
	}
	if h := keepBind(loc.BoardListen, loc.Board); h != "" {
		args = append(args, "--http", h)
	}
	return args
}

// keepBind is the listen address to restart on: the recorded one as it was
// given, or loopback on the port of the reachable URL when none was recorded.
func keepBind(listen, reach string) string {
	if l := strings.TrimSpace(listen); l != "" {
		return l
	}
	u := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(reach), "http://"), "https://")
	if _, port, err := net.SplitHostPort(strings.TrimSuffix(u, "/")); err == nil && port != "" {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return ""
}

// daemonExe is which binary to start as the daemon: a sibling `atrium.exe`, else this one. Two files, because a session
// holds this one open and a running binary cannot be overwritten.
func daemonExe() (string, error) {
	self, err := rolebin.Executable()
	if err != nil {
		return "", err
	}
	sibling := filepath.Join(filepath.Dir(self), "atrium"+exeSuffix())
	if sibling != self {
		if _, err := os.Stat(sibling); err == nil {
			return sibling, nil
		}
	}
	return self, nil
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// swapAllStaged installs newer binaries left as `*.next` beside the daemon's, between the stop and the start. A failure
// is logged and stepped over, so the daemon still comes back on the old one.
func swapAllStaged(daemonExe string) {
	if err := swapStaged(daemonExe); err != nil {
		log.Printf("[atrium] could not install the staged daemon: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	// Only when they are siblings. A control server installed somewhere else
	// entirely is not something this should be reaching into.
	if filepath.Dir(self) != filepath.Dir(daemonExe) {
		return
	}
	if err := swapStaged(self); err != nil {
		log.Printf("[atrium] could not install the staged control server: %v", err)
	}
}

// swapStaged installs `<name>.next` over `<name>`, keeping the outgoing one as
// `<name>.old`.
func swapStaged(exe string) error {
	dir := filepath.Dir(exe)
	base := strings.TrimSuffix(filepath.Base(exe), exeSuffix())
	staged := filepath.Join(dir, base+".next"+exeSuffix())
	if _, err := os.Stat(staged); err != nil {
		return nil
	}
	aside := filepath.Join(dir, base+".old"+exeSuffix())

	// Moved aside, not deleted: Windows refuses to delete a running executable but lets it be renamed.
	_ = os.Remove(aside) // last time's, now that nothing is running it
	if err := os.Rename(exe, aside); err != nil && !os.IsNotExist(err) {
		return err
	}
	// A rename rather than a copy, so there is no instant where the daemon's
	// binary is half written.
	if err := os.Rename(staged, exe); err != nil {
		// Put it back, or no binary is left at that name.
		_ = os.Rename(aside, exe)
		return err
	}
	log.Printf("[atrium] installed the staged binary at %s", exe)
	return nil
}

// ── plumbing ────────────────────────────────────────────────────────────────

// readLocation reads the running daemon's recorded address, from this
// account's file or from the shared one. See `daemon.SharedLocationPath`.
func readLocation() (daemon.Location, error) {
	loc, ok := daemon.ReadLocation()
	if !ok {
		return loc, fmt.Errorf("no daemon has recorded an address")
	}
	return loc, nil
}

// lastDatabase reads which database the last daemon opened. A clean stop deletes the address file and leaves this one.
func lastDatabase() (string, bool) {
	path, err := daemon.LocationPath()
	if err != nil {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(path), "lastdb.json"))
	if err != nil {
		return "", false
	}
	var prev struct {
		DB string `json:"db"`
	}
	if json.Unmarshal(raw, &prev) != nil {
		return "", false
	}
	prev.DB = strings.TrimSpace(prev.DB)
	return prev.DB, prev.DB != ""
}

// spawnDetached starts a process that outlives this one. Standard streams are nil, so it holds no handle on a closing
// console.
func spawnDetached(exe string, args []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Released rather than waited on. Waiting would tie the child's lifetime
	// to this process, which is the opposite of what detached means.
	return cmd.Process.Release()
}
