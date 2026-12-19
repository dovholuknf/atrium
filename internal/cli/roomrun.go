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

// The room: everything that owns something.
//
// A room is an ordinary atrium daemon. It has the store, the pseudo terminals
// and the agents, and it serves its board on loopback exactly as it always did.
// It runs the same binary the hooks run, so the address file it writes names a
// binary that answers `atrium hook`, and the board's "install hooks" writes lines
// that run. See internal/base/claudeconf/whichexe.go.
// The only new thing is that it also dials a hub and serves that SAME handler
// down the connection, so the board can be served from somewhere else by a
// process that can be restarted freely.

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
			// THE FLAGS DECIDE THE TRANSPORT, layered on the token that names the
			// room and pins the hub. With no flag the token decides, exactly as
			// before. See joinflags.go and the design's "The room link".
			flags.identity = identity
			j, ident, jwt, err := flags.resolve(j)
			if err != nil {
				return err
			}
			identity = ident
			keys := transport.Keys{Dir: orDefault(dir, roomDir())}

			// A PATH TO A .jwt IS READ, so a provisioner can hand the token over
			// as a file rather than as an argument anything on the machine can
			// list. The flag's help always said a path was fine.
			if jwt != "" {
				if raw, err := os.ReadFile(jwt); err == nil {
					jwt = strings.TrimSpace(string(raw))
				}
			}
			if jwt != "" {
				// ENROLLING A JWT IN PLACE, the design's room-link ziti path. The
				// token is turned into an identity `.json` kept on THIS room's own
				// disk, beside its certificate, and that file is what every later
				// dial uses. This is the same shell-out the board-exposure path
				// makes (internal/daemon.EnrollZiti); the identity name is the
				// room's own so a machine with more than one is told them apart.
				// See docs/fabric/ziti-zrok-flow-design.md, "atrium2 join enrolling a JWT
				// in place".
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

			// WHAT THIS MACHINE CALLS ITSELF, WHICH IS NOT WHAT IT IS CALLED.
			// Sent so the hub can show the two side by side, and it decides
			// nothing: this is the v2 architecture's observed-versus-
			// overrides rule, where the hub's name is the override.
			self := defaultRoomName()
			name := j.Name

			// DIRECT ENROLS OVER TCP, and a new-form ziti or zrok string enrols over
			// its overlay. An old-form overlay string has nothing to enrol: joining
			// is writing down where the hub is and starting.
			if j.Transport == "direct" {
				d := transport.Direct{Addr: j.Addr, Keys: keys, Pin: j.Pin}
				ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
				// THE NAME COMES BACK OUT OF THE SIGNED CERTIFICATE rather than
				// out of the string that was pasted. They are the same name
				// unless somebody edited the string, and when they differ the
				// hub's signature is the one that decides where requests go.
				name, err = d.Enrol(ctx, self, j.Secret)
				cancel()
				if err != nil {
					return err
				}
			} else {
				// A NEW-FORM STRING CARRIES A SECRET AND A PIN, and the room
				// spends it OVER the overlay to get the hub's certificate, so
				// every later connection proves its name. An old-form string has
				// neither and does exactly what it always did.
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
			// ENROL AND STOP, for a provisioner that runs the room from a service
			// afterwards rather than from the shell that joined. Without it the
			// join holds the ssh session open for as long as the room lives. See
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
	// The transport flags: how to reach the hub and what to prove the right with,
	// on top of the token that names the room. Exactly one may be given; none
	// falls back to the transport the token itself encodes. See joinflags.go.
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

// acceptUpgradeFlag is the one decision that lets a hub's build reach a room.
//
// The wording is deliberate. It is not "auto update": the room fetches, hashes
// and checks before anything is swapped, and a hub can never make it happen.
func acceptUpgradeFlag(c *cobra.Command) {
	c.Flags().BoolVar(&acceptUpgrades, "accept-upgrades", false,
		"take a newer atrium from the hub when it has one, verify it, and restart")
}

// isolatedFlag is how a SECOND room on a machine keeps its hands off the first
// one's hooks.
//
// The default is right for the normal case, which is one room per machine: it
// publishes itself at the fixed shared path every hook, CLI call and control MCP
// looks in without being told where the room's dir is. A second room started the
// same way overwrites that pointer, and from then on the first room's hooks
// arrive at the throwaway. `--isolated` says this is that second room: keep the
// address in a private file beside `--dir` and never touch the shared one. See
// `roomLocationEnv` and internal/daemon.LocationPath.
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
	// Hidden: how a hub-triggered restart re-invokes this room detached. It waits
	// for the old process to release its ports, then starts as usual. Running it
	// by hand just adds a pointless pause. See restart.go.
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

// askToStop winds this room down the way ctrl-c does.
//
// A package variable because the thing that needs it is the upgrade install,
// which runs deep inside the link and has no business holding the room's
// context. Nil before a room is running, which is when nothing can ask.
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
	// A HUB-TRIGGERED RESTART GOT HERE DETACHED, and the old room may still hold
	// the ports. Wait for it to let go before anything tries to bind, or the new
	// room fails to listen and exits, which looks like the restart doing nothing.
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
	// EVERY TRANSPORT THIS ROOM CAN REACH ITS HUB ON, best first. A file that
	// cannot be read is said and left out: the join alone still makes a ladder.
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
	// WHAT WAS TURNED OFF FROM THE HUB STAYS OFF across this start.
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

	// BEFORE ANYTHING OPENS. These are the lines that stop a room hijacking the
	// hooks of an atrium already running as the same user, which on this
	// machine is the difference between a demo and a broken afternoon. See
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
	// And the shared copy too, which is a second file written for callers
	// running as another account. A room must not publish itself as the
	// machine's atrium.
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
		// THE HUB-DECIDED NAME, the same one the link attaches under below, so
		// every session this room launches carries ATRIUM_ROOM and its HTTP
		// control MCP registration can name this room to the hub.
		Room: saved.Room,
		// In memory only. It is reported by /v1/preflight and by nothing else:
		// not exported, and not carried into a restart or a detached start,
		// because those are children of this process and must not claim to be
		// the supervisor's.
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

	// THE LINK IS BEST EFFORT AND THE DAEMON IS NOT.
	//
	// A hub that is unreachable, misconfigured, or simply not started yet must
	// never stop a room from running. That is the same posture every other
	// outward-facing thing in atrium takes: a hook that cannot reach the daemon
	// fails open, a source that fails is reported on its own row. A room whose
	// hub is down is a room with nobody watching it, which is exactly what it
	// was before anybody built a hub.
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
		// WHETHER THIS ROOM WILL TAKE A BUILD ITS HUB IS RUNNING, which is the
		// operator's decision and is off unless they made it. A hub can always
		// SAY what it has; nothing happens here unless this is on. See
		// `internal/link/upgrade.go`.
		Upgrades: &conn.Upgrades{
			Accept:  acceptUpgrades,
			Version: Version,
			// WHAT THIS ROOM IS RUNNING, so it cannot be talked into
			// installing itself. See `Upgrades.SHA256`.
			SHA256:  selfSHA(Version),
			Dir:     selfDir(),
			Install: installUpgrade,
		},
		// WHAT THIS ROOM DOES WHEN ITS HUB ASKS IT TO RESTART. Park the other
		// agents, spawn a detached restarter that outlives this process, and wind
		// down. The hub only forwards the ask. See restart.go.
		OnRestart: onHubRestart("http://"+human, roomLaunch{
			dir: keys.Dir, db: db, human: human, agent: agent,
			isolated: isolated, upgrades: acceptUpgrades, root: lay.root, name: lay.name,
		}, stop),
	}
	// MESSAGES TO OTHER ROOMS go through this link, and what is owed goes the
	// moment it reattaches. See internal/daemon/relay.go.
	// MARKED AS THE LINK, so a terminal attach knows the hub's edge checked it. See internal/edge.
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
	// THE HUB'S SET OF SSH KEYS, kept current in this room's authorized_keys. Best effort, never makes a key.
	go sshSyncLoop(ctx, keys.Dir, dial)
	// THE AGENT PACK THE HUB NAMES, installed and kept in step. Best effort, never stops the room.
	d.SetPackSync(kickPackSync, packSyncFailure)
	go packSyncLoop(ctx, saved.Room, dial, agent)
	// THE HUB RUNS THE FORGE. This room asks it about pull requests and issues and never runs gh or bb itself.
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

// roomHandler is the board with the room's git surface in front of it: /v1/git/ is sync,
// its status, and upload-pack over the clones. Clones live under the git_root setting,
// which is set on the room and never by the hub, and defaults to ~/git.
//
// IT IS THE LINK'S HANDLER ONLY, set as room.Handler, which serves connections the hub asked
// for. The room's own human listener and a lent session's guest listener use
// d.BoardHandler() directly and have no /v1/git/ at all. The hub's board proxy refuses the
// path as well, so the hub's own sync and collect are the only way in. And only a repository
// the hub has synced since this room started is served (gitsync.Syncer.Served).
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

// liveBranches is the branches of this room's live cards in the repository `name` (`github/o/r`), which the
// room's git route serves beside claude/*. It is asked on every fetch, so a card that ends stops being served at
// once.
func liveBranches(d *daemon.Daemon, name string) []string {
	tasks, err := d.Store().List(store.StatusRunning, store.StatusNeedsInput, store.StatusNeedsPermission)
	if err != nil {
		return nil
	}
	return selectLive(name, tasks)
}

// selectLive picks the branches of the live cards in a repository. LIVE IS THE CARD'S STATUS, not whether a process
// is running: a card is live while it is running or waiting on somebody, and a PARKED card (no process, its status
// kept) is still live, so a review it owes keeps being served until it ends. A done, paused, dead or backlog card
// is not live (a backlog card has no branch of its own yet). A card is matched to its repository by gitsync.RepoMatches.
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

// defaultRoomName is the machine's name, because that is what somebody would
// have typed.
//
// A hostname is whatever the machine was told it is, and a macOS one can carry a space or an apostrophe ("Operator's Mac")
// that a room name refuses, since the name goes into a certificate and a URL. Every character the hub's name check
// would turn away becomes a hyphen, and the result is cut to the 64 it allows, so the first run on any machine can
// make its room.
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
	if len(name) > 64 {
		name = name[:64]
	}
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

// roomLocationEnv decides the two values that keep a room's hooks pointed at
// itself: where it writes its own address, and whether it also publishes a
// shared copy.
//
// A room never writes the shared copy, isolated or not: the shared file is the
// machine's answer to "where is atrium", and a room is not the machine's atrium.
// So the shared value is always `-`, which internal/daemon.SharedLocationPath
// reads as "write none".
//
// The address file is where the difference lives. The normal room uses the
// FIXED shared path so hooks, the CLI and the control MCP find it without being
// told its dir. That is right for one room per machine and wrong for two: a
// second room started the same way overwrites the pointer and steals the first
// room's hooks. `--isolated` says this is that second, throwaway room, so its
// address goes in a PRIVATE file beside its own `--dir` and the first room's
// pointer is left alone.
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
