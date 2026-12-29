package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/dovholuknf/atrium/internal/base/oslog"
	"github.com/dovholuknf/atrium/internal/base/rolebin"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/cardroot"
	"github.com/dovholuknf/atrium/internal/base/edge"
	"github.com/dovholuknf/atrium/internal/base/forge"
	"github.com/dovholuknf/atrium/internal/base/text"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/link/conn"
	"github.com/dovholuknf/atrium/internal/link/transport"
	"github.com/dovholuknf/atrium/internal/link/wire"
	"github.com/dovholuknf/atrium/internal/roomstats"
	"github.com/dovholuknf/atrium/internal/store"
	"github.com/dovholuknf/atrium/internal/zitijoin"
	"github.com/spf13/cobra"
)

// The room: an ordinary atrium daemon, with the store, the terminals and the agents, plus a link to its hub.

func joinCmd() *cobra.Command {
	var (
		dir      string
		db       string
		human    string
		agent    string
		identity string
		isolated bool
		noRun    bool
		flags    joinFlags
	)
	c := &cobra.Command{
		Use:   "join <join string>",
		Short: "Run the agents here and attach them to a hub",
		Long: "Takes the line `atrium rooms add` printed, and does everything else.\n\n" +
			"It makes this room a key, gets a certificate from that hub, saves both, and\n" +
			"then runs. The private key never leaves this machine: the hub signs a request\n" +
			"and never sees the key that made it.\n\n" +
			"THE HUB DECIDES WHAT THIS ROOM IS CALLED. The name was chosen when the room\n" +
			"was added there and it travels in the join string, so there is nothing to\n" +
			"pick here. This machine's own name is still reported, and shown beside it.\n\n" +
			"After the first time, `atrium room` runs with what was saved and needs no\n" +
			"arguments at all.",
		Args: cobra.ExactArgs(1),
		RunE: speaksForItself(func(cmd *cobra.Command, args []string) error {
			if !noRun {
				if err := joinPortsFree(cmd.ErrOrStderr(), args[0]+joinFlagsSet(cmd), human, agent); err != nil {
					return err
				}
			}
			var j transport.Join
			if zitijoin.IsJoinURL(args[0]) {
				zj, err := zitijoin.ParseJoinURL(args[0])
				if err != nil {
					return err
				}
				path, err := zitijoin.Join(cmd.Context(), zitijoin.Params{
					Dir: filepath.Join(orDefault(dir, roomDir()), "identities"),
				}, zj, func(p zitijoin.Prompt) {
					fmt.Println("  to sign in, open " + p.URL)
					fmt.Println("  and enter the code " + p.Code)
					fmt.Println("  waiting for you to approve it.")
				})
				if err != nil {
					return fmt.Errorf("could not join the ziti network: %w", err)
				}
				fmt.Println("  enrolled a ziti identity at " + path)
				identity = path
				j = transport.Join{Transport: "ziti", Name: zj.Room, Service: zj.Service}
			} else {
				var err error
				if j, err = transport.ParseToken(args[0]); err != nil {
					return err
				}
			}
			// With no flag the token decides the transport. See roomjoinflags.go.
			flags.identity = identity
			j, ident, jwt, err := flags.resolve(j)
			if err != nil {
				return err
			}
			identity = ident
			keys := transport.Keys{Dir: orDefault(dir, roomDir())}

			// A path to a .jwt is read, so a provisioner need not put the token on a command line anyone can list.
			if jwt != "" {
				if raw, err := os.ReadFile(jwt); err == nil {
					jwt = strings.TrimSpace(string(raw))
				}
			}
			if jwt != "" {
				// The token becomes an identity `.json` on this room's disk, and every later dial uses that file.
				dir := filepath.Join(keys.Dir, "identities")
				path, out, err := daemon.EnrollZitiInto(jwt, j.Name, dir)
				if err != nil {
					if strings.TrimSpace(out) != "" {
						return fmt.Errorf("could not enroll the ziti identity: %w\n%s", err, out)
					}
					return fmt.Errorf("could not enroll the ziti identity: %w", err)
				}
				fmt.Println("  enrolled a ziti identity at " + path)
				identity = path
			}

			// What this machine calls itself. The hub shows it beside its own name for the room, which wins.
			self := defaultRoomName()
			name := j.Name

			// Direct enrols over TCP, and a new-form ziti or zrok string over its overlay. An old-form overlay string
			// has nothing to enrol.
			if j.Transport == "direct" {
				d := transport.Direct{Addr: j.Addr, Keys: keys, Pin: j.Pin}
				ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
				// The name comes from the signed certificate, not from the pasted string, which may have been edited.
				name, err = d.Enrol(ctx, self, j.Secret)
				cancel()
				if err != nil {
					return err
				}
			} else {
				// A new-form string's secret and pin are spent over the overlay for the hub's certificate, so every
				// later connection proves its name.
				if j.Proven() {
					raw, err := rawRoomDialer(j, keys, identity)
					if err != nil {
						return err
					}
					ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
					name, err = transport.EnrolOver(ctx, raw, keys, j.Pin, self, j.Secret)
					cancel()
					if err != nil {
						return err
					}
				}
				if err := keys.SaveOverlayRoom(j, name, identity); err != nil {
					return err
				}
			}
			fmt.Println()
			fmt.Println("  joined over " + j.Transport + " as \"" + name + "\".")
			if !strings.EqualFold(name, self) {
				fmt.Println("  this machine calls itself \"" + self + "\", which the hub shows beside it.")
			}
			// For a provisioner that runs the room from a service, or the join would hold its ssh session open. See
			// scripts/provision-room.ps1.
			if noRun {
				fmt.Println("  saved. `" + atriumCmd("room") + "` runs it.")
				return nil
			}
			fmt.Println("  starting the room. `" + atriumCmd("room") + "` is all it takes from now on.")
			fmt.Println()
			return runRoom(keys, db, human, agent, 0, isolated, "", roomLayout{})
		}),
	}
	c.Flags().StringVar(&dir, "dir", "", "where this room keeps its certificate")
	c.Flags().StringVar(&db, "db", "", "the room's database")
	c.Flags().StringVar(&human, "http", defaultRoomHTTP(), "the room's own board, for when the hub is down (a non-loopback address starts with a warning)")
	c.Flags().StringVar(&agent, "agent", defaultRoomAgent(), "where this room's agents report, loopback only (a non-loopback address is refused)")
	c.Flags().StringVar(&identity, "identity", "",
		"a ziti identity file, when the join string is for a ziti service")
	// How to reach the hub. At most one, and with none the token decides. See roomjoinflags.go.
	c.Flags().StringVar(&flags.mtls, "mtls", "",
		"reach the hub by direct mutual TLS at this url or host:port (the LAN and no-overlay path)")
	c.Flags().StringVar(&flags.zrokPrivate, "zrok-private", "",
		"reach the hub over a private zrok share, with the share's access token")
	c.Flags().StringVar(&flags.openziti, "openziti", "",
		"reach the hub over an OpenZiti service, with an enrolled identity .json (or a jwt to enroll)")
	c.Flags().StringVar(&flags.service, "service", "",
		"the ziti service to dial with --openziti, default \"atrium\"")
	c.Flags().BoolVar(&noRun, "no-run", false,
		"join and save, then exit rather than running the room, for a service to run it")
	isolatedFlag(c, &isolated)
	acceptUpgradeFlag(c)
	return c
}

// acceptUpgradeFlag lets a hub's build reach a room. Not an auto update: the room fetches and checks it, and the hub
// cannot force it.
func acceptUpgradeFlag(c *cobra.Command) {
	c.Flags().BoolVar(&acceptUpgrades, "accept-upgrades", false,
		"take a newer atrium from the hub when it has one, verify it, and restart")
}

// isolatedFlag keeps a second room on a machine off the shared address file, or it would take the first room's hooks.
func isolatedFlag(c *cobra.Command, isolated *bool) {
	c.Flags().BoolVar(isolated, "isolated", false,
		"keep this room's address in a private file beside --dir, for a throwaway or "+
			"second room that must not take over the machine's hooks")
}

// startedByFlag registers --started-by on a command that runs a daemon.
func startedByFlag(c *cobra.Command, v *string) {
	c.Flags().StringVar(v, "started-by", "",
		"<kind>:<nonce> a supervisor gives the process it starts. Kept in memory and reported by "+
			"POST /v1/preflight. Never put in the environment or handed to a child")
}

func roomCmd() *cobra.Command {
	var dir, db, human, agent, startedBy, root, name, logDir, logLevel string
	var isolated, detach bool
	c := &cobra.Command{
		Use:   "room",
		Short: "Run the agents here, attached to the hub this machine already joined",
		Long: "Runs a full atrium: the database, the terminals and the agents.\n\n" +
			"It also serves its own board on loopback. That is not a leftover, it is the\n" +
			"escape hatch: when the hub is down or you broke it, the room is still a\n" +
			"working atrium at its own address and your agents never noticed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			lay, err := newRoomLayout(root, name)
			if err != nil {
				return err
			}
			if lay.on() {
				dir, db = orDefault(dir, lay.config()), orDefault(db, lay.db())
			}
			keys := transport.Keys{Dir: orDefault(dir, roomDir())}
			if err := lay.checkJoined(keys); err != nil {
				return err
			}
			if detach {
				return detachRoom(roomLaunch{
					dir: keys.Dir, db: db, human: human, agent: agent,
					isolated: isolated, upgrades: acceptUpgrades, root: lay.root, name: lay.name,
				})
			}
			after := restartAfter
			if swapIn != "" {
				if swapRoomBinary(roomLaunch{
					dir: keys.Dir, db: db, human: human, agent: agent,
					isolated: isolated, upgrades: acceptUpgrades, root: lay.root, name: lay.name,
				}, swapIn, swapPid, after) {
					return nil
				}
				after = 0
			}
			if err := redirectLogs(logDir, "room"); err != nil {
				return err
			}
			defer oslog.Setup(logsDir(), "room-"+roomLogTag(lay, keys), logLevel)()
			oslog.Event("room", "start", os.Getpid(), "atrium room", startedBy)
			err = runRoom(keys, db, human, agent, after, isolated, startedBy, lay)
			oslog.Event("room", "stop", os.Getpid(), fmt.Sprintf("runRoom returned: %v", err), startedBy)
			// A restarted room that fails to come back has nobody reading its
			// output, so the reason goes in restart.log too. See restartLog.
			if err != nil && restartAfter > 0 {
				restartLog(keys.Dir, "the restarted room failed: %v", err)
			}
			return err
		},
	}
	c.Flags().StringVar(&dir, "dir", "", "where this room keeps its certificate")
	c.Flags().StringVar(&db, "db", "", "the room's database")
	c.Flags().StringVar(&name, "name", "",
		"this room's name: --dir and --db default to <root>/<name>/config, card_root to <root>/<name>/cards")
	c.Flags().StringVar(&root, "root", "", "the folder every room on this machine lives under (default $"+rootEnv+")")
	c.Flags().StringVar(&human, "http", defaultRoomHTTP(), "the room's own board, for when the hub is down (a non-loopback address starts with a warning)")
	c.Flags().StringVar(&agent, "agent", defaultRoomAgent(), "where this room's agents report, loopback only (a non-loopback address is refused)")
	isolatedFlag(c, &isolated)
	startedByFlag(c, &startedBy)
	logDirFlag(c, &logDir)
	logLevelFlag(c, &logLevel)
	c.Flags().BoolVar(&detach, "detach", false,
		"start the room in the background, logging to room.log beside --dir, and return once it answers")
	// Hidden: how a hub-triggered restart starts this room again. See roomrestart.go.
	c.Flags().DurationVar(&restartAfter, "restart-after", 0, "internal: wait this long for the old room to exit first")
	_ = c.Flags().MarkHidden("restart-after")
	c.Flags().StringVar(&swapIn, "swap-in", "", "internal: the new build a restart-into swaps in")
	c.Flags().IntVar(&swapPid, "swap-pid", 0, "internal: the room a restart-into waits to exit")
	_ = c.Flags().MarkHidden("swap-in")
	_ = c.Flags().MarkHidden("swap-pid")
	acceptUpgradeFlag(c)
	// `atrium room join <string>`, the first time. `atrium join` is the
	// session command the /atrium-join skill runs, so a room's join lives here.
	c.AddCommand(joinCmd())
	c.AddCommand(roomSettingCmds()...)
	c.AddCommand(roomSpecPullCmd())
	c.AddCommand(roomSetupCmd())
	c.AddCommand(roomTransportsLocalCmd())
	c.AddCommand(roomHubCmd())
	c.AddCommand(roomRemoteAccessCmd())
	c.AddCommand(roomSSHCmd())
	c.AddCommand(roomMoveCmd())
	return c
}

// restartAfter is set only by the detached restarter a hub-triggered restart
// spawns, so a fresh room waits for the old one's ports to free before binding.
var restartAfter time.Duration

// stopRoomNow winds this room down the way ctrl-c does, for the upgrade install deep inside the link. Nil before a room
// is running.
var stopRoomNow func()

func askToStop() {
	if stopRoomNow != nil {
		stopRoomNow()
	}
}

// runRoom starts the daemon and attaches it to the hub.
func runRoom(keys transport.Keys, db, human, agent string, restartAfter time.Duration, isolated bool, startedBy string,
	lay roomLayout) error {
	agent, err := loopbackAgent("--agent", agent)
	if err != nil {
		return err
	}
	// The old room may still hold the ports, and starting now would fail to listen and exit.
	if restartAfter > 0 {
		restartLog(keys.Dir, "restarter up: waiting for the previous room to release %s", human)
		if waitForRoomRestart(restartAfter, human) {
			restartLog(keys.Dir, "%s is free, starting the room", human)
		} else {
			restartLog(keys.Dir, "%s still held after %s, starting anyway", human, roomStopGrace)
		}
	}
	raisePriority()

	saved, err := keys.Joined()
	if err != nil {
		return err
	}
	// Every transport to the hub, best first. A file that cannot be read is left out: the join alone still makes a
	// ladder.
	tr, err := keys.Transports()
	if err != nil {
		log.Printf("[link] %v. using the join alone", err)
		tr = transport.RoomTransports{}
	}
	dial, skipped, err := roomLadder(keys, saved, tr)
	for _, s := range skipped {
		log.Printf("[link] not a way to the hub: %s", s)
	}
	if err != nil {
		return err
	}
	// What was turned off from the hub stays off across this start.
	for _, k := range tr.Off {
		dial.SetOff(k, true)
	}
	log.Printf("[link] will try %s", ladderSays(dial.Rungs()))
	if len(tr.Off) > 0 {
		log.Printf("[link] turned off here: %s", strings.Join(tr.Off, ", "))
	}
	if strings.TrimSpace(db) == "" {
		db = defaultRoomDB()
	}
	if lay.on() {
		cardroot.SetRoomDefault(lay.cards())
	}

	// Before anything opens, so this room does not take the hooks of an atrium already running as this user. See
	// `LocationPath` in internal/daemon and `roomLocationEnv` below.
	if !isolated && os.Getenv("ATRIUM_LOCATION") == "" && liveRoomHoldsLocation(daemon.ReadLocation, pidAlive) {
		log.Printf("[atrium] another atrium is already listening and every hook is aimed at it: running as " +
			"--isolated, with a private address file, so this room and its runners stay apart from it.")
		isolated = true
	}
	location, shared := roomLocationEnv(isolated, keys.Dir)
	if isolated || os.Getenv("ATRIUM_LOCATION") == "" {
		if err := os.Setenv("ATRIUM_LOCATION", location); err != nil {
			return err
		}
	}
	// A room must not publish itself as the machine's atrium.
	if os.Getenv("ATRIUM_SHARED_LOCATION") == "" {
		if err := os.Setenv("ATRIUM_SHARED_LOCATION", shared); err != nil {
			return err
		}
	}

	warnWideBoard(human)

	ownLocation := ""
	if isolated {
		ownLocation = location
	}
	exe, _ := rolebin.Executable()
	d, err := daemon.New(daemon.Options{
		LocationFile: ownLocation,
		HumanAddr:    human,
		AgentAddr:    agent,
		DBPath:       db,
		RoomDir:      keys.Dir,
		Service:      serviceRestart != nil,
		// The hub-decided name, so every session this room launches carries ATRIUM_ROOM.
		Room: saved.Room,
		// Reported by /v1/preflight only. Not passed to a restart, which is this process's child and not the
		// supervisor's.
		StartedBy: startedBy,
		HostBuild: VersionLine(),
		AtriumExe: exe,
	})
	if err != nil {
		return err
	}
	d.ControlMCP = controlHTTP()
	if err := pinCardRoot(d.Store(), cardroot.SystemEnv()); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// So an installed upgrade can ask for the same wind-down ctrl-c gets,
	// rather than inventing a second way to stop. See `askToStop`.
	stopRoomNow = stop

	// The link is best effort: a hub that is down never stops a room.
	room := &conn.Room{
		Name: saved.Room,
		Dial: dial,
		// THE HUB'S LIST, written down for a start when the hub cannot be reached.
		OnPaths: func(ps []wire.Path) {
			// room.json read again, so a hub address changed since the start is not put back.
			now, err := keys.Joined()
			if err != nil {
				now = saved
			}
			learnHubPaths(keys, now, dial, ps)
		},
		// EVERY RUNG FAILED: the hub's address is read from disk again before the next attempt.
		OnUnreachable: func() { reloadRungs(keys, dial) },
		// A transport turned off from the hub is written beside the others, so a restart keeps it.
		PersistOff: func(off []string) error {
			t, err := keys.Transports()
			if err != nil {
				return err
			}
			t.Off = off
			return keys.SaveTransports(t)
		},
		Version: Version,
		Commit:  runningCommit(),
		Host:    hostname(),
		// SAYS GIT in the hello, so the hub will ask this room to sync. See internal/gitsync.
		Git: true,
		// WHERE THIS ROOM'S TOOLCHAINS ARE, for `atrium resources`.
		Tools: daemon.ToolLocations(),
		// IDLE CPU rides on the heartbeat, so the hub can break a tie between rooms with the same session count.
		IdleCPU: roomstats.NewIdleMeter().Idle,
		// WHETHER CLAUDE'S LOGIN HERE IS REVOKED, on the beat, so the hub can show it and ring once.
		Restarting: roomRestarting.Load,
		Login:      d.LoginNeededReason,
		// THE ROOM'S DISK NOTICE, on the beat, so the hub's Terminals tab can show one banner per room that is low.
		Disk: d.DiskNotice,
		// THE ROOM'S RUNAWAY PROCESSES, on the beat, beside the disk banner.
		Runaway: d.HostNotice,
		// Off unless the operator turned it on. See `internal/link/upgrade.go`.
		Upgrades: &conn.Upgrades{
			Accept:  acceptUpgrades,
			Version: Version,
			// So it cannot be talked into installing itself.
			SHA256:  selfSHA(Version),
			Dir:     selfDir(),
			Install: installUpgrade,
		},
		// The hub only forwards the ask. See roomrestart.go.
		OnRestart: onHubRestart("http://"+human, roomLaunch{
			dir: keys.Dir, db: db, human: human, agent: agent,
			isolated: isolated, upgrades: acceptUpgrades, root: lay.root, name: lay.name,
		}, stop),
	}
	// Marked as the link, so a terminal attach knows the hub's edge checked it. See internal/edge and
	// internal/daemon/relay.go.
	room.Handler = edge.MarkLink(restartIntoRoute(roomHandler(d, room), "http://"+human, roomLaunch{
		dir: keys.Dir, db: db, human: human, agent: agent,
		isolated: isolated, upgrades: acceptUpgrades, root: lay.root, name: lay.name,
	}, stop))
	room.OnAttach = func() {
		d.RelayAttached()
		// PR rows made while the hub could not be reached ask for their claim now. Event driven, no timer.
		d.ReconcilePRClaims()
	}
	d.SetPRClaim(func(ctx context.Context, ask api.PRClaimAsk) (api.PRClaimReply, error) {
		ans, err := room.ClaimPR(ctx, ask)
		if err != nil {
			return api.PRClaimReply{}, err
		}
		return api.PRClaimReply{Owner: ans.Owner, Mine: strings.EqualFold(ans.Owner, room.Name),
			Forwarded: ans.Forwarded, ForwardStatus: ans.ForwardStatus, Forward: ans.Forward, Live: ans.Live, Holder: ans.Holder}, nil
	})
	d.SetRelay(linkRelay{room: room})
	// THE LINK'S OWN STATE on this room's board, which is the only place a room that cannot dial its hub can say so.
	d.SetHubLink(func() any { return room.State() })
	// SSH STREAMS: this room's switch lives beside its certificate, and the link carries the streams. See internal/link/stream.go.
	room.RemoteDir = keys.Dir
	// PORT PREVIEWS: the hub forwards a browser to one of this room's card ports. See internal/link/conn/preview.go.
	room.PreviewPort = d.PreviewPort
	d.SetStreamer(room)
	d.SetHubDialer(climbing{dial})
	d.SetSSHWizard(sshWizardHandler(keys.Dir, dial))
	// Keeps the hub's ssh keys current in this room's authorized_keys. Best effort, never makes a key.
	go sshSyncLoop(ctx, keys.Dir, dial)
	// Best effort, never stops the room.
	d.SetPackSync(kickPackSync, packSyncFailure)
	go packSyncLoop(ctx, saved.Room, dial, agent)
	// The hub runs the forge. This room never runs gh or bb.
	d.SetHubForge(forge.NewRemote(room.Forge))
	// The room's stable hub remote forwards over the same link's git kind.
	d.SetHubGit(func() (http.RoundTripper, error) {
		if !room.HubServesGit() {
			return nil, conn.ErrNoGit
		}
		return room.GitTransport(), nil
	})
	linkCtx, linkStop := linkContext()
	defer linkStop()
	go func() {
		if err := room.Run(linkCtx); err != nil {
			log.Printf("[link] gave up on the hub: %v", err)
		}
	}()

	fmt.Println()
	fmt.Println("  room     " + saved.Room)
	fmt.Println("  hub      " + dial.Describe())
	fmt.Println("  database " + db)
	fmt.Println("  own board http://" + human + "   (for when the hub is down)")
	fmt.Println()

	// Git children hold ref locks, so they are cancelled and waited for as soon as the wind-down
	// starts, inside the daemon's own bound.
	go func() {
		<-ctx.Done()
		log.Printf("[git] stopping git children")
		if !gitsync.Default.Stop(5 * time.Second) {
			log.Printf("[git] a git child did not exit in 5s")
		}
	}()
	return d.Run(ctx)
}

// linkContext is the link's own lifetime: it outlives the stop signal, so a restart held at the short gate keeps the
// room attached to its hub, and ends when runRoom returns.
func linkContext() (context.Context, context.CancelFunc) {
	return context.WithCancel(context.Background())
}

// roomHandler is the board with the room's git surface in front: sync, status, and upload-pack over the clones under
// git_root. On the link's handler only, never on the room's own listener.
func roomHandler(d *daemon.Daemon, room *conn.Room) http.Handler {
	sy := &gitsync.Syncer{Root: func() string {
		if v, err := d.Store().Setting(gitsync.SettingGitRoot); err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return gitsync.DefaultRoot()
	}, HubRemote: func(canonical string) string { return d.HubRemoteURL(canonical) }}
	gh := &gitsync.RoomHandler{Syncer: sy, Hub: func() (http.RoundTripper, error) {
		if !room.HubServesGit() {
			return nil, conn.ErrNoGit
		}
		return room.GitTransport(), nil
	}, Live: func(name string) []string { return liveBranches(d, name) }}
	gh.Merge = &gitsync.MergeRunner{Root: sy.Root, Dir: filepath.Join(cardroot.StateDir(), "merge"), Hub: gh.Hub,
		Report: func(ctx context.Context, rep gitsync.MergeReport) error {
			body, err := json.Marshal(rep)
			if err != nil {
				return err
			}
			code, _, msg := d.HubCall(ctx, http.MethodPost, "/_hub/merge/report", body)
			switch {
			case code >= 400 && code < 500:
				return fmt.Errorf("%w: %d: %s", gitsync.ErrReportRefused, code, msg)
			case code != http.StatusOK:
				return fmt.Errorf("%d: %s", code, msg)
			}
			return nil
		}}
	seenhost.LogFile(filepath.Join(cardroot.StateDir(), "human-host.log"))
	git, board := gh.Handler(), seenhost.Handler(d.BoardHandler())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/git/") {
			git.ServeHTTP(w, r)
			return
		}
		seenhost.NoteBase(r.Header.Get(seenhost.HeaderName))
		board.ServeHTTP(w, r)
	})
}

// liveBranches is the branches of this room's live cards in a repository, which the git route serves beside claude/*.
// Asked on every fetch, so a card that ends stops being served.
func liveBranches(d *daemon.Daemon, name string) []string {
	tasks, err := d.Store().List(store.StatusRunning, store.StatusNeedsInput, store.StatusNeedsPermission)
	if err != nil {
		return nil
	}
	return selectLive(name, tasks)
}

// selectLive picks the branches of the live cards in a repository. By the card's status, not a running process, so a
// parked card is still served.
func selectLive(name string, tasks []*store.Task) []string {
	var out []string
	for _, t := range tasks {
		switch t.Status {
		case store.StatusRunning, store.StatusNeedsInput, store.StatusNeedsPermission:
		default:
			continue
		}
		if t.Branch != "" && gitsync.RepoMatches(name, t.Host, t.Org, t.Repo) {
			out = append(out, t.Branch)
		}
	}
	return out
}

// defaultRoomName is the machine's name, with every character a room name refuses turned into a hyphen.
func defaultRoomName() string { return roomNameOf(hostname()) }

// roomNameOf is host as a room name. See defaultRoomName.
func roomNameOf(host string) string {
	var b strings.Builder
	for _, c := range host {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteRune(c)
		default:
			b.WriteByte('-')
		}
	}
	name := b.String()
	name = text.Shorten(name, 64)
	if strings.Trim(name, "-.") == "" {
		return "room"
	}
	return name
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

// liveRoomHoldsLocation says another live process already recorded itself where hooks look, so this room must not
// share that file, its lastdb.json, or its hooks.
func liveRoomHoldsLocation(read func() (daemon.Location, bool), alive func(int) bool) bool {
	loc, ok := read()
	return ok && loc.PID != 0 && loc.PID != os.Getpid() && alive(loc.PID)
}

// roomLocationEnv decides where a room writes its own address. The shared value is always `-`, no shared copy, because
// a room is not the machine's atrium.
func roomLocationEnv(isolated bool, dir string) (location, shared string) {
	if isolated {
		return filepath.Join(dir, "daemon.json"), "-"
	}
	return roomLocation(), "-"
}

// roomLogTag names this room's day files: its --name, else the name it joined the hub as.
func roomLogTag(lay roomLayout, keys transport.Keys) string {
	if lay.on() {
		return lay.name
	}
	if s, err := keys.Joined(); err == nil && s.Room != "" {
		return s.Room
	}
	return "room"
}
