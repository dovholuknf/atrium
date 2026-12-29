package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/cardroot"
	"github.com/dovholuknf/atrium/internal/base/rolebin"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/hubstore"
	linktransport "github.com/dovholuknf/atrium/internal/link/transport"
	"github.com/dovholuknf/atrium/internal/store"
	"github.com/spf13/cobra"
)

// `atrium run`: the hub in the foreground, and a detached room for this machine when none answers. Two processes, so a
// hub restart leaves every agent running.

// roomLogName is where a room `atrium run` started writes its output, beside
// its keys, because nobody is reading a detached process's console.
const roomLogName = "room.log"

func newRun() *cobra.Command {
	var (
		f        atriumFlags
		noRoom   bool
		isolated bool
		noHooks  bool
		l        roomLaunch
	)
	c := &cobra.Command{
		Use:   "run",
		Short: "Run the atrium, and start this machine's room when none is running",
		Long: hubLong + "\n\n" +
			"THE ROOM IS A SEPARATE PROCESS. When this machine has no room answering,\n" +
			"`atrium run` starts `atrium room` detached, and makes the room first if this\n" +
			"machine never had one. A room already running is left alone, and stopping\n" +
			"`atrium run` never stops the room. --no-room serves the atrium alone.\n\n" +
			"The atrium's own directory, store and ziti identity are --atrium-dir,\n" +
			"--atrium-db, --atrium-identity and --atrium-service. --dir, --db, --http and\n" +
			"--agent are the room's, exactly as `atrium room` takes them.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if isolated {
				l = isolatedRoomLaunch(l, f, cmd.Flags().Changed("http"), cmd.Flags().Changed("agent"))
			}
			l.dir = orDefault(l.dir, roomDir())
			l.db = orDefault(l.db, defaultRoomDB())
			l.isolated = isolated
			l.upgrades = acceptUpgrades
			f.firstRun = &l
			if !isolated && !anyChanged(cmd, "addr", "link", "http", "agent") {
				_, roomUp := roomAnswers(roomAddressFile(l))
				blk, running, note, err := pickRunBlock(recordedBlock(orDefault(f.dir, hubDir())), roomUp || noRoom, machinePorts)
				if err != nil {
					return err
				}
				if running {
					fmt.Fprintf(cmd.OutOrStdout(), "atrium is already running. board: http://127.0.0.1:%d\n", blk.board)
					return nil
				}
				if note != "" {
					fmt.Fprintln(cmd.OutOrStdout(), note)
				}
				f.board = net.JoinHostPort("127.0.0.1", strconv.Itoa(blk.board))
				f.port = net.JoinHostPort("127.0.0.1", strconv.Itoa(blk.link))
				l.human = net.JoinHostPort("127.0.0.1", strconv.Itoa(blk.human))
				l.agent = net.JoinHostPort("127.0.0.1", strconv.Itoa(blk.agent))
			}
			if noRoom {
				return serveAtrium(f, nil)
			}
			if !isolated {
				wireHooksOnFirstRun(cmd.OutOrStdout(), noHooks)
			}
			err := serveAtrium(f, func(store *hubstore.Store, _ linktransport.Keys, side *hubSide) error {
				return ensureRoom(store, side, side.kind, l)
			})
			if board, up := roomAnswers(roomAddressFile(l)); up {
				fmt.Fprintln(cmd.OutOrStdout(), roomKeepsRunningNote(board))
			}
			return err
		},
	}
	f.bind(c, "atrium-")
	c.Flags().BoolVar(&noRoom, "no-room", false,
		"serve the atrium alone, and never look for or start a room")
	c.Flags().BoolVar(&noHooks, "no-hooks", false,
		"never wire claude's hooks, even when its settings have none of atrium's")
	c.Flags().StringVar(&l.dir, "dir", "", "where this machine's room keeps its certificate")
	c.Flags().StringVar(&l.db, "db", "", "the room's database")
	c.Flags().StringVar(&l.human, "http", defaultRoomHTTP(), "the room's own board, for when the atrium is down (a non-loopback address starts with a warning)")
	c.Flags().StringVar(&l.agent, "agent", defaultRoomAgent(), "where the room's agents report, loopback only (a non-loopback address is refused)")
	c.Flags().BoolVar(&f.noOpen, "no-open", false, "never open the board in a browser, which only the first start does")
	isolatedFlag(c, &isolated)
	acceptUpgradeFlag(c)
	return c
}

// roomKeepsRunningNote is what a stopped `atrium run` says about the room it left up, with the command that stops it.
func roomKeepsRunningNote(board string) string {
	return "the hub has stopped. this machine's room keeps running in the background at " + board +
		", and so do its agents. to stop the room too, run: atrium stop --url " + board
}

// isolatedRoomLaunch gives an isolated run's room its own directory, database and ports, so it never touches the
// machine's room. The room's board is three above the hub's and its agents one below.
func isolatedRoomLaunch(l roomLaunch, f atriumFlags, humanSet, agentSet bool) roomLaunch {
	base := orDefault(f.dir, hubDir())
	l.dir = orDefault(l.dir, filepath.ToSlash(filepath.Join(base, "room")))
	l.db = orDefault(l.db, filepath.ToSlash(filepath.Join(l.dir, "atrium.db")))
	host, p, err := net.SplitHostPort(f.board)
	if err != nil {
		return l
	}
	port, err := strconv.Atoi(p)
	if err != nil || port <= 1 || port > 65532 {
		return l
	}
	if !humanSet {
		l.human = net.JoinHostPort(host, strconv.Itoa(port+3))
	}
	if !agentSet {
		l.agent = net.JoinHostPort(host, strconv.Itoa(port-1))
	}
	return l
}

// ensureRoom makes sure this machine has a room running, and changes nothing
// when it already does.
func ensureRoom(store *hubstore.Store, side *hubSide, transport string, l roomLaunch) error {
	loc := roomAddressFile(l)
	if board, ok := roomAnswers(loc); ok {
		log.Printf("[hub] this machine's room answers at %s. left alone", board)
		return nil
	}
	keys := linktransport.Keys{Dir: l.dir}
	if _, err := keys.Joined(); err != nil {
		if err := mintOwnRoom(store, side, transport, keys); err != nil {
			return fmt.Errorf("could not make this machine's room: %w. `atrium rooms add` "+
				"and `atrium room join` do it by hand", err)
		}
	}
	if note := noCardRootNote(cardroot.SystemEnv(), l.db); note != "" {
		log.Printf("[hub] %s", note)
	}
	p, logPath, err := startRoom(l)
	if err != nil {
		return fmt.Errorf("could not start `atrium room`: %w", err)
	}
	log.Printf("[hub] started this machine's room, pid %d, logging to %s", p.Pid, logPath)
	return p.Release()
}

// noCardRootNote is the one line for a room that will have no card root, "" when it has one or the database cannot say.
func noCardRootNote(env cardroot.Env, db string) string {
	set, err := store.SettingOfFileReadOnly(db, cardroot.Setting)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if _, err := env.Resolve(set, ""); !errors.Is(err, cardroot.ErrNone) {
		return ""
	}
	return "this room has no card root, so a launch from a repo will be refused. " + cardroot.SetHow
}

// pinCardRoot stores the Windows default card root while card_root is unset, so a drive added later never moves it.
func pinCardRoot(st *store.Store, env cardroot.Env) error {
	set, err := st.Setting(cardroot.Setting)
	if err != nil {
		return err
	}
	root := env.Pin(set)
	if root == "" {
		return nil
	}
	if err := st.SetSetting(cardroot.Setting, root); err != nil {
		return err
	}
	log.Printf("[atrium] card homes go in %s, kept as card_root", root)
	return nil
}

// roomAddressFile is where the room this would start writes its address, the same answer runRoom arrives at: the
// environment wins, except under --isolated.
func roomAddressFile(l roomLaunch) string {
	if p := strings.TrimSpace(os.Getenv("ATRIUM_LOCATION")); p != "" {
		if !l.isolated {
			return p
		}
		log.Printf("[hub] --isolated: ignoring ATRIUM_LOCATION=%s, this room keeps its address beside %s", p, l.dir)
	}
	loc, _ := roomLocationEnv(l.isolated, l.dir)
	return loc
}

// roomAnswers reads a room's address file and asks its board whether it is up. Not the pid, which the system may have
// reused.
func roomAnswers(path string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var loc daemon.Location
	if err := json.Unmarshal(raw, &loc); err != nil || strings.TrimSpace(loc.Board) == "" {
		return "", false
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(strings.TrimRight(loc.Board, "/") + "/v1/health")
	if err != nil {
		return loc.Board, false
	}
	resp.Body.Close()
	return loc.Board, resp.StatusCode == http.StatusOK
}

// mintOwnRoom names a room after this machine, mints it a join string and enrols it over the link, saving its keys in
// keys.Dir. Direct only: over ziti or zrok the network decides who may connect.
func mintOwnRoom(store *hubstore.Store, side *hubSide, transport string, keys linktransport.Keys) error {
	return mintRoomNamed(store, side, transport, keys, defaultRoomName())
}

// mintRoomNamed is mintOwnRoom for a name somebody typed.
func mintRoomNamed(store *hubstore.Store, side *hubSide, transport string, keys linktransport.Keys, name string) error {
	if t := strings.TrimSpace(transport); t != "" && t != hubstore.TransportDirect {
		return fmt.Errorf("the room link is over %s, and only a direct link can make a room "+
			"on its own", t)
	}
	r, err := store.ByName(name)
	if err != nil {
		if r, err = store.Add(name, hubstore.TransportDirect); err != nil {
			return err
		}
	}
	secret, err := store.Mint(r.ID)
	if err != nil {
		return err
	}
	line, err := side.joinString(r.Name, secret)
	if err != nil {
		return err
	}
	j, err := linktransport.ParseToken(line)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := linktransport.Direct{Addr: j.Addr, Keys: keys, Pin: j.Pin}
	got, err := d.Enrol(ctx, r.Name, j.Secret)
	if err != nil {
		return err
	}
	log.Printf("[hub] made this machine's room %q, keys in %s", got, keys.Dir)
	return nil
}

func startRoom(l roomLaunch) (*os.Process, string, error) {
	self, err := rolebin.Executable()
	if err != nil {
		return nil, "", err
	}
	return startRoomFrom(self, l)
}

func startRoomFrom(self string, l roomLaunch) (*os.Process, string, error) {
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return nil, "", err
	}
	logDir := l.dir
	if l.name != "" {
		logDir = roomLayout{root: l.root, name: l.name}.logs()
		if err := os.MkdirAll(logDir, 0o700); err != nil {
			return nil, "", err
		}
	}
	logPath := filepath.Join(logDir, roomLogName)
	p, err := startDetached(self, l.startArgs(), logPath)
	return p, logPath, err
}
