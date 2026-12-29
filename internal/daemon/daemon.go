// Package daemon wires the three layers together: the store owns state, the
// hub serves agents, and the api serves humans.
//
// The two listeners are separate so one can be closed without the other. When
// the store halts the agent-facing listener closes and does not reopen, so
// every runner sees connection-refused and parks on the backoff it already has,
// while the human-facing listener stays up to say what broke.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"github.com/dovholuknf/atrium/internal/daemon/dictate"
	"github.com/dovholuknf/atrium/internal/daemon/home"
	"github.com/dovholuknf/atrium/internal/daemon/hublink"
	"github.com/dovholuknf/atrium/internal/daemon/publish"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/address"
	"github.com/dovholuknf/atrium/internal/base/apilog"
	"github.com/dovholuknf/atrium/internal/base/calllog"
	"github.com/dovholuknf/atrium/internal/base/cardroot"
	"github.com/dovholuknf/atrium/internal/base/edge"
	"github.com/dovholuknf/atrium/internal/base/forge"
	"github.com/dovholuknf/atrium/internal/base/mcprule"
	"github.com/dovholuknf/atrium/internal/base/rolebin"
	"github.com/dovholuknf/atrium/internal/base/shellpick"
	"github.com/dovholuknf/atrium/internal/daemon/pulls"
	"github.com/dovholuknf/atrium/internal/daemon/roomconf"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// Options configures a daemon.
type Options struct {
	AgentAddr string        // agent-facing listener, e.g. ":7777"
	HumanAddr string        // human-facing listener, e.g. ":7778"
	DBPath    string        // sqlite file
	LongPoll  time.Duration // caps how long shutdown waits on parked agent requests
	// Room is the hub-facing name this daemon is known by, when it is a room
	// attached to a hub. It is exported to every launched session as
	// ATRIUM_ROOM, so the session's HTTP control MCP registration can send
	// X-Atrium-Room and the hub can scope its control calls to this room. Empty
	// for a daemon with no hub, where there is no room to name.
	Room string
	// ShutdownToken guards POST /v1/shutdown. Empty means loopback only.
	// Setting one says the endpoint is meant to be reachable remotely.
	ShutdownToken string
	// LocationFile is where this daemon records the address it is listening
	// on. Empty means the machine's one true place for it, which is what a
	// real daemon wants and what every caller looks in.
	//
	// It exists so a test can point somewhere else. Run writes this file on
	// start and DELETES it on stop, so a test that starts a daemon and stops
	// it was removing the address of whatever real daemon was running at the
	// time. Nothing broke, because a caller that cannot find the file falls
	// back to the default port and the daemon under test was on the default
	// port anyway, which is exactly why it went unnoticed. On a non-default
	// port it would have quietly unhooked every live session instead.
	LocationFile string
	// Passive means SERVE THE BOARD AND TOUCH NOTHING ELSE.
	//
	// For `atrium preview`, which opens a COPY of a database so a change to
	// the board can be judged by using it. Everything in that copy is real:
	// real fixtures, real shares, real cards. An ordinary start acts on all of
	// them, so the first preview spawned the operator's runners and tried to
	// take their zrok name off them, from a process that was supposed to be a
	// window onto a copy.
	//
	// What it turns off is everything that reaches outside the process:
	// fixtures, restoring lent shares, and sweeping dead ones. What stays on
	// is the store, the API, the board, the event stream and the ability to
	// attach to something you started HERE, because those are what is being
	// looked at.
	//
	// Not a security boundary, and not a read-only mode. Somebody using a
	// preview board can still launch a runner or shelve a card in the copy.
	// The rule is narrower and it is about STARTUP: opening a database is not
	// consent to act on what is in it.
	Passive bool
	// BoardDir serves the board from this directory instead of the embedded
	// copy, so changing the page is a browser refresh rather than a restart
	// that every supervised terminal on the machine pays for. Empty is the
	// default and is the embed. See api.Server.BoardDir.
	BoardDir string
	// RoomDir is where a room keeps its certificate (`atrium room --dir`).
	// It is only recorded in the location file, so a restart can pass it back.
	RoomDir string
	// Service is set when the SCM runs this room. Only recorded in the location file.
	Service bool
	// StartedBy is the `--started-by <kind>:<nonce>` a supervisor gave this
	// process. KEPT IN MEMORY ONLY: never exported to the environment and never
	// passed to anything this process spawns, so no child of a supervised room
	// can claim to be one. `POST /v1/preflight` reports it. Empty when nothing
	// supervised the start.
	StartedBy string
	// HostBuild is the build string a pty host this daemon starts reports in its probe, shown in /v1/preflight.
	HostBuild string
	AtriumExe string
}

// roomconfService names the embedded room configuration, which would otherwise clash with publish.Service.
type roomconfService = roomconf.Service

// hublinkService names the embedded hub link, which would otherwise clash with publish.Service.
type hublinkService = hublink.Service

// homeService names the embedded card homes, which would otherwise clash with publish.Service.
type homeService = home.Service

// cycleService names the embedded context cycle, which would otherwise clash with publish.Service.
type cycleService = cycle.Service

// Daemon owns the store and both listeners.
type Daemon struct {
	// stashFn replaces StashTo, for a test that has no hub to push to.
	stashFn func(ctx context.Context, card, dir, branch string) (string, string, error)
	// Service is the published board. See overlay_service.go.
	*publish.Service
	// roomconfService is the room's own configuration. See roomconf/roomconf_service.go.
	*roomconfService
	// hublinkService is the link to the hub and the other rooms. See hublink/hublink_service.go.
	*hublinkService
	// homeService is the card homes, the hub remote and the hub forge. See home/home_service.go.
	*homeService
	// cycleService is the context cycle, the keepalive, the restart wrap and wake, and the room hold. See
	// cycle/cycle_service.go.
	*cycleService
	// Publish sends one card to the board. See publishCard.
	Publish func(id string)
	// hk is this daemon's own seams, delays and limits. A test changes its daemon's copy. See hooks.go.
	hk hooks
	// replies is the transcript read cache every reader of a last reply shares. See keepalive.go.
	replies cycle.LastReplies
	// wakeLaunch replaces the real launch when a done card is woken. Tests only. See keep.go.
	wakeLaunch func(shared.LaunchRequest) (*store.Task, error)
	// acProbe knows which runners take --autocompact. See autocompact.go.
	acProbe *autocompactProbe
	// windingDown is set when shutdown begins. A session ending after it is the
	// wind-down, never somebody deciding. See the session hook's `end`.
	windingDown *atomic.Bool
	// bootResumes is resume id to the card on the reopen list that takes it,
	// for the length of one reopen pass. See reopenSaved.
	bootResumes sync.Map
	// modelWaits is card id to a /model switch the input gate has not let through
	// yet. See modelswitch.go.
	modelWaits sync.Map
	// modelLocks is card id to the mutex one switch holds. See modelLock.
	modelLocks sync.Map
	// endedMarks is card id to the moment it ended with atrium_done or atrium_blocked. See endonce.go.
	endedMarks sync.Map

	// apiLog is every request this room serves, on both listeners. See apilog.go.
	apiLog     *apilog.Recorder
	apiLogOnce sync.Once

	opts Options
	st   *store.Store
	ap   *api.Server
	// prr runs pull request reviews. See prrunner.go.
	prr *pulls.PRRunner
	// forgeLogins is the forge login per host, for the sentence a repository it cannot see gets.
	forgeLogins forge.Logins

	// mergedCulling is set while the sweep is culling due workers, so a slow
	// exit is not started twice by the next tick. See mergedcull.go.
	mergedCulling atomic.Bool
	// landed is why landed workers are still here, and landedSweeping is set while that pass runs. See landed.go.
	landed         landedState
	landedSweeping atomic.Bool

	// perms holds the hook connections parked on a permission answer. See
	// permwait.go.
	perms *permWait

	// sup holds the runners atrium owns, when a harness launches in pty mode.
	sup *supervisor
	// starting holds the ids of cards whose launch has not finished, so the board can draw them as starting.
	starting sync.Map

	// The pty host link. See hostterm.go.
	ph hostLink
	// cmem is each card's memory, read from the pty host. See cardmem.go.
	cmem cardMem
	cpu  cardCPU
	// stopRunners is set by a stop that was asked to end every runner, host-held ones included (`atrium stop
	// --runners`). Unset, a stop leaves the runners the pty host holds up. See stopSupervised.
	stopRunners atomic.Bool
	// stopAsked is what the first shutdown request asked for (stopAskedNone, Plain or Runners), claimed by
	// compare-and-set so a later request cannot change stopRunners under a stop in flight. See handleShutdown.
	stopAsked atomic.Int32
	// listening is the ports this room's own listeners bound, which a port preview never forwards to.
	listening atomic.Pointer[map[int]bool]
	// gatePoll and gateGiveUp override the short gate's timings when set. Zero is the default, see stopkeep.go.
	gatePoll, gateGiveUp time.Duration
	// afterSweepHold runs right after the folder sweep takes a home's launch keys, for a test to begin a stop there.
	afterSweepHold func()
	// typingGiveUp overrides how long a stop waits for typing to stop. See drafts.go.
	typingGiveUp time.Duration
	// hooksIn counts the turn-end and session hook calls being answered, which the short gate waits out.
	hooksIn atomic.Int32
	// hostInJob and hostBuild are what the host's probe said when this daemon connected. A host inside the room
	// task's job object dies with it, so a stop that leaves runners up would end them anyway. See stopkeep.go.
	hostInJob atomic.Bool
	hostBuild atomic.Value

	// humanTouched is when each card's human touch was last written, so a run
	// of keystrokes costs one map lookup each and one store write a minute. See
	// humanTouch in park.go.
	humanTouched sync.Map
	// decideWho is who is deciding a permission while the decide route resolves
	// it: permission id to decider. Held only for the call. See decideBy.
	decideWho sync.Map
	// idle is what the idle parking tick remembers between ticks: a handoff under
	// way, and the idle clock a handoff turn must not move. See idletick.go.
	idle idleParks

	// roomView is the last size a viewer agreed on for any runner, loaded from
	// the store on first use. See roomsize.go.
	roomMu     sync.Mutex
	roomView   viewport
	roomLoaded bool

	// act holds what each runner is doing right now, in memory only. See
	// docs/runtime/activity-design.md.
	act *activityTracker
	// mv is how moving a joined session into atrium reaches the process. See movein.go.
	mv moveIn
	// esc is which agent-launched cards the board should hear about, and how
	// many times it has. In memory, like the activity it is derived from: a
	// restart recomputes it on the next tick. See a2a.go.
	esc escalations
	// Which agent-launched cards have crossed the worker budget. See workerpolicy.go.
	budgets budgetMarks
	// scans is the last screen read of each quiet card. See launchstuck.go.
	scans termScans
	// looksIdleFired counts every looks-idle firing since start. See looksidle.go.
	looksIdleFired atomic.Int64
	// login is whether claude's login here is revoked. See loginneeded.go.
	login loginState
	// toolchain is what the last launch's PATH lacked. See toolchain.go.
	toolchain toolchainState

	// settle is how long this daemon still calls an arriving card part of its
	// own restart rather than news. See settling.go.
	settle settling

	// reattached closes when startup has re-adopted the pty host's runners. The reaper waits on it when non-nil.
	reattached chan struct{}

	// sweepStash stands in for StashTo in the folder sweep when set. See endedfolders.go.
	sweepStash func(ctx context.Context, card, dir, branch string) (string, string, error)
	disk       diskWatch
	host       hostWatch

	// up holds the runner version lookups in flight, so a wave of launches
	// produces one request. See runnerupdate.go.
	up updates

	// peerLimit bounds how often one session may message others. In memory,
	// because the thing it bounds is a runaway session and a session does not
	// outlive the daemon either.
	peerLimit *peerLimiter
	// wakeLimit bounds how often one launcher wakes its finished workers.
	wakeLimit *peerLimiter

	// itemPush is the one pass at a time that carries items to the hub. See item_hub.go.
	itemPush itemPush
	// taskOwe keeps a task event's record-send-clear whole, so a flush never sends it a second time.
	taskOwe sync.Mutex
	// roomEvents is the one pass at a time that carries the room's held hub writes. See room_events.go.
	roomEvents roomEventPush
	// taskHandled is the task cards whose end is already being filed, by a capture or by a failure. See task_capture.go.
	taskHandled sync.Map
	// poolFeed is the one pass at a time that types queued items to a pool's idle cards. See item_pool.go.
	poolFeed poolFeeder

	// pending retries the on-screen delivery of peer messages the gate would not
	// take right now, on a widening backoff. In memory, because the durable copy
	// is the queued message row and the hooks deliver that whatever this does.
	// See pendinginject.go.
	pending *pendingInjector

	// inCtx is what reached each card in its latest turn, handed back after a new context. See contextlog.go.
	inCtx *contextLog

	// ctx is each live Claude card's context size, read from its transcript.
	// See contextsize.go.
	ctx *contextSizes
	// output is when each card's transcript last gained a reply. See outputat.go.
	output outputTimes

	// announced is every conversation id a SessionStart announced for a card
	// (key "card|id"), and resumeNoted the refusals already written onto a
	// card's history, so a Stop every turn does not repeat itself. See
	// resumeclaim.go.
	announced   sync.Map
	resumeNoted sync.Map
	// handed is agent name to the handForward of a session started by hand whose card another room holds. See hand.go.
	handed sync.Map

	// usage records every Claude card's token use, a row per turn. See usage.go.
	usage *usageTracker
	// pause is the accounts at a usage limit and the cards waiting for the reset. See usagepause.go.
	pause *usagePause
	// opencode reads opencode cards' sessions, made on first use. See opencodereader.go.
	opencode     *opencodeReader
	opencodeOnce sync.Once

	// limitLast is the last limit figure kept per card and kind, so a repeated
	// statusline post writes nothing. See keepLimitReadings.
	limitMu   sync.Mutex
	limitLast map[string]string
	// limitHigh is the highest percent seen per limit kind and reset minute.
	limitHigh map[string]int

	// ledgerDirty asks the snapshot writer to rewrite work-ledger.md. One slot,
	// so any number of changes while a write is under way are one more write.
	// See ledger.go.
	ledgerDirty chan struct{}

	// unseen holds the cards whose latest turn nobody has seen, so an operator
	// keystroke can answer "does this see a turn" from memory. The durable copy
	// is the turn_seen table. See seen.go.
	unseen sync.Map

	// stop is how a shutdown request reaches the wind-down Run is waiting on.
	stop *stopper

	// launching serializes the check-then-spawn region of a launch, keyed by the
	// card and the resume id. Without it two restarts or launches onto one card
	// both pass the "is a runner live" guard before either registers, and both
	// resume the same conversation. See keyedmutex.go and launch.go.
	launching *small.KeyedMutex
	// startedAt is when a launch last put a runner onto a card, keyed by card id,
	// so a repeat of that launch answers with the card rather than a refusal. See
	// repeatLaunch in launch.go.
	startedAt *sync.Map
	// bootAt fences reopenLostRuns off the runs this daemon starts while it is still sweeping the last one's.
	bootAt time.Time
	// kept is the cards a wake is delivering held messages to. See injectKept.
	kept sync.Map
	// cycleHeld is the operator's messages held through a new-context cycle. See heldForCycle.
	cycleHeld sync.Map

	// closeOnce guards releasing the store, so the shutdown path and a caller's
	// deferred Close cannot both close the database. See closeDB.
	closeOnce sync.Once
	// exits counts the awaitExit goroutines still running. A runner leaves the supervisor BEFORE its exit is filed,
	// so "no runner left" does not mean "nothing is writing"; a test waits on this before it closes the store.
	exits sync.WaitGroup
	// activity counts the onActivity goroutines handleActivity detached after its reply, so a test can wait for them.
	activity sync.WaitGroup
	// capLoop counts the capability loop, which writes its results file beside the database after ctx ends.
	capLoop sync.WaitGroup

	// gone is what the reaper remembers about worktrees that have vanished. See
	// worktreegone.go.
	gone goneWatch

	// dict is the warm whisper-server push-to-talk asks. See dictate.go.
	dict dictate.Engine

	mu          sync.Mutex
	agentServer *http.Server

	// ControlMCP serves atrium-control on /mcp, for a card the room proved. Nil serves nothing. See mcphttp.go.
	ControlMCP http.Handler
}

// StateDir returns the directory atrium keeps its own state in: a hub folder
// under WORKTREE_ROOT when that is set, otherwise ~/.atrium.
//
// No hardcoded drive path. One machine's layout is not a default for another,
// and a home directory exists everywhere.
//
// The `hub` segment stays. It is where every existing database with
// WORKTREE_ROOT set already lives, and a daemon that opens a new empty
// database shows a board that has lost every card.
func StateDir() string { return cardroot.StateDir() }

// DefaultDBPath puts the database next to the rest of atrium's state.
func DefaultDBPath() string {
	dir := StateDir()
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".atrium")
		} else {
			dir = "."
		}
	}
	return filepath.ToSlash(filepath.Join(dir, "atrium.db"))
}

// RoomDataNames is everything a room keeps beside its database, which `atrium room move` carries with it. A name the
// daemon joins onto filepath.Dir(DBPath) belongs here, except scrap, which is emptied on every start.
var RoomDataNames = []string{store.LedgerFileName, reopenFile, carryDirName, "reviews", "icons", "cards",
	"lean-plugins", "docshares", "identities", "zrok", cycle.HandoffDirName}

// New opens the store and builds the daemon. A storage failure here is fatal
// by design: the daemon refuses to start rather than run without durable state.
func New(opts Options) (*Daemon, error) {
	return newWith(opts, nil)
}

// newWith is New with a last word on the daemon's hooks, which only a test has. See hooks.go.
func newWith(opts Options, tune func(*hooks)) (*Daemon, error) {
	if opts.LongPoll == 0 {
		opts.LongPoll = time.Minute
	}
	if opts.DBPath == "" {
		opts.DBPath = DefaultDBPath()
	}
	if dir := filepath.Dir(opts.DBPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", dir, err)
		}
		// MkdirAll leaves an existing directory as it was, so a room made
		// before this was 0700 is tightened here. The directory holds the
		// session key, the OIDC secret and every card's launch_env.
		if err := os.Chmod(dir, 0o700); err != nil {
			log.Printf("[atrium] chmod %s: %v", dir, err)
		}
	}
	st, err := store.Open(opts.DBPath)
	if err != nil {
		return nil, err
	}
	// Review run folders live beside the database unless the reviews_root setting
	// says otherwise.
	st.DefaultReviewsRoot = filepath.Join(filepath.Dir(opts.DBPath), "reviews")
	d := &Daemon{
		hk: defaultHooks(), opts: opts, st: st, perms: newPermWait(), ap: api.New(st),
		sup: newSupervisor(), act: newActivityTracker(), stop: newStopper(),
		peerLimit:   newPeerLimiter(),
		wakeLimit:   newWakeLimiter(),
		launching:   small.NewKeyedMutex(),
		windingDown: new(atomic.Bool),
		startedAt:   new(sync.Map),
	}
	d.Publish = d.publishCard
	d.initServices()
	d.ph.opts.Build = opts.HostBuild
	d.ph.opts.Exe = rolebin.InstalledFrom(opts.AtriumExe)
	if tune != nil {
		tune(&d.hk)
	}
	{
		home, err := os.UserHomeDir()
		if opts.LocationFile != "" {
			// A room with its own address file is a second one: its mcp.json sits beside its database, never the first room's.
			home, err = filepath.Dir(opts.DBPath), nil
		}
		if err != nil {
			log.Printf("[atrium] atrium-control not wired for claude: %v", err)
		} else {
			if _, serr := os.Stat(filepath.Join(home, ".atrium", "mcp.json")); st.Fresh() || os.IsNotExist(serr) {
				if err := wireControlMCP(st, home, d.hk.AtriumBinary()); err != nil {
					log.Printf("[atrium] atrium-control not wired for claude: %v", err)
				}
			}
			if err := relayControlHTTP(home, d.hk.AtriumBinary()); err != nil {
				log.Printf("[atrium] atrium-control not moved to the relay: %v", err)
			}
		}
	}
	d.HubGit.Cards = &gitsync.CardTokens{Live: d.CardLive}
	d.RestoreHubGit()
	d.pending = newPendingInjector(d)
	d.Wake = cycle.NewWakes()
	d.Holds = cycle.NewHoldState()
	d.Build = cycle.BuildIdentity()
	d.Nctx = cycle.NewNewContexts()
	d.inCtx = newContextLog()
	d.Wrap = cycle.NewRestartWrap()
	d.Nctx.Persist = d.SaveNewContextJournal
	// Input-lag logging as the gear last left it, so a room that restarts keeps
	// timing if it was timing. The variable still wins. See internal/inputlag.
	api.ApplyInputLag(st)
	// Card icons live beside the database, which is the one directory atrium
	// already owns and already backs up with the rest of its state.
	api.IconDir = filepath.Join(filepath.Dir(opts.DBPath), "icons")
	// Pasted files go here when they are not being kept, and the directory is
	// emptied on the way up rather than on the way down. A daemon that was
	// killed never runs its own cleanup, and the guarantee somebody wants from
	// this setting is that the pictures are gone, not that they were deleted
	// tidily.
	api.ScrapDir = filepath.Join(filepath.Dir(opts.DBPath), "scrap")
	// A card's own state, its overlays first. Closing the card deletes its part (api/cardoverlay.go).
	api.CardsDir = filepath.Join(filepath.Dir(opts.DBPath), "cards")
	// Where the lean plugin directories go, in atrium's own state and not a worktree.
	d.hk.leanPluginRoot = filepath.Join(filepath.Dir(opts.DBPath), "lean-plugins")
	if err := os.RemoveAll(api.ScrapDir); err != nil {
		log.Printf("[atrium] could not empty %s: %v", api.ScrapDir, err)
	}
	st.OnHalt = d.onHalt
	api.HeldNoticesOf = d.heldNoticesFor
	api.OwedOf = d.owedFor
	d.ledgerDirty = make(chan struct{}, 1)
	st.OnLedgerChange = d.ledgerChanged
	st.OnLedgerNotice = d.ledgerNotice
	st.RemoteArbiter = d.LauncherRelay
	st.HoldNotice = func(arbiter *store.Task, source string) bool {
		// A REPORT OR AN FYI IS ADDRESSED TO THE LAUNCHER, so it is never parked unseen: it is queued for the
		// end of the launcher's turn. Only an automatic notice that is not a say stays held. See fyi.go.
		if source == NoticeReport || source == NoticeFYI {
			return false
		}
		return holdsNotices(arbiter)
	}
	st.OnRelayHeld = d.KickRelays
	d.ap.BoardDir = opts.BoardDir
	d.ap.CardOfToken = func(tok string) (string, bool) { return d.HubGit.Cards.Check(tok) }
	d.ap.StateDir = filepath.Dir(opts.DBPath)
	d.ap.Decide = d.decide
	d.ap.DecideBy = d.decideBy
	d.ap.Room = opts.Room
	d.ap.Launch = d.launchFromJSON
	d.ap.TaskLaunch = d.taskLaunchFromJSON
	d.ap.NewCardGate = d.drainGate
	d.ap.Kill = d.Kill
	d.ap.EndThrowaway = d.endThrowaway
	d.ap.Closed = d.releaseSentBy
	d.ap.CloseHome = d.closeEmptyHome
	d.ap.RunSource = d.RunSourceNow
	d.ap.Recognise = d.Recognise
	d.prr = pulls.NewPRRunner(st, d.ap.PublishPR, d.prConfig())
	d.ap.PRRunner = d.prr
	d.ap.PRForge = d.prr.ForgeFor
	d.ap.HubSource = func(ctx context.Context, name string) (string, func(), error) {
		if d.HubForge() == nil {
			return "", nil, home.ErrNoHub
		}
		return d.HubSource(ctx, name)
	}
	d.ap.ForgeFailed, d.ap.ForgeWorked = d.ForgeAccessFrom, d.ForgeWorked
	d.ap.SCMClone = d.PrWorktreeClone
	d.ap.SCMHas = d.PrWorktreeHas
	d.ap.CloneFromHub = d.CloneFromHub
	d.ap.BranchCheck = func(repo, branch string) (any, error) { return d.BranchCheck(repo, branch) }
	d.ap.ScopeHub = d.scopeHubRemote
	d.ap.Stash = d.StashTo
	d.ap.HubDelete = d.HubDeleteBranch
	d.ap.HubRefresh = d.HubRefreshBranch
	d.ap.RunAction = d.handleRunAction
	d.ap.CancelPending = d.CancelPending
	d.ap.Settling = d.Settling
	d.ap.LoginNeeded = d.loginHealth
	d.ap.DiskWatch = d.DiskState
	d.ap.DiskFree = d.DiskFree
	d.ap.HostWatch = d.HostState
	d.ap.ToolchainMissing = d.toolchainHealth
	d.ap.ClaudeSettingsIssues = d.claudeSettingsIssues
	d.dict.Conf = d.dictateConf
	d.ap.Dictate = d.dictateText
	d.ap.DictateOff = d.dictateOff
	d.ap.MicChanged = d.micChanged
	d.ap.DictateFirst = d.dict.FirstClip
	d.ap.LoginHandler = d.handleLoginNeeded
	d.ap.LoginStatus = d.handleLoginStatus
	d.ap.RoomAuth = d.handleRoomAuth
	d.ap.DrainAuto = d.drainForAuto
	d.ap.Attach = d.handleAttach
	d.ap.OpenShell = d.handleShellOpen
	d.ap.ShutShell = d.handleShellClose
	d.ap.OlderScrollback = d.handleOlderScrollback
	d.ap.RawScrollback = d.handleRawScrollback
	d.ap.TextScrollback = d.handleTextScrollback
	d.ap.TypingState = d.handleTypingState
	d.ap.LetThrough = d.handleLetThrough
	d.ap.TypeAnyway = d.handleTypeAnyway
	d.ap.ForceClear = d.handleForceClear
	d.ap.Interrupt = d.handleInterrupt
	d.ap.DismissAsks = d.handleDismissAsks
	d.ap.Message = d.handleMessage
	d.ap.Say = d.HandleSay
	d.ap.Move = d.moveHandler()
	d.ap.TaskSays = d.handleTaskSays
	d.ap.Says = d.handleSays
	d.ap.RoomPeers = d.HandleRoomPeers
	d.ap.RoomCard = d.HandleRoomCard
	d.ap.RoomExit = d.HandleRoomExit
	d.ap.RoomLaunch = d.HandleRoomLaunch
	d.ap.Report = d.handleReport
	d.ap.Stamp = d.handleStamp
	d.ap.GitClone = d.HandleGitClone
	d.ap.HubRemote = d.HubRemoteBase
	d.ap.HubGitURL = d.HandleHubGitURL
	d.ap.HubCI = pulls.HubCI(d.HubForge, home.ErrNoHub)
	d.ap.HubAsk = d.HandleHubAsk
	d.ap.RoomCaps = d.handleCapabilities
	d.ap.RoomCapsRun = d.handleCapabilitiesRun
	d.ap.HubCall = d.HubCallFrom
	d.ap.ItemAct = d.handleItemAct
	d.ap.PoolSubmit = d.handlePoolSubmit
	d.ap.RestartWake = d.HandleRestartWake
	d.ap.Need = d.handleNeed
	d.ap.Gate = d.handleSetGate
	d.ap.Hold = d.HandleHold
	d.ap.NewContext = d.HandleNewContext
	d.ap.Resume = d.handleResume
	d.ap.Park = d.handlePark
	d.ap.MoveIn = d.handleMoveIn
	d.ap.SendNote = d.handleSendNote
	d.ap.SwitchModel = d.handleModel
	d.ap.CloneSource = d.handleCloneSource
	d.ap.Shutdown = d.handleShutdown
	d.ap.RestartWrap = d.HandleRestartWrap
	d.ap.RestartPtyHost = d.handleRestartPtyHost
	d.ap.Preflight = d.handlePreflight
	d.ap.HostState = d.handleHostState
	d.ap.ForgeAccess = d.ForgeAlerts
	d.ap.Shelve = d.Shelve
	d.ap.StopRunner = d.StopRunner
	d.ap.StopRunnerBy = d.StopRunnerBy
	d.ap.Cull = func(id, into, tip string) (any, error) { return d.CullProved(id, into, tip) }
	d.ap.HoldCull = d.HoldCull
	d.ap.Homes = d.DiskView
	d.ap.HomeRemove = d.RemoveHome
	d.ap.HomeOpen = d.OpenHome
	d.ap.WorktreesAudit = d.handleWorktreesAudit
	d.ap.GitPush = d.GitPushCtx
	d.ap.Merged = func(into string, branches []string) (any, error) { return d.Merged(into, branches) }
	d.ap.MergeProof = func(dir, ref, into string) (any, error) { return d.MergeProof(dir, ref, into) }
	d.ap.ArchiveWorkers = func(dryRun bool) (any, error) { return d.ArchiveWorkers(dryRun) }
	d.ap.RestartRunner = d.RestartRunner
	d.ap.Unshelve = d.Unshelve
	d.ap.Overlays = d.OverlayViews
	d.ap.SaveOverlay = d.SaveOverlay
	d.ap.StartOverlay = d.StartOverlay
	d.ap.StopOverlay = d.StopOverlay
	d.ap.SetupOverlay = func(kind string, body []byte) (string, error) {
		var req publish.SetupRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return "", err
		}
		return d.SetupOverlay(kind, req)
	}
	d.ap.TeardownOverlay = d.TeardownOverlay
	d.ap.AccessZitiDir = d.ZitiIdentityDir
	d.ap.InspectToken = d.InspectToken
	d.ap.ReserveName = d.ReserveZrokName
	d.ap.Capabilities = func() any { return d.ZitiCapabilities() }
	d.ap.ZrokAccount = func() any { return d.ZrokAccount() }
	d.ap.SetApiEndpoint = d.SetZrokEnvironment
	d.ap.ShareCard = d.ShareCard
	d.ap.StopCardShare = d.StopCardShare
	d.ap.GuestShares = d.GuestShares
	d.ap.MakeDocShare = d.MakeDocShare
	d.ap.DocShareOf = d.DocShareOf
	d.ap.StopDocShare = d.StopDocShare
	d.ap.StopDocShareFor = d.StopDocShareFor
	d.ap.DocShares = d.DocShares
	d.ap.DocShareSetup = d.DocShareSetup
	d.ap.Previews = d.PreviewsAdmin()
	d.ap.AuthConfig = func() any { return d.AuthView() }
	d.ap.SaveAuth = d.SaveAuthBody
	d.ap.Rooms = d.Rooms
	d.ap.RoomCheckIn = d.HandleRoomCheckIn
	d.ap.RoomDecide = d.HandleRoomDecide
	d.ap.RoomJoin = d.RoomJoin
	d.ap.RoomForget = d.HandleRoomForget
	d.ap.Dispatches = d.Dispatches
	d.ap.QueueDispatch = d.QueueDispatch
	d.ap.CancelDispatch = d.CancelDispatch
	d.ap.DispatchResult = d.handleDispatchResult
	d.ap.BuildExport = func() (any, error) { return d.BuildExport() }
	d.ap.ApplyImport = func(body []byte, apply, force bool) (any, error) {
		var in roomconf.Export
		if err := json.Unmarshal(body, &in); err != nil {
			return nil, fmt.Errorf("that is not an atrium configuration: %w", err)
		}
		return d.ApplyImport(&in, apply, force)
	}
	// The board only offers attach for a runner atrium owns, because a window
	// mode launch has no terminal here to show.
	api.IsSupervised = func(taskID string) bool { return d.sup.Get(taskID) != nil }
	api.IsStarting = func(taskID string) bool { _, ok := d.starting.Load(taskID); return ok }
	// Whether this card has a shell open, so the board can offer `open a shell`
	// or `go to the shell` rather than guessing. Asked rather than remembered
	// in the page, because a shell outlives a reload and a board that tracked
	// it itself would be wrong after every restart.
	api.HasShell = func(taskID string) bool { return d.sup.getShell(taskID) != nil }
	api.CloseShellFor = d.CloseShell
	api.CheckLeanGateway = func(name string) error { return checkLeanGateway(d.st, name, os.ReadFile) }
	// How many rings the scrollback setting is being multiplied by right now,
	// so the settings box can say what the number it holds costs in total.
	api.LiveRings = d.sup.ringCount
	// What a runner is doing right now. Held in the daemon, never written down.
	api.ActivityOf = d.activityFor
	// How much context it has burned. Held the same way and for the same
	// reason. See docs/runtime/statusline-telemetry.md.
	api.TelemetryOf = d.telemetryFor
	// Which agent-launched cards are stuck, for the board to ring about. Held
	// the same way. See a2a.go.
	api.EscalationOf = d.escalationFor
	// The after-restart wake waiting on a card.
	d.LoadWakes()
	api.RestartWakeOf = d.WakeFor
	// The deploy hold, and which cards it holds. See roomhold.go.
	d.LoadHolds()
	api.HeldOf = d.HeldFor
	api.UsageHoldOf = d.usageHoldFor
	api.LandedKeptOf = d.landedKeptFor
	api.NewContextOf = d.NewContextFor
	// The cache keep-alive: each card's switch and its current idle stretch,
	// and the per-card switch the board flips. See keepalive.go.
	d.Ka = cycle.NewKeepalive(st)
	d.Ka.AgentFork = func(exe string, args []string) (string, []string) { return d.hk.agentFork(exe, args) }
	d.Ka.CardArgs = func(h *store.Harness, t *store.Task) ([]string, error) { return forkCardArgs(st, h, t, &d.hk) }
	d.Ka.EffortArgs = forkEffortArgs
	d.Ka.ForkEnvOf = keepaliveForkEnv
	d.Ka.Replies = &d.replies
	d.Ka.Broadcast = func(event string, payload any) {
		d.ap.Broadcast(event, payload)
		// The card's row carries its keep-alive, so the board takes it from the task event and not from a list read.
		if m, ok := payload.(map[string]any); ok && event == "keepalive" {
			if id, _ := m["task_id"].(string); id != "" {
				d.publishCard(id)
			}
		}
	}
	d.Ka.Window = func(taskID string) int {
		if t := d.act.telemetry(taskID); t != nil {
			return t.Window
		}
		return 0
	}
	api.KeepaliveOf = d.Ka.View
	api.KeepaliveOfTask = d.Ka.ViewTask
	d.ap.SetKeepalive = d.KeepaliveSet
	// Each card's context size, held the same way. See contextsize.go.
	d.ctx = newContextSizes()
	d.ctx.replies = &d.replies
	d.ctx.heard = func(id string) (int64, time.Time) {
		if tel := d.act.telemetry(id); tel != nil {
			return int64(tel.Used), tel.Since
		}
		return 0, time.Time{}
	}
	d.Ka.Holding = d.Nctx.Holding
	d.Ka.DeployHeld = func(id string) bool { return d.DeployHeld(id) || d.usageHeldID(id) }
	d.Ka.Cold = d.ColdHandoff
	d.Ka.Session = d.ctx.sessionOf
	d.acProbe = newAutocompactProbe(func(exe string) (string, error) { return d.hk.helpRunner(exe) })
	api.ContextSizeOf = d.contextSizeFor
	api.AutocompactOf = d.autocompactFor
	api.RunnerCompactAtK = d.runnerCompactAtK
	api.OutputAtOf = d.outputAtFor
	// Token use on record, read only by a card's details. See usage.go.
	d.usage = newUsageTracker(st)
	d.pause = newUsagePause()
	d.loadUsage()
	d.usage.broadcast = d.ap.Broadcast
	// The worker budget is checked as each row lands. See workerpolicy.go.
	d.usage.afterRow = d.checkBudget
	api.BudgetOf = d.budgetFor
	api.MemOf = d.memFor
	// A keep-alive refresh's row is announced the same way as a turn's.
	d.Ka.Spent = func(u *store.SessionUsage) error {
		d.usage.stamp(u)
		err := st.AddSessionUsage(u)
		if err == nil {
			d.usage.emitRow(u)
		}
		return err
	}
	d.ap.UsageOf = d.usageFor
	d.ap.Replies = func(id string, n int, before time.Time) (any, error) {
		return d.repliesPage(id, n, before)
	}
	d.ap.RepliesAll = func(id string) (any, error) { return d.repliesAll(id) }
	d.ap.Changes = d.changesFor
	// Starting a fixture is spawning a process, which the daemon owns.
	api.StartFixture = d.StartFixtureNow
	// Which turns are unread, carried across the restart. See seen.go.
	d.loadUnseen()
	return d, nil
}

func (d *Daemon) launchFromJSON(body []byte) (*store.Task, error) {
	var req shared.LaunchRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	// Somebody is looking at a dialog waiting for this, which is the one case
	// where the version check is allowed to hold a launch up. Set here rather
	// than read off the body so nothing on the wire can claim it.
	req.Interactive = true
	req.SpawnedBy = launcherFor(req)
	if name, room, err := address.SplitAddress(req.SpawnedBy); err == nil && room != "" && d.otherRoom(room) == "" {
		req.SpawnedBy = name
	}
	if err := d.launchWhileStopping(); err != nil {
		return nil, err
	}
	if err := d.LaunchHeld(req); err != nil {
		return nil, err
	}
	if req.SpawnedBy != store.HumanLauncher {
		if err := d.usageLaunchHeld(req); err != nil {
			return nil, err
		}
	}
	if err := d.launchNeedsLogin(req); err != nil {
		return nil, err
	}
	return d.Launch(req)
}

// decide resolves a permission from a human client. It goes through the parked
// request so the blocked runner is actually released: recording the decision
// without signalling the reply channel the hook is waiting on would leave that
// runner hanging.
func (d *Daemon) decide(permID, decision, reason, command string) (*store.Permission, error) {
	return d.decideBy(permID, decision, reason, command, "")
}

// DecidedByHubAuto is the one decider a caller of the decide route may name:
// the hub's board-wide auto switch (r-020). Everything else a caller sends is
// refused, so no caller can forge a rule's name or another decider.
const DecidedByHubAuto = "global-auto"

// decideBy is decide with the decider named. "" is the operator by hand, as
// always. `by` is stashed for the permission, and whichever path records the
// decision (the parked agent's, or the fallback below) reads it back, so both
// record the same decider.
func (d *Daemon) decideBy(permID, decision, reason, command, by string) (*store.Permission, error) {
	if by != "" {
		d.decideWho.Store(permID, by)
		defer d.decideWho.Delete(permID)
	}
	p, err := d.decideInner(permID, decision, reason, command)
	// A person answering is the human touch. A rule or auto mode answering is
	// not, and never comes through here with DecidedBySelf.
	if err == nil && p != nil && p.DecidedBy == store.DecidedBySelf {
		d.humanTouch(p.TaskID, ViaPermission)
	}
	return p, err
}

func (d *Daemon) decideInner(permID, decision, reason, command string) (*store.Permission, error) {
	if command != "" {
		// Record the rewrite before releasing the agent, so the audit log shows
		// what actually ran rather than what was asked for.
		if err := d.st.RewriteCommand(permID, command); err != nil {
			return nil, err
		}
	}
	if d.decideByStoreID(permID, decision, reason, command) {
		// That called onPermDecided, which recorded it.
		return d.st.GetPermission(permID)
	}
	// Nothing is blocked on it: the agent gave up, or the daemon restarted
	// while the request was pending. Record the decision anyway so the queue
	// does not keep showing it.
	p, err := d.st.DecidePermissionBy(permID, decision, reason, d.decidedBy(permID))
	if err != nil {
		return nil, err
	}
	d.Publish(p.TaskID)
	d.ap.Broadcast("permission", p)
	return p, nil
}

// decidedBy is who is deciding this permission right now: the decider stashed by
// decideBy, else the operator by hand.
func (d *Daemon) decidedBy(permID string) string {
	if v, ok := d.decideWho.Load(permID); ok {
		if by, _ := v.(string); by != "" {
			return by
		}
	}
	return store.DecidedBySelf
}

// Store exposes the store.
func (d *Daemon) Store() *store.Store { return d.st }

// PreviewPort is whether the hub may forward to this loopback port: never one of this room's own listeners, and none
// before they are bound. See api.Server.PreviewPort.
func (d *Daemon) PreviewPort(port int) error {
	own := d.listening.Load()
	if own == nil {
		return errors.New("this room's own listeners are not bound yet")
	}
	if (*own)[port] {
		return fmt.Errorf("port %d is one of this room's own listeners", port)
	}
	return d.ap.PreviewPort(port)
}

// Close releases the database.
func (d *Daemon) Close() error {
	if d.prr != nil {
		d.prr.Stop()
	}
	d.stopOutput()
	return d.closeDB()
}

// closeDB releases the store at most once.
//
// The shutdown path closes it explicitly so the detached room restarter's
// invariant is real rather than incidental (see shutdown and
// cmd/atrium2/restart.go), and a caller that keeps a `defer d.Close()` must not
// then close it a second time. The once makes both callers safe.
func (d *Daemon) closeDB() error {
	var err error
	// The link first, so a daemon torn down leaves the host and its runners up.
	d.ph.close()
	d.closeOnce.Do(func() { err = d.st.Close() })
	return err
}

// runnerFound is api.RunnerFound, a variable so tests can skip a PATH walk
// that costs a stat per entry per runner on every daemon they start.
var runnerFound = api.RunnerFound

// reportRunners says which configured runners this machine actually has.
//
// Printed at startup because PATH is read when the process starts. Installing
// something afterwards is invisible until the daemon is restarted, and a
// runner that fails to launch for that reason gives no hint that a restart is
// the answer.
func (d *Daemon) reportRunners() {
	hs, err := d.st.Harnesses()
	if err != nil || len(hs) == 0 {
		return
	}
	width := 0
	for _, h := range hs {
		if len(h.ID) > width {
			width = len(h.ID)
		}
	}
	log.Printf("[atrium] runners, resolved by explicit path or against this process's PATH:")
	missing := 0
	for _, h := range hs {
		state := "off"
		if h.Enabled {
			state = "on "
		}
		if p := d.hk.runnerFound(h); p != "" {
			log.Printf("[atrium]   %-*s  %s  %s", width, h.ID, state, p)
			continue
		}
		log.Printf("[atrium]   %-*s  %s  NOT FOUND (%s)", width, h.ID, state, h.Exe())
		if h.Enabled {
			missing++
		}
	}
	if missing > 0 {
		log.Printf("[atrium] %d enabled runner(s) cannot start. install them, then restart "+
			"the daemon so it picks up the new PATH.", missing)
	}
}

// onHalt closes the agent-facing listener and leaves it closed.
func (d *Daemon) onHalt(cause error) {
	log.Printf("[atrium] HALTED: %v", cause)
	log.Printf("[atrium] agent listener closing. runners will park on connection-refused and burn nothing.")
	log.Printf("[atrium] fix the cause and restart. atrium will not recover on its own.")
	d.mu.Lock()
	srv := d.agentServer
	d.agentServer = nil
	d.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
	d.ap.Broadcast("halted", map[string]string{"cause": fmt.Sprint(cause)})
	// And as `health`, the event the board reads instead of polling /v1/health.
	d.PublishHealth()
}

// observedFor builds the observed bucket from what the wire name tells us.
// v1 agents send only a name, so that is all there is until the agent learns
// to send a registration payload.
func observedFor(agent string) store.Observed {
	host, _ := os.Hostname()
	return store.Observed{WireName: agent, Runner: "claude", Hostname: host}
}

func (d *Daemon) onPermRequest(req PermissionRequest) (string, *AutoDecision, error) {
	// The runner's own card, when it says so, over a name another card in the same checkout may hold.
	if t := d.ownCard(req.TaskID); t != nil {
		req.Agent, req.NameSource = t.WireName, ""
	}
	req.Agent, req.NameSource = d.outsideName(req.Agent, req.NameSource, req.TaskID, "", req.PID)
	obs := observedFor(req.Agent)
	if req.Runner != "" {
		obs.Runner = req.Runner
	}
	// The runner pid enables OS liveness checks without asking the agent.
	obs.PID = req.PID
	// A nested session inherits the name but must not replace the owning runner pid.
	if req.PID > 0 {
		if t, err := d.st.GetByWireName(req.Agent); err == nil && !d.ownsSession(t, req.PID) {
			log.Printf("[atrium] permission for %s from pid %s, which is not its runner "+
				"(a nested session?): gated, but its pid is not recorded", t.ID, logLine(req.PID))
			obs.PID = 0
		}
	}
	obs.NameSource = req.NameSource
	if wt := observedCwd(req.Cwd); wt != "" {
		obs.Worktree = wt
	}
	task, created, err := d.st.Register(obs)
	if errors.Is(err, store.ErrStaleName) {
		// A stale directory name must still land on a card so the human can answer its request.
		log.Printf("[atrium] permission from %q: name is only held by a finished card, matching it anyway", req.Agent)
		obs.NameSource = ""
		task, created, err = d.st.Register(obs)
	}
	if err != nil {
		return "", nil, err
	}
	if created {
		d.defaultAlias(task.ID, "")
	}
	tool, command := req.Tool, req.Command
	// Permission requests also report activity when the separate activity hook is absent.
	d.act.set(task.ID, ActivityTool, tool)
	if task.ToolHookSeenAt == nil {
		if err := d.st.SawHook(task.ID, store.HookTool); err != nil {
			return "", nil, err
		}
	}
	// A session this room had no card for is nobody's to answer yet, so its runner asks instead of waiting on a board.
	if created {
		d.Publish(task.ID)
		return "", ungated, nil
	}
	// An exact tool id distinguishes retries from later identical commands, while an empty key always asks again.
	key := req.DedupKey
	if id := strings.TrimSpace(req.ToolUseID); id != "" {
		key = store.ExactKey(id)
	}
	p, decided, err := d.st.RecordPermission(task.ID, tool, command, key, req.Details)
	if err != nil {
		return "", nil, err
	}
	if decided {
		// A replay needs an audit event because it reaches the agent as a real answer.
		if err := d.st.AppendEvent(task.ID, store.EventPermDecided, map[string]any{
			"id": p.ID, "decision": p.Decision, "reason": p.Reason,
			"by": "replay", "tool": tool, "command": command,
		}); err != nil {
			log.Printf("[atrium] could not record a replayed decision: %v", err)
		}
		return p.ID, &AutoDecision{Decision: p.Decision, Reason: p.Reason, Command: p.Command}, nil
	}

	// Queued messages precede policy and carry attribution so delivery is not mistaken for a refusal on merit.
	var msgs []*store.Message
	var merr error
	// A call failed for a say is a handoff Write that never lands, so the say waits for the Stop hook.
	if !d.Nctx.Writing(task.ID) {
		msgs, merr = d.takeMessages(task.ID, "permission")
	}
	if merr == nil && len(msgs) > 0 {
		reason := messageBanner(msgs, true)
		if _, err := d.st.DecidePermissionBy(p.ID, "block", reason, store.DecidedByMessage); err != nil {
			return "", nil, err
		}
		d.Publish(task.ID)
		return p.ID, &AutoDecision{Decision: "block", Reason: reason}, nil
	}

	// A paused card must answer for its work or requests would freeze behind a card nobody is watching.
	if task.Status == store.StatusPaused {
		if _, err := d.st.DecidePermissionBy(p.ID, "block", shelvedReason, "paused"); err != nil {
			return "", nil, err
		}
		return p.ID, &AutoDecision{Decision: "block", Reason: shelvedReason}, nil
	}

	// A deploy hold overrides rules and auto mode so held agents park before the room restarts.
	if h := d.DeployHold(); h.Holds(task.ID) {
		reason := d.DeployRefusal(h)
		if _, err := d.st.DecidePermissionBy(p.ID, "block", reason, cycle.DecidedByDeployHold); err != nil {
			return "", nil, err
		}
		return p.ID, &AutoDecision{Decision: "block", Reason: reason}, nil
	}

	// Standing rules retain durable history even when no human prompt appears.
	rule, err := d.st.MatchRule(tool, command, task.Worktree)
	if err != nil {
		return "", nil, err
	}
	if rule != nil {
		// A rule already writes its audit event, and MCP wildcard patterns need the tool name to identify the rule.
		by := rule.Prefix
		if mcprule.Is(rule.Tool) && rule.Prefix == mcprule.AnyInput {
			by = rule.Tool
		}
		if _, err := d.st.DecidePermissionBy(p.ID, rule.Decision, rule.Reason, by); err != nil {
			return "", nil, err
		}
		return p.ID, &AutoDecision{Decision: rule.Decision, Reason: rule.Reason}, nil
	}
	if atriumReadOnly(tool, command) {
		if _, err := d.st.DecidePermissionBy(p.ID, "approve", atriumReadReason, decidedByAtriumRead); err != nil {
			return "", nil, err
		}
		return p.ID, &AutoDecision{Decision: "approve", Reason: atriumReadReason}, nil
	}

	// Auto mode comes last so messages and prior refusals win, with expiry checked here to survive restarts.
	at := time.Now().UTC()
	// Lazy expiry also clears the badge so it cannot keep claiming auto mode is active.
	if task.AutoExpired(at) {
		if err := d.st.SetAutoApprove(task.ID, false); err != nil {
			log.Printf("[atrium] clearing expired auto mode on %s: %v", task.ID, err)
		} else {
			log.Printf("[atrium] auto mode on %s ran out, so it is asking again",
				logLine(task.DisplayTitle()))
			task.AutoApprove, task.AutoUntil = false, nil
			d.Publish(task.ID)
		}
	}
	// Global auto has its own decider so the audit distinguishes board-wide approval from a session choice.
	if global := d.st.GlobalAuto() || d.st.HubAutoLeased(); task.AutoOn(at) || global {
		by, reason := "auto", autoReason
		if global && !task.AutoOn(at) {
			by, reason = "global-auto", globalAutoReason
		}
		if _, err := d.st.DecidePermissionBy(p.ID, "approve", reason, by); err != nil {
			return "", nil, err
		}
		d.ap.Broadcast("permission", p)
		return p.ID, &AutoDecision{Decision: "approve", Reason: reason}, nil
	}

	if err := d.st.SetStatus(task.ID, store.StatusNeedsPermission); err != nil {
		return "", nil, err
	}
	d.Publish(task.ID)
	d.ap.Broadcast("permission", p)
	return p.ID, nil, nil
}

// autoReason is recorded against every request auto mode lets through, so the
// audit log separates "a human said yes" from "nobody was asked".
const autoReason = "auto mode: approved without asking, and recorded"

// globalAutoReason names the board-wide switch rather than the per-session one,
// so an agent told why it was let through says which of the two answered.
const globalAutoReason = "global auto mode: every session is approved without asking, and recorded"

// shelvedReason is handed back to an agent whose request was refused because
// its card is paused, so the agent is told why rather than left waiting.
const shelvedReason = "this task is paused in atrium. resume it to answer requests from it."

// CancelPending answers every outstanding request on a task with a block.
//
// Moving a card out of a waiting state has to answer the question, not just
// hide it. Otherwise the agent stays frozen with nobody coming, and the request
// sits in the queue to be approved later against a situation that has moved on.
func (d *Daemon) CancelPending(taskID, reason string) (int, error) {
	pending, err := d.st.PendingForTask(taskID)
	if err != nil {
		return 0, err
	}
	for _, p := range pending {
		// Through decide, so the blocked agent is actually released rather
		// than having its answer written to a row it never reads.
		if _, err := d.decide(p.ID, "block", reason, ""); err != nil {
			return 0, err
		}
	}
	if len(pending) > 0 {
		log.Printf("[atrium] blocked %d pending request(s) on %s: %s", len(pending), taskID, reason)
	}
	return len(pending), nil
}

func (d *Daemon) onPermDecided(permID, decision, reason string) {
	p, err := d.st.DecidePermissionBy(permID, decision, reason, d.decidedBy(permID))
	if err != nil {
		log.Printf("[atrium] decide %s: %v", permID, err)
		return
	}
	// Permission resolved means the runner goes back to work.
	if err := d.st.SetStatus(p.TaskID, store.StatusRunning); err != nil {
		log.Printf("[atrium] status after decision: %v", err)
	}
	d.Publish(p.TaskID)
	d.ap.Broadcast("permission", p)
}

func (d *Daemon) publishCard(id string) {
	t, err := d.st.Get(id)
	if err != nil {
		return
	}
	d.ap.PublishTask(t)
}

// Run serves both listeners until ctx is canceled or a listener fails.
// BoardHandler is the human-facing surface: the JSON API, the event stream, the
// terminal websocket and the board's own files.
//
// EXPORTED SO A ROOM CAN SERVE IT SOMEWHERE ELSE. `internal/link` runs this
// same handler on connections the room dialled out to a hub, which is how the
// board can be restarted without touching a single running agent. It is the
// same handler the loopback listener uses, not a copy and not a subset: a room
// whose hub is down is still a working atrium on its own address, and that is
// the escape hatch the whole split depends on.
//
// NOT the agent listener. That one is a different mux on a different port and
// `docs/fabric/overlays.md` says never to publish it. See `Run` below.
func (d *Daemon) BoardHandler() http.Handler { return d.apiRec().Wrap(d.boardWithHand()) }

func (d *Daemon) Run(ctx context.Context) error {
	d.bootAt = time.Now()
	go d.probeAutocompact()
	discoverTools()
	d.resumePRReviews()
	agentMux := http.NewServeMux()
	agentMux.HandleFunc("/permission", d.handedOn("/permission", d.handlePermission))
	agentMux.HandleFunc("/session", d.handedOn("/session", d.countHook(d.handleSession)))
	agentMux.HandleFunc("/gate", d.handedOn("/gate", d.handleGate))
	agentMux.HandleFunc("/contract", handleContract)
	agentMux.HandleFunc("/stop", d.handedOn("/stop", d.countHook(d.handleStop)))
	agentMux.HandleFunc("/activity", d.handedOn("/activity", d.handleActivity))
	agentMux.HandleFunc("/telemetry", d.handleTelemetry)
	// A session declaring its work over, which nothing could say before.
	agentMux.HandleFunc("/finish", d.handedOn("/finish", d.countHook(d.handleFinish)))
	agentMux.HandleFunc("/ready", d.HandleReady)
	// The other half of finish: a session saying it is stuck and what it needs,
	// on its card for a human or routed to a named peer.
	agentMux.HandleFunc("/help", d.handleHelp)
	// And the return leg, which is the same bus carrying an answer back and
	// taking the question off the card it was on.
	agentMux.HandleFunc("/answer", d.handleAnswer)
	// Sessions addressing each other. On the AGENT listener, because that is
	// what a session can already reach, and `docs/fabric/overlays.md` says never to
	// publish this port. A peer bus is the first feature that gives anybody a
	// reason to want it reachable, and the answer is still no: two machines
	// talking is the forum's job, not this one's.
	agentMux.HandleFunc("/peers", d.handlePeers)
	agentMux.HandleFunc("/tell", d.handleTell)
	// AN SSH STREAM to another room's sshd through the hub, upgraded to raw bytes. See stream.go.
	agentMux.HandleFunc("/stream", d.HandleStream)
	agentMux.HandleFunc("/stream/status", d.HandleStreamStatus)
	agentMux.HandleFunc("/hubdial", d.HandleHubDial)
	agentMux.HandleFunc("/hooks-changed", d.HandleHooksChanged)
	// The room's stable hub remote: a card's git reaches the hub's store through here, on its own token, and
	// the token opens this route and no other. See hubremote.go.
	agentMux.Handle(gitsync.HubRemotePrefix, d.HubRemote())
	agentMux.HandleFunc("/mcp", d.serveMCP)

	// THE BROWSER EDGE on both: a web page on this machine cannot write here,
	// rebind a name onto it, or open a terminal. See internal/edge.
	agentSrv := &http.Server{Addr: d.opts.AgentAddr, Handler: edge.For(d.opts.AgentAddr,
		d.apiRec().Wrap(logged(calllog.New(StateDir(), "room-calls.log", 0), d.RoomName, agentMux)))}
	humanSrv := &http.Server{Addr: d.opts.HumanAddr, Handler: edge.For(d.opts.HumanAddr, seenhost.Handler(d.BoardHandler()))}

	d.mu.Lock()
	d.agentServer = agentSrv
	d.mu.Unlock()

	agentLn, err := net.Listen("tcp", d.opts.AgentAddr)
	if err != nil {
		return fmt.Errorf("agent listener: %w", err)
	}
	d.SetAgentAddr(agentLn.Addr())
	// NO BOARD OF ITS OWN, when asked for with `-`.
	//
	// A room attached to a hub is reached through that hub, and its loopback
	// board is a second address showing the same thing. For a room running
	// INSIDE a hub there is not even a fallback argument for it: they are one
	// process, so a hub that is down takes the loopback board with it.
	//
	// `-` rather than empty, because empty is a valid address meaning every
	// interface on a random port, which is the opposite of what somebody
	// leaving this blank would want.
	var humanLn net.Listener
	if strings.TrimSpace(d.opts.HumanAddr) != "-" {
		humanLn, err = net.Listen("tcp", d.opts.HumanAddr)
		if err != nil {
			_ = agentLn.Close()
			return fmt.Errorf("human listener: %w", err)
		}
		// The profiler, on this listener only and only when it is loopback.
		// See pprof.go.
		humanSrv.Handler = roomconf.WithProfiling(humanSrv.Handler, humanLn)
	}
	own := map[int]bool{agentLn.Addr().(*net.TCPAddr).Port: true}
	if humanLn != nil {
		own[humanLn.Addr().(*net.TCPAddr).Port] = true
	}
	d.listening.Store(&own)

	// `addressOf`, not concatenation. An address that already names a host,
	// which is what `atrium preview` passes, came out as
	// `http://localhost127.0.0.1:53895`.
	log.Printf("[atrium] agents  -> %s", roomconf.AddressOf(d.opts.AgentAddr))
	if strings.TrimSpace(d.opts.HumanAddr) == "-" {
		log.Printf("[atrium] board   -> none of its own. reached through the hub")
	} else {
		log.Printf("[atrium] board   -> %s", roomconf.AddressOf(d.opts.HumanAddr))
	}
	log.Printf("[atrium] state   -> %s", d.opts.DBPath)
	// WHAT A SHELL WILL OPEN AS, said once at startup rather than discovered
	// by opening one. The search looks at PATH, so the answer is a property of
	// the machine the daemon is running on and nobody can guess it from
	// outside. Somebody whose board gave them the wrong shell needs to know
	// what was FOUND before they can say what to use instead, and the
	// `shell_command` setting is where they say it.
	log.Printf("[atrium] shell   -> %s", shellpick.Chosen())

	// Before the address file is overwritten, since the previous one is what
	// says which database the last daemon used.
	_, ranBefore := d.previousDB()
	d.warnIfDifferentDatabase()

	// Written once both listeners are bound, so the file never advertises an
	// address that failed to open.
	d.WriteLocation()
	defer d.ClearLocation()

	// A new database is indistinguishable from every card and every rule having
	// vanished. WORKTREE_ROOT unset once sent the path to the home directory,
	// and a hundred and twenty five rules appeared to be gone.
	d.reportRunners()

	// Cards a crash interrupted mid-turn, read before the reaper or a reopen
	// moves their status. See unexpectedexit.go.
	d.noteCrashMidTurn()

	if d.st.Fresh() && !ranBefore {
		log.Printf("[atrium] first run here: made a new database at %s. The board starts empty.", d.opts.DBPath)
	} else if d.st.Fresh() {
		log.Printf("[atrium] ---------------------------------------------------------------")
		log.Printf("[atrium] THIS IS A NEW DATABASE. There was no file at that path, so one")
		log.Printf("[atrium] was created. The board will be empty and you will have no rules.")
		log.Printf("[atrium] If you expected your existing state, you are pointed at the")
		log.Printf("[atrium] wrong path. Check WORKTREE_ROOT, or pass --db explicitly.")
		log.Printf("[atrium] ---------------------------------------------------------------")
	}
	// Free liveness: ask the operating system whether each runner still
	// exists, rather than asking the runner.
	if !d.opts.Passive {
		d.reattached = make(chan struct{})
		go d.folderSweeper(ctx, FolderSweepStart, FolderSweepEvery)
		go d.cruftLoop(ctx)
		go d.incomingSweeper(ctx, IncomingSweepStart, IncomingSweepEvery)
		go d.diskWatcher(ctx, DiskWatchStart, DiskWatchEvery)
		go d.hostWatcher(ctx, HostWatchStart, HostWatchEvery)
		go d.dictateWarm(ctx)
		go d.localServeLoop(ctx)
	}
	go d.reap(ctx, ReapEvery)
	// The room's own stats, pushed to the board. See roomstats.go.
	d.startRoomStats(ctx)
	go d.SizeLoop(ctx)
	go d.cardMemLoop(ctx)
	// Handing the space a prune or an event roll-off freed back to disk, a
	// bounded batch at a time while the room stays live. A no-op on an older
	// database not in incremental auto_vacuum mode. See vacuum.go.
	go d.vacuumLoop(ctx, VacuumEvery)
	// A say typed into a runner's queued box is read when its transcript shows the box drained. See typedproof.go.
	go d.typedProofLoop(ctx)
	go d.hooklessLoop(ctx)
	// The commands that find work. Its own loop rather than the reap ticker,
	// because a source runs on the interval its own row names and the reaper
	// asks one question at one rate. Nothing here can halt anything: intake is
	// a suggestion, and a source that fails says so on its row.
	go d.sourceLoop(ctx)
	// EVERYTHING BELOW THIS REACHES OUTSIDE THE PROCESS, and a passive daemon
	// does none of it. See `Options.Passive`: a preview opened on a COPY of
	// somebody's database inherits their fixtures and their shares, and the
	// first thing it did was spawn their runners and try to take their zrok
	// name off them. A board being looked at must not act on what it is
	// drawing.
	if !d.opts.Passive {
		// Everything below puts cards back that were here before. Say so, so
		// the board re-seeds rather than announcing each one as news. See
		// settling.go, and note this opens BEFORE the goroutine: a window that
		// started inside it would race the first fixture.
		d.settle.begin()
		// Probes what is due and reads the hub's declared list. See capabilities.go.
		// Run does not return until the loop has stopped, because it writes beside the database.
		capCtx, stopCap := context.WithCancel(ctx)
		d.capLoop.Add(1)
		go func() { defer d.capLoop.Done(); d.capabilityLoop(capCtx) }()
		defer func() { stopCap(); d.capLoop.Wait() }()
		// Say so on the stream, and say again when the window closes. See health.go.
		go d.WatchSettle(ctx)
		// Terminals that come up with the daemon, and then the ones that were
		// simply open when it stopped. In the background, so a runner that is
		// slow to start cannot delay the board answering: a board that is not
		// up yet looks like a hang, a terminal that is not open yet does not.
		//
		// IN THAT ORDER. A fixture card is on the reopen list too, and the
		// fixture is what pins it, themes it and decides how it resumes. See
		// `reopenSaved`.
		// A deploy hold this room restarted under is lifted before any runner
		// starts, so every wake it queues is newer than the runner that takes it.
		// See roomhold.go.
		d.LiftAtStartup()
		// Before any runner is reopened: a clear the last process left half done.
		d.EndAbandonedNewContexts()
		go func() {
			// Cleared at the end of this function and nowhere else.
			//
			// Without it the window closes in the gap BETWEEN the two stages:
			// `startFixtures` empties the set it named, and `reopenSaved` has
			// not named its own yet, so for an instant nothing is pending and
			// the board decides the restart is over. That instant is where the
			// arrivals it was supposed to swallow actually land.
			defer d.settle.arrived(settleBoot)
			// Terminals a pty host kept while no daemon was here, BEFORE fixtures so a card that already has
			// a live runner is not started a second time. Whatever the setting says: off is the rollback, and a
			// host still holding runners must be picked up or the next start would run a second copy of each.
			d.waitForHost()
			d.holdBootActivity()
			d.reattachRuns()
			close(d.reattached)
			d.startFixtures()
			d.reopenSaved()
			d.reopenLostRuns()
			// Throwaways whose session ended when the last daemon did, so
			// nothing was there to clean up after them. Last, because it reads
			// which cards have a runner and the two calls above are what
			// decide that. See throwaway.go.
			d.sweepThrowaways()
			// What the inventory lists that no live card holds, once the cards above are back. It marks what is
			// gone and lists the rest for the board. Nothing is removed. See api/sweep.go.
			d.ap.EmptyTrash(ctx)
			d.ap.Sweep(ctx)
			d.ap.EmptyTrashEvery(ctx, time.Hour)
		}()
		// Sessions that were lent out when the last daemon went down. A
		// restart is not the operator withdrawing a link, so the address comes
		// back up rather than the link going dead. Anything whose runner is
		// not up yet is left to `EnsureCardShare`, on the path a runner takes.
		d.RestoreCardShares()
		d.RestoreDocShares()
		// And whatever is recorded against cards that have since been pruned,
		// which nothing else can see: the board draws cards, and the card is
		// what went. Only names atrium reserved and recorded, never anything
		// else on the account.
		go d.SweepDeadCardShares()
	}
	// Cards named before atrium asked git. Once, at startup, rather than on
	// registration: registration runs on every hook of every session, and a
	// directory in no repository would re-answer that question forever.
	if n, err := d.st.BackfillGitInfo(); err != nil {
		log.Printf("[atrium] could not name cards from their repositories: %v", err)
	} else if n > 0 {
		log.Printf("[atrium] named %d card(s) from their repository and branch", n)
	}
	if n := d.BackfillHomeOrigins(); n > 0 {
		log.Printf("[atrium] gave %d card home(s) the forge repo their clone's origin names", n)
	}
	// Resident sessions named before a name became a default alias: saorch
	// takes `@saorch`. Once, ever. See store.BackfillDefaultAliases.
	if n, err := d.st.BackfillDefaultAliases(); err != nil {
		log.Printf("[atrium] could not give cards their default aliases: %v", err)
	} else if n > 0 {
		log.Printf("[atrium] gave %d card(s) the alias their name makes", n)
	}
	// The work ledger: the one-time backfill, the items no exit path reached,
	// and the snapshot beside the database. See ledger.go.
	d.startLedger()
	d.redeliverHeldFyis()
	go d.ledgerWriter(ctx)
	// Wakes queued before the restart, typed in as their cards come back. A
	// passive board brings nothing back, so it has nothing to type into.
	if !d.opts.Passive {
		go d.WakeLoop(ctx)
		// A deploy hold nobody redeployed under is lifted when it runs out.
		go d.HoldLoop(ctx)
		// Idle caches kept warm. A passive board spends nothing on anybody's
		// behalf. See keepalive.go.
		go d.Ka.Loop(ctx)
	}
	log.Printf("[atrium] ready. ctrl-c to stop.")

	errCh := make(chan error, 2)
	go func() {
		err := agentSrv.Serve(agentLn)
		// A halt closes this listener, so its shutdown is not an error to exit
		// on.
		if errors.Is(err, http.ErrServerClosed) {
			return
		}
		errCh <- fmt.Errorf("agent listener: %w", err)
	}()
	if humanLn != nil {
		go func() {
			err := humanSrv.Serve(humanLn)
			if errors.Is(err, http.ErrServerClosed) {
				return
			}
			errCh <- fmt.Errorf("human listener: %w", err)
		}()
	}

	select {
	case <-ctx.Done():
		log.Printf("[atrium] interrupt received, shutting down")
	case <-d.stop.ch:
		// The same wind-down as ctrl-c, reachable from anywhere the board is.
		// Killing the process takes every supervised runner with it.
		log.Printf("[atrium] stopping: %s", d.stop.why())
	case err := <-errCh:
		log.Printf("[atrium] listener failed, shutting down: %v", err)
		d.shutdown(agentSrv, humanSrv)
		return err
	}
	d.shutdown(agentSrv, humanSrv)
	return nil
}

// shutdown closes both listeners and says what it is doing at each step.
// Agents parked in a long poll keep the connection open until the poll expires,
// so this can take several seconds. Silence for that long looks like a hang.
func (d *Daemon) shutdown(servers ...*http.Server) {
	start := time.Now()
	// A stop that leaves runners up waits first for the work that lives only in this process, with the listeners and
	// the board still up and new says held. See stopkeep.go.
	d.stop.begin()
	d.typingGate()
	d.shortGate()
	// Every session ends from here on, and none of those endings is somebody
	// deciding. See the session hook's `end`.
	d.windingDown.Store(true)

	// SAY IT IS COMING, BEFORE ANYTHING GOES.
	//
	// Every window has to tell two things apart: a session that ended, and a
	// daemon on its way down. They look identical from a browser, which is why
	// this is announced rather than inferred.
	//
	// Inferring it afterwards cannot be made to work. Asking `/v1/health` gives
	// the wrong answer, because the listener below is still up while every
	// runner is being stopped. Timing out and hoping is what left a popped-out
	// window sitting on a dead terminal until somebody pressed F5.
	//
	// One event, ahead of the teardown, and every window switches into "expect
	// this, and come back" for itself. After it, a socket closing means the
	// restart. Without it, a socket closing means that session ended.
	//
	// FIRST, because `d.ap.Close()` on the next line releases the streams this
	// travels on. Nothing is stopped between here and there.
	d.ap.Broadcast("going-down", map[string]any{
		"why": d.stop.why(), "at": time.Now().UTC().Format(time.RFC3339),
	})
	// A moment for it to reach the sockets. Publishing is a channel send per
	// subscriber and the write happens on their own goroutines, so without this
	// the close below can beat the message onto the wire, which is the one
	// ordering that makes the announcement pointless.
	time.Sleep(120 * time.Millisecond)

	// Release the event streams. Each open browser tab holds one, and Shutdown
	// waits for in-flight requests, so leaving them open is what made the board
	// listener sit out the whole grace period.
	d.ap.Close()

	// Any share goes with the board it publishes. An address that outlives
	// what it points at answers with a connection refused, which reads as the
	// overlay being broken.
	d.CloseOverlays()

	// The deferred-injection retries stop first, so a backoff timer cannot fire
	// against a store that is closing under it. The queued messages stay on disk
	// and the next daemon's hooks deliver them. See pendinginject.go.
	if d.pending != nil {
		d.pending.stopAll()
	}
	// And any new-context sequence: its terminal is about to close under it.
	d.Nctx.StopAll()

	// Which runners were mid-turn, read before they are stopped: a runner that
	// exits files its card dead or done. See unexpectedexit.go.
	d.noteStopMidTurn()

	// Runners atrium owns get a real chance to wind up before their terminal
	// closes underneath them. Ten seconds because an agent mid-turn may be
	// writing a file, and losing that costs far more than a slow shutdown.
	d.stopSupervised(10 * time.Second)

	// Shells get no grace period, and the difference from the line above is the
	// point. A runner may be mid-turn writing a file. A shell is a prompt
	// somebody was reading, and there is nothing in it to lose that ten seconds
	// of waiting would save.
	d.stopShells()
	d.dict.Stop()
	d.saveDrafts()

	if n := d.blockedAgents(); n > 0 {
		log.Printf("[atrium] %d agent connection(s) still parked. they will retry against the "+
			"next daemon, and will not wake their model while waiting.", n)
	}

	// Long polls hold their connection until the client goes away, so give
	// them a bounded window rather than waiting for the full poll timeout.
	grace := 5 * time.Second
	if d.opts.LongPoll > 0 && d.opts.LongPoll < grace {
		grace = d.opts.LongPoll
	}
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()

	names := []string{"agent listener", "board listener"}
	done := make(chan string, len(servers))
	for i, s := range servers {
		if s == nil {
			continue
		}
		name := "listener"
		if i < len(names) {
			name = names[i]
		}
		log.Printf("[atrium] closing %s...", name)
		go func(s *http.Server, name string) {
			if err := s.Shutdown(ctx); err != nil {
				log.Printf("[atrium] %s did not close cleanly: %v", name, err)
			}
			done <- name
		}(s, name)
	}

	for range servers {
		select {
		case name := <-done:
			log.Printf("[atrium] %s closed", name)
		case <-ctx.Done():
			log.Printf("[atrium] gave up waiting after %s, forcing the rest closed", grace)
			for _, s := range servers {
				if s != nil {
					_ = s.Close()
				}
			}
			log.Printf("[atrium] stopped in %s", time.Since(start).Round(time.Millisecond))
			return
		}
	}

	// Release the database before Run returns, so the invariant the detached room
	// restarter relies on is explicit rather than incidental. It treats a free
	// --http port as proof the old room and its sqlite handle are gone, and that
	// was true only because the process exits right after Run returns and the OS
	// releases the handle. Closing it here makes it a thing the code does rather
	// than a thing the OS happens to do. See cmd/atrium2/restart.go's
	// waitForRoomRestart. Idempotent, so a caller's deferred Close is still safe.
	//
	// The address file goes first, because finding the shared copy reads the
	// store. See clearLocation.
	d.ClearLocation()
	if err := d.closeDB(); err != nil {
		log.Printf("[atrium] closing the database: %v", err)
	}

	log.Printf("[atrium] state is on disk at %s", d.opts.DBPath)
	log.Printf("[atrium] stopped in %s", time.Since(start).Round(time.Millisecond))
}

// blockedAgents counts permission requests currently holding an agent still.
func (d *Daemon) blockedAgents() int {
	pending, err := d.st.PendingPermissions()
	if err != nil {
		return 0
	}
	return len(pending)
}

// SetPRClaim gives the PR door its way to the hub's claim table. Called once the link is built, as SetHubGit is. Nil is
// a room with no hub.
func (d *Daemon) SetPRClaim(f func(ctx context.Context, ask api.PRClaimAsk) (api.PRClaimReply, error)) {
	d.ap.ClaimPR = f
}

// SetHubLink says how to read the state of this room's link to its hub, for GET /v1/hub-link.
func (d *Daemon) SetHubLink(f func() any) { d.ap.HubLink = f }

// SetSSHWizard says how to run the ssh wizard's read only checks, for GET /v1/ssh/wizard.
func (d *Daemon) SetSSHWizard(f func(r *http.Request) any) { d.ap.SSHWizard = f }

// SetPackSync says how to start applying the hub's agent pack now, and why the last apply failed.
func (d *Daemon) SetPackSync(start func(), failed func() string) {
	d.ap.PackSync, d.ap.PackSyncFailed = start, failed
}

// ReconcilePRClaims asks the hub about the PR rows made while it could not be reached. The room's attach calls it.
func (d *Daemon) ReconcilePRClaims() { d.ap.ReconcilePRClaims() }

// resumePRReviews hands the runner the reviews the last daemon was cut in the middle of. Nothing runs at start, so a
// row in fetching or running is one that died with it. Each goes back to queued and is started: the runner reuses the
// steps its folder holds.
func (d *Daemon) resumePRReviews() {
	if d.prr == nil {
		return
	}
	ids, err := d.st.RequeueInterruptedPRs()
	if err != nil {
		log.Printf("[atrium] pr reviews: not resumed: %v", err)
	}
	for _, id := range ids {
		d.prr.Start(id)
	}
}

// EnrollZitiInto is publish.EnrollZitiInto, kept here for the CLI.
func EnrollZitiInto(token, name, dir string) (string, string, error) {
	return publish.EnrollZitiInto(token, name, dir)
}

// initServices builds the features that left Daemon. They read the daemon's state at call time.
func (d *Daemon) initServices() {
	d.hublinkService = hublink.New(hublink.Config{
		St: d.st,
		Calls: hublink.Calls{
			RecordSay: func(v store.Say, text string) string { return d.recordSay(v, text) },
			OtherRoom: func(room string) string { return d.otherRoom(room) },
			Liveness:  func(t *store.Task) store.Liveness { return d.liveness(t) },
			WriteMissNote: func(w http.ResponseWriter, from, name, door, text, when string, reply bool, note string) {
				d.writeMissNote(w, from, name, door, text, when, reply, note)
			},
			SenderTask:          func(from string) string { return d.senderTask(from) },
			KickItems:           func() { d.kickItems() },
			RoomName:            func() string { return d.RoomName() },
			ItemSayRefused:      func(from string) bool { return d.itemSayRefused(from) },
			WriteItemSayRefused: writeItemSayRefused,
			HandoutFor:          func(rep hublink.RoomReport) []dispatchHandout { return d.handoutFor(rep) },
			HandleMessage:       func(w http.ResponseWriter, r *http.Request) { d.handleMessage(w, r) },
			DoneBySay:           func(sender *store.Task, text string) { d.doneBySay(sender, text) },
			WithSayTrace:        withSayTrace,
			PromptKind:          promptKind,
			Nat:                 func(kind publish.OverlayKind) *publish.Native { return d.Nat(kind) },
			ZitiConfig:          func() publish.ZitiConfig { return d.ZitiConfig() },
			DefaultBackend:      func() string { return d.DefaultBackend() },
			Publish:             func(id string) { d.Publish(id) },
			RelayKeep:           func() time.Duration { return d.hk.RelayKeep },
			PeerAllow:           func(from string) bool { return d.peerLimit.allow(from) },
			HumanAddr:           func() string { return d.opts.HumanAddr },
		},
	})
	d.Service = publish.New(publish.Config{
		St: d.st, Ap: d.ap, Sup: d.sup, Publish: func(id string) { d.Publish(id) }, Hub: d.hublinkService.HubCall,
		Opts: func() publish.Options {
			return publish.Options{HumanAddr: d.opts.HumanAddr, Room: d.opts.Room, DBPath: d.opts.DBPath}
		},
	})
	d.roomconfService = roomconf.New(roomconf.Config{
		St: d.st, Ap: d.ap,
		Opts: func() roomconf.Options {
			o := d.opts
			return roomconf.Options{AgentAddr: o.AgentAddr, HumanAddr: o.HumanAddr, DBPath: o.DBPath, Room: o.Room,
				RoomDir: o.RoomDir, LocationFile: o.LocationFile, HubDialToken: d.hublinkService.HubDialToken(), Service: o.Service,
				AtriumExe: o.AtriumExe}
		},
		Calls: roomconf.Calls{
			PidAlive:          func(pid int) bool { return d.hk.pidAlive(pid) },
			HealthHalted:      func(h roomconf.HaltReader) (bool, error) { return d.hk.HealthHalted(h) },
			Settling:          d.Settling,
			LoginHealth:       d.loginHealth,
			ToolchainHealth:   d.toolchainHealth,
			ZrokConfig:        d.ZrokConfig,
			ZitiConfig:        d.ZitiConfig,
			SaveOverlayConfig: d.SaveOverlayConfig,
			TaskFor:           d.taskFor,
			Cycle: func(id string) (string, bool, bool) {
				cur := d.Nctx.Get(id)
				if cur == nil || cur.Step == cycle.NewContextFailed {
					if gen, ok := d.Nctx.Revive(id); ok {
						cur = d.Nctx.Get(id)
						go d.RunNewContext(id, gen)
						log.Printf("[atrium] atrium ready from %s after its cycle was cleared, taking it as the ack", id)
					}
				}
				if cur == nil || cur.Step != cycle.NewContextLimit {
					return "", false, false
				}
				return cur.File, true, cur.Acked
			},
			CycleAck: func(id string) bool { return d.Nctx.Ack(id) },
			WrapAck:  func(id string) bool { return d.Wrap.Ack(id) },
			CycleBy:  cycleBy,
			Publish:  func(id string) { d.Publish(id) },
		},
	})
	d.homeService = home.New(home.Config{
		St: d.st, Ap: d.ap,
		Calls: home.Calls{
			Publish:        func(id string) { d.Publish(id) },
			OptAgentAddr:   func() string { return d.opts.AgentAddr },
			Room:           func() string { return d.opts.Room },
			StateDir:       d.hostStateDir,
			HasSession:     func(id string) bool { return d.sup != nil && d.sup.Get(id) != nil },
			NotifyLauncher: func(w *store.Task, source, key, body string) bool { return d.notifyLauncher(w, source, key, body) },
			WaitRunnerGone: func(id string, within time.Duration) bool { return d.waitRunnerGone(id, within) },
			CloseShell:     func(id string) { d.CloseShell(id) },
			LeaveForCull:   func(t *store.Task, res *CullResult) error { return d.leaveForCull(t, res) },
			Culled:         func(t *store.Task, res *CullResult) *CullResult { return d.culled(t, res) },
			EndThrowaway:   func(id string) { d.endThrowaway(id) },
			VisibleLauncher: func(ctx context.Context, w *store.Task, byID, byName, byDir, dir string) *store.Task {
				return d.visibleLauncher(ctx, w, byID, byName, byDir, dir)
			},
			LandedInto: func(dir, branch, into string) (bool, error) {
				// An ended card's home may go when its branch holds nothing of its own, though that is not landed.
				ok, err := landedInto(dir, branch, into)
				return ok || neverCarried(dir, branch), err
			},
			RecordHubBranch: func(card, branch, hubRepo string) { d.recordHubBranch(card, branch, hubRepo) },
			PreflightLook:   func(cmd string) (string, error) { return d.hk.preflightLook(cmd) },
			PreflightRun: func(ctx context.Context, exe string, args []string, out io.Writer) error {
				return d.hk.preflightRun(ctx, exe, args, out)
			},
			PreflightEachFor: func() time.Duration { return d.hk.preflightEachFor },
		},
	})
	d.hk.RunnerSurvives = func(id string) bool {
		r, _ := d.sup.Get(id).(*runner)
		return r != nil && hostOf(r) != nil && !d.stopRunners.Load()
	}
	d.cycleService = cycle.New(cycle.Config{
		St: d.st, Ap: d.ap, Hk: &d.hk.NewContextHooks,
		Calls: cycle.Calls{
			Publish:  func(id string) { d.Publish(id) },
			DBPath:   func() string { return d.opts.DBPath },
			Room:     func() string { return d.opts.Room },
			HomeOf:   func(id string) (store.CardHome, bool) { return d.HomeOf(id) },
			RowDirs:  func(row store.CardHome) home.HomeDirs { return d.RowDirs(row) },
			HasGuest: func(id string) bool { return d.Guests.Get(id) != nil },
			ResetPending: func(id string) {
				if d.pending != nil {
					d.pending.reset(id)
				}
			},
			ContextTokens:   func(t *store.Task) (int64, bool) { return d.ctx.read(t) },
			CycleLimit:      func(t *store.Task) int64 { return d.cycleLimit(t) },
			CycleSubject:    func(t *store.Task) bool { return d.cycleSubject(t) },
			HarnessOf:       func(id string) (*store.Harness, *store.Task) { return d.harnessOf(id) },
			MidTurnInputFor: func(id string) bool { return d.midTurnInputFor(id) },
			TypeLabelledGuarded: func(run Runner, id, banner, text string, ok func() bool) (bool, error) {
				return d.typeLabelledGuarded(run, id, banner, text, ok)
			},
			LabelFor: labelFor,
			TypeLabelledThroughGate: func(run Runner, id, banner, text string) (bool, error) {
				return d.typeLabelledThroughGate(run, id, banner, text)
			},
			TakeInContext:   func(id string) []shared.DeliveredSay { return d.takeInContext(id) },
			RequeueCarried:  func(id string, c []shared.DeliveredSay) { d.requeueCarried(id, c) },
			ItemMissed:      func(id string, c []shared.DeliveredSay) []shared.DeliveredSay { return d.itemMissed(id, c) },
			ShutdownAllowed: func(w http.ResponseWriter, r *http.Request) bool { return d.shutdownAllowed(w, r) },
			ClearStaleLine:  func(id string) bool { return d.clearStaleLine(id) },
		},
	})
	d.cycleService.Act = activityForCycle{d.act}
	d.cycleService.Sup = d.sup
}
