package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/dovholuknf/atrium/internal/base/oslog"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/apilog"
	"github.com/dovholuknf/atrium/internal/base/boardflags"
	"github.com/dovholuknf/atrium/internal/base/edge"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/daemon/publish"
	"github.com/dovholuknf/atrium/internal/daemon/roomconf"
	"github.com/dovholuknf/atrium/internal/deployready"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link"
	"github.com/dovholuknf/atrium/internal/link/conn"
	linktransport "github.com/dovholuknf/atrium/internal/link/transport"
	"github.com/dovholuknf/atrium/internal/link/wire"
	"github.com/spf13/cobra"
)

// The hub: serve the board, hold nothing, hand everything else to a room. `atrium run --no-room` is only this.

// atriumFlags is everything the central process takes on its command line.
type atriumFlags struct {
	board     string
	port      string
	dir       string
	db        string
	transport string
	advertise string
	service   string
	identity  string
	files     string
	open      bool
	noOpen    bool
	logDir    string
	logLevel  string
	// views are the roots board views are served from. See link/views.go.
	views []string

	// Reaching the board from off this machine: empty for loopback only, "zrok" or "ziti". See atrium_share.go and
	// link.Ziti.
	boardTransport string
	boardShareMode string
	boardService   string

	// ciHookService is the ziti service the hub binds to hear CI, empty for off. See link/cihook_bind.go.
	ciHookService string

	// Binaries to offer rooms, one per platform. Empty offers only the running one. See atrium_builds.go.
	buildDir string

	// firstRun is the room launch the board's first-run panel starts this machine's room with. Nil for a hub that cannot.
	firstRun *roomLaunch
}

// bind declares the flags. `prefix` goes on `dir`, `db`, `identity` and `service`, which a room also has.
func (f *atriumFlags) bind(c *cobra.Command, prefix string) {
	c.Flags().StringVar(&f.board, "addr", defaultBoardAddr(),
		"where the browser reaches the board (loopback only, no login)")
	c.Flags().StringVar(&f.port, "link", defaultLinkAddr(),
		"where rooms dial in (may bind wide, e.g. 0.0.0.0:7779)")
	c.Flags().StringVar(&f.advertise, "link-advertise", "",
		"the host:port a room dials this hub at, minted into join strings (required when --link binds wide). "+
			"a host name works and each room resolves it at every dial. a comma list names more than one, the first goes in join strings")
	c.Flags().StringVar(&f.dir, prefix+"dir", "", "where this hub keeps its certificates")
	c.Flags().StringVar(&f.db, prefix+"db", "",
		"the hub's own store: which rooms exist and what they last said (default: under --"+prefix+"dir)")
	c.Flags().StringVar(&f.transport, "transport", "direct",
		"how rooms reach this hub: direct, ziti or zrok, or a comma list such as direct,ziti to listen on each. the first mints join strings")
	c.Flags().StringVar(&f.service, prefix+"service", "atrium-hub", "the ziti service, with --transport ziti")
	c.Flags().StringVar(&f.identity, prefix+"identity", "", "the ziti identity file, with --transport ziti")
	c.Flags().StringVar(&f.files, "board", "",
		"serve the board from this directory instead of the built-in copy")
	c.Flags().StringSliceVar(&f.views, "board-views", nil,
		"serve a board view at <name>.localhost for each live card whose worktree is under this directory and holds a board (repeatable)")
	logDirFlag(c, &f.logDir)
	logLevelFlag(c, &f.logLevel)
	c.Flags().BoolVar(&f.open, "open", false, "print the address and nothing else")
	c.Flags().StringVar(&f.buildDir, "builds", "",
		"a directory of atrium_<os>_<arch> binaries to offer rooms that asked for upgrades")
	c.Flags().StringVar(&f.boardTransport, "board-transport", "",
		"also serve the board off this machine over an overlay: none (default), zrok or ziti")
	c.Flags().StringVar(&f.boardService, "board-service", "atrium",
		"with --board-transport ziti: the ziti service to bind the board to (uses --"+prefix+"identity)")
	c.Flags().StringVar(&f.boardShareMode, "board-share", "private",
		"with --board-transport zrok: private (closed, needs zrok on the other end) or public (a URL, behind the board's OIDC sign-in)")
	c.Flags().StringVar(&f.ciHookService, "ci-hook-service", "",
		"bind this ziti service to hear CI webhooks, with --"+prefix+"identity. empty is off. keeps retrying while the controller is down")
}

const hubLong = "Serves the board on a port your browser opens, and listens on a second port\n" +
	"for rooms to dial in to.\n\n" +
	"THE HUB HOLDS NO WORK. No sessions, no terminals, no agent processes, and\n" +
	"no authority over any of them. Everything the board shows about a connected\n" +
	"room comes from that room, live. That is what makes it safe to restart while\n" +
	"somebody's agent is mid-sentence.\n\n" +
	"It does keep a small store of its own: which rooms exist, what they are\n" +
	"called, their join strings, and a cache of what each one last said so an\n" +
	"offline room still shows what was there. None of that is work, and none of\n" +
	"it is authoritative while a room is connected.\n\n" +
	"On first run it makes itself a certificate authority. `atrium rooms add <name>`\n" +
	"prints a join string for a room, and `atrium room join` on the machine your\n" +
	"agents are on takes it."

// atriumUp is called once both ports are listening and before the board is served. The store stays open while the hub
// runs.
type atriumUp func(store *hubstore.Store, keys linktransport.Keys, side *hubSide) error

// serveAtrium runs the central process until it is stopped.
func serveAtrium(f atriumFlags, up atriumUp) error {
	board, port, dir, db, transport := f.board, f.port, f.dir, f.db, f.transport
	advertise, service, files := f.advertise, f.service, f.files
	boardTransport, boardShareMode, boardService, buildDir :=
		f.boardTransport, f.boardShareMode, f.boardService, f.buildDir
	zitiIdentity = f.identity
	// Checked before anything opens, so a wide --addr is refused and not half-started.
	board, err := loopbackBoard(board)
	if err != nil {
		return err
	}
	if err := redirectLogs(f.logDir, "hub"); err != nil {
		return err
	}
	defer oslog.Setup(logsDir(), "hub", f.logLevel)()
	oslog.Event("hub", "start", os.Getpid(), "atrium run", "")
	defer func() { oslog.Event("hub", "stop", os.Getpid(), "atrium run returned", "") }()
	raisePriority()
	keys := linktransport.Keys{Dir: orDefault(dir, hubDir())}
	seenhost.LogFile(filepath.Join(keys.Dir, "human-host.log"))
	hubAPI := apilog.New("hub", keys.Dir, "hub-api.log", 0, nil)
	defer hubAPI.Close()

	// The hub's store: rooms, their secrets and a cache of what each last said. The hub cannot run without it, so a
	// failure here stops the start.
	store, err := hubstore.Open(orDefault(db, filepath.Join(keys.Dir, "hub.db")))
	if err != nil {
		return fmt.Errorf("the hub's store: %w", err)
	}
	defer func() { _ = store.Close() }()
	if store.Fresh() {
		// Said loudly, because a hub pointed at the wrong directory looks like every room having vanished.
		log.Printf("[hub] made a new store at %s. no rooms are on it yet",
			orDefault(db, filepath.Join(keys.Dir, "hub.db")))
	}
	// A hub from before this build may hold a row for its own machine as
	// a room. That feature is gone, so the row is defunct: drop it.
	if n, err := store.DropDefunctLocalRooms(); err != nil {
		return fmt.Errorf("tidying old rooms: %w", err)
	} else if n > 0 {
		log.Printf("[hub] dropped %d room(s) from when the hub could be its own room", n)
	}

	// Built after the two closures below, so they skip the nudge until it exists.
	var proxy *link.Proxy
	roomsChanged := func() {
		if proxy != nil {
			proxy.RoomsChanged()
		}
	}

	spendRoom := func(secret string) (string, error) {
		r, err := store.Spend(secret)
		if err != nil {
			return "", err
		}
		roomsChanged()
		return r.Name, nil
	}

	// Every transport at once, so a room that cannot use one comes in on the next. Join strings are minted for the first.
	set, err := openHubs(transport, keys, port, advertise, service, spendRoom)
	if err != nil {
		return err
	}
	defer set.release()

	// THE HUB'S ZITI TRANSPORTS, each a switch in the gear. A flag seeds one. See link/hubtransports.go.
	var h *conn.Hub
	ht := &link.HubTransports{
		Store:            store,
		IdentityFallback: f.identity,
		CheckIdentity:    func(p string) error { _, err := os.Stat(p); return err },
		Audit:            func(kind, detail string) { proxy.RecordAudit("", kind, detail) },
	}
	var zitiSide *hubSide
	for _, s := range set.sides {
		if s.kind == "ziti" {
			zitiSide = s
		}
	}
	var zrokSide *hubSide
	for _, s := range set.sides {
		if s.kind == "zrok" {
			zrokSide = s
		}
	}
	if zrokSide == nil {
		if s, err := newZrokHub(keys, spendRoom, nil); err == nil {
			zrokSide = s
			set.sides = append(set.sides, zrokSide)
		} else {
			log.Printf("[hub] the room link cannot be offered over zrok: %v", err)
		}
	}
	if zitiSide == nil {
		d, err := overlayDirect(keys, nil)
		if err == nil {
			z := &linktransport.Ziti{Identity: zitiIdentity, Service: service}
			zitiSide = &hubSide{
				kind: "ziti", path: wire.Path{Transport: "ziti", Service: service},
				enrol: d.ServeEnrolment, auth: linktransport.OverlayAuthenticated,
				release: z.Close, says: "the ziti service " + service,
			}
			set.sides = append(set.sides, zitiSide)
		} else {
			log.Printf("[hub] the room link cannot be offered over ziti: %v", err)
		}
	}
	// A later transport that cannot listen is left out, and rooms are not told of it. Only the first is fatal: join
	// strings are minted for it.
	var lns []net.Listener
	var lnVia []string
	var sideStates []conn.ListenerState
	var zrokFirst *hubSide
	for i, s := range set.sides {
		if !listenAtStart(transport, s.kind, i) {
			continue
		}
		// A zrok first is bound in the hub transports' loop, so a controller that cannot be asked does not stop the hub.
		if s.kind == "zrok" && i == 0 {
			zrokFirst = s
			continue
		}
		ln, err := s.listen()
		if err != nil {
			if i == 0 {
				return fmt.Errorf("listening for rooms over %s: %w", s.kind, err)
			}
			sideStates = append(sideStates, conn.ListenerState{Kind: s.kind, LastError: err.Error()})
			log.Printf("[hub] not listening for rooms over %s, the hub runs without it: %v", s.kind, err)
			s.enabled = func() bool { return false }
			continue
		}
		defer func() { _ = ln.Close() }()
		log.Printf("[hub] listening for rooms over %s: %s", s.kind, s.says)
		sideStates = append(sideStates, conn.ListenerState{Kind: s.kind, Up: true})
		lns = append(lns, ln)
		lnVia = append(lnVia, s.kind)
	}
	if zitiSide != nil && zitiSide != set.sides[0] {
		z := zitiSide
		ht.Add(link.TransportItem{
			Name: link.TransportRoomZiti, Label: "Room link over ziti", Kind: "ziti", DefaultService: service,
			Listen: roomZitiListen(keys, spendRoom),
			Serve:  func(ctx context.Context, ln net.Listener) error { return h.ServeVia(ctx, ln, "ziti") },
			Refuse: func() string {
				if rooms := h.OnlyVia("ziti"); len(rooms) > 0 {
					return "refused: " + strings.Join(rooms, ", ") + " reaches this hub only over ziti"
				}
				return ""
			},
		}, roomZitiSeed(transport, service, f.identity))
		z.enabled = func() bool { on, _ := ht.Effective(link.TransportRoomZiti); return on }
		z.service = func() string { _, svc := ht.Effective(link.TransportRoomZiti); return svc }
	}
	if zrokSide != nil && zrokSide != set.sides[0] {
		z := zrokSide
		ht.Add(link.TransportItem{
			Name: link.TransportRoomZrok, Label: "Room link over zrok", Kind: "zrok", NoIdentity: true, Detail: z.detail,
			Listen: func(_, _ string) (net.Listener, error) { return z.listen() },
			Serve:  func(ctx context.Context, ln net.Listener) error { return h.ServeVia(ctx, ln, "zrok") },
			Refuse: func() string {
				if rooms := h.OnlyVia("zrok"); len(rooms) > 0 {
					return "refused: " + strings.Join(rooms, ", ") + " reaches this hub only over zrok"
				}
				return ""
			},
		}, roomZrokSeed(transport))
		z.enabled = func() bool { on, _ := ht.Effective(link.TransportRoomZrok); return on }
	}
	side := set.primary()
	side.says = set.says()

	// On a halt the store refuses every call and the board stays up to say what broke. The room listener stays open,
	// because every session's control tools reach the hub through its room's link.
	store.OnHalt = func(cause error) {
		log.Printf("[hub] THE STORE HAS HALTED: %v", cause)
		log.Printf("[hub] nothing more is written. rooms this hub already knew stay attached and may reattach, " +
			"a room it did not know is refused. the agents on every room are unaffected and keep running")
	}

	h = link.NewHub(wire.Timings{})
	ht.Hub = h
	for _, s := range sideStates {
		var why error
		if s.LastError != "" {
			why = errors.New(s.LastError)
		}
		h.SetListener(s.Kind, s.Up, why)
	}
	// Hashed once, not per attach: these are tens of megabytes. See atrium_builds.go.
	builds := hubBuilds(buildDir, Version)
	h.Offers(builds...)
	if what := saysWhatItHas(builds); what != "" {
		log.Printf("[hub] builds on offer, for rooms that asked: %s", what)
	}
	// Mirrored from the operator's checkouts and served to rooms on the `git` link kind only. Set here so the welcome
	// says Git. See docs/fabric/git-sync-design.md.
	gitHub := &gitsync.Hub{Dir: keys.Dir, Repos: store.GitRepos, Rooms: h.GitRooms(), SelfHost: hostname()}
	// The hub's own store (git.store), read on every use, so a change needs no restart.
	gitHub.StoreRoot = func() string {
		p, _ := store.GitStorePath(keys.Dir)
		return p
	}
	h.Git = gitHub.Backend()
	// The hub's own store refuses a push when there is no log, so the log is set before the handler. gitHub.Cards is
	// set once the proxy exists.
	gitHub.PushLog = store
	gitHub.OperatorPush = store.CheckOperatorPush
	gitHub.CreateOnPush = func() bool {
		on, _ := store.GitCreateOnPush()
		return on
	}
	gitHub.StashRetentionDays = func() int {
		n, _ := store.StashRetentionDays()
		return n
	}
	gitHub.BundleRetentionDays = func() int {
		n, _ := store.BundleRetentionDays()
		return n
	}
	h.GitStore = gitHub.StoreHandler()
	// A room's atrium_git_url, asked over the same kind.
	h.GitLookup = gitHub.Lookup
	// A push the hub died in the middle of is settled from the refs before anything is served: the log says
	// pending, and git says whether the ref moved.
	if err := gitHub.Reconcile(context.Background()); err != nil {
		log.Printf("[hub] could not settle the pushes the last run left pending: %v", err)
	}
	if _, err := store.GitRepos(); err != nil {
		// SAID AT STARTUP, and the hub then mirrors nothing rather than mirror a branch it
		// should not.
		log.Printf("[hub] git_repos is refused, so this hub mirrors nothing: %v", err)
	}
	h.Enrol = side.enrol
	// Every room proves who it is with a certificate this hub signed.
	h.Authenticated = func(c net.Conn) bool { return set.auth()(c) }
	// Read at every attach, so `atrium rooms transports` needs no restart.
	h.Paths = func() []wire.Path { return set.paths(hubOrder(store.RoomTransportOrder)) }
	// Direct mTLS proves which room dialled. An overlay proves only that somebody may connect, and the room asserts its
	// name, so the operator can refuse overlay rooms without a certificate. See roomLegacyCmd.
	h.LegacyRefused = func() bool {
		refused, err := store.OverlayLegacyRefused()
		// A read error must not turn every overlay room away.
		return err == nil && refused
	}
	if set.overlay() && !h.LegacyRefused() {
		log.Printf("[hub] rooms over %s that joined with a certificate are named by it. "+
			"a room on an older join string still attaches without one, and its name is "+
			"taken on trust and checked against the list. `%s` says who, and refuses them "+
			"once everyone has re-joined", transport, atriumCmd("rooms legacy"))
	}
	rooms := newHubRooms(store)
	rooms.changed = roomsChanged
	h.Attaching = rooms.attaching
	if os.Getenv("ATRIUM_HUB_READOPT") == "1" {
		h.Readopt = rooms.readopt
	}
	// THE NOTIFY TRIGGER. Built here so the announcement hook below can call
	// it, started and mounted once the context and the proxy exist.
	notifier := link.NewNotifier(notifyStore{store})
	// THE PERSISTENT GROWLERS, derived from the same announcements. See growl.go.
	growler := link.NewGrowler(growlStore{notifyStore{store}})
	// What a room says it holds replaces what the hub kept for it, and each discard is logged. See `Announce` in
	// internal/hubstore.
	h.Cached = func(name string, cards []conn.CardState) error {
		r, err := store.ByName(name)
		if errors.Is(err, hubstore.ErrHalted) {
			// Attaching already let it in from memory. See below.
			return nil
		}
		if err != nil {
			return err
		}
		out := make([]hubstore.Card, 0, len(cards))
		for _, c := range cards {
			out = append(out, hubstore.Card{
				ID: c.ID, Status: c.Status, Payload: c.Payload,
			})
		}
		_, err = store.Announce(r.ID, out)
		if errors.Is(err, hubstore.ErrHalted) {
			// The cache is never authoritative. A halted store keeps the room
			// attached on the index alone rather than turn it away.
			return nil
		}
		if err == nil {
			roomsChanged()
			// After the cache is written, and never waiting: the notifier has its own queue.
			notifier.Announced(name, cards)
			growler.Announced(name, cards)
			if err := store.JournalObserve(name, out); err != nil {
				log.Printf("[hub] journal could not record %q: %v", name, err)
			}
		}
		return err
	}
	// THE EVERYWHERE INDEX, built from the cache, since the rooms announce again
	// only when something changes. A room announcing replaces its own part.
	if rooms, err := store.Rooms(); err == nil {
		for _, r := range rooms {
			held, err := store.Cards(r.ID)
			if err != nil {
				continue
			}
			cards := make([]conn.CardState, 0, len(held))
			for _, c := range held {
				cards = append(cards, conn.CardState{ID: c.ID, Status: c.Status, Payload: c.Payload})
			}
			h.IndexEverywhere(r.Name, cards)
		}
	}

	// The board this hub serves. From disk when told to, so the loop is
	// edit, save, reload, with no rebuild at all.
	assets, id, err := boardFrom(files)
	if err != nil {
		return err
	}
	proxy = link.NewProxy(h, assets, id, nil)
	if strings.TrimSpace(files) != "" {
		proxy.SetLiveBoard(api.BoardID, api.BoardParts)
	}
	defer proxy.WaitWork(15 * time.Second)
	// The sign-in in front of every exposure of this board, the room's guard over the hub's store.
	var publicBoard atomic.Bool
	guard := publish.NewGuard(store, publicBoard.Load)
	proxy.SetHubAuth(func() any { return guard.AuthView() }, guard.SaveAuthBody)
	if err := store.ForgetShareLogin(); err != nil {
		return fmt.Errorf("forgetting the old share login: %w", err)
	}
	// One board view per worker worktree, at <name>.localhost. See link/views.go.
	if len(f.views) > 0 {
		for _, bad := range proxy.SetBoardViews(f.views, api.BoardID) {
			log.Printf("[hub] --board-views %s is not a directory, so no views are served from it", bad)
		}
		log.Printf("[hub] serving board views for worktrees under %s", strings.Join(f.views, ", "))
	}
	// THE DURABLE LIST, which is a different question from what is
	// attached and gets a different endpoint for exactly that reason.
	proxy.SetInventory(inventory{store: store, hub: h})
	hubVersion, _, _ := versionInfo()
	proxy.SetRelease(link.NewReleaseCheck(hubVersion))
	proxy.SetDictation(link.NewHubDictation(func() (string, string) {
		if raw, _ := store.HubSetting(boardflags.Setting); !boardflags.MicOn(raw) {
			return "", ""
		}
		bin, _ := store.HubSetting("dictate_server")
		model, _ := store.HubSetting("dictate_model")
		return bin, model
	}, func() string {
		u, _ := store.HubSetting("dictate_url")
		return u
	}))
	proxy.SetDictateInstall(filepath.Join(daemon.StateDir(), "dictate"))
	// Input-lag logging as the gear last left it. The variable still wins.
	proxy.ApplyInputLag()
	// Before SetControl and the attach callbacks below, which record through the proxy. See
	// docs/fabric/audit-design.md.
	proxy.SetAuditLog(auditLog{store: store})
	// The control MCP server, at /_hub/mcp, so a session needs no atrium-control child. It reaches this hub's board
	// over loopback.
	proxy.SetResourcesDir(daemon.StateDir())
	proxy.SetControl(board)
	proxy.SetGit(gitHub)
	proxy.SetGitSettings(store, keys.Dir)
	gitHub.Audit = proxy.RecordAudit
	// A branch's owner is asked about through the hub's own relay when another card pushes to it.
	gitHub.Cards = proxy.GitCards
	gitHub.IsOrchestrator = func(room, card string) bool {
		hs, err := store.Roles(hubstore.RoleOrchestrator)
		if err != nil {
			return false
		}
		for _, h := range hs {
			if h.Room == room && h.Card == card {
				return true
			}
		}
		return false
	}
	// See launchcaps.go.
	proxy.SetLaunchCaps(store)
	// THE HUB'S DOCUMENTS, rows in the store and bytes beside it. See link/docs_api.go.
	proxy.SetDocs(store)
	// See link/changerequest.go.
	proxy.SetChangeRequests(store)
	// See link/backlog.go.
	proxy.SetBacklog(store)
	// See link/items.go.
	proxy.SetItems(store)
	// The hub setting flow.repo names the repository an item's stage is read from. Unset, the stage is what was
	// reported. See link/flow_git.go.
	proxy.SetFlowGit(flowGit{store: store, hub: gitHub})
	// See link/prclaim.go.
	proxy.SetPRClaims(store)
	// See link/roomspec.go.
	proxy.SetRoomSpecs(store)
	// The hub runs the forge for its rooms, which never run gh or bb. See link/forgeroute.go.
	proxy.SetForge(store, nil)
	proxy.SetCIDir(filepath.Join(keys.Dir, "ci-artifacts"))
	// A forge branch a card asks for is fetched into the store with the same login a PR head fetch uses.
	gitHub.ForgeHelper = proxy.ForgeHelper
	// Before any listener is up. See hosts.go.
	link.LoadExtraHosts(store)
	// After the proxy exists, because these record through it. Best effort: never blocks the link.
	h.OnAttach = func(name, host, ver string) {
		proxy.RecordAudit(name, "room-attached", host+" running "+ver)
		rooms.attached(name)
		// Off the attach path, because it is a request to the room that
		// just arrived and the attach should not wait on it.
		go proxy.PushInputLag(name)
		go proxy.PushContextLimits(name)
		go proxy.PushWorkerPolicy(name)
		go proxy.PushListView(name)
		go proxy.PushUsagePause(name)
		go proxy.MergePruneRoom(name)
	}
	// A room on the old path, so the operator can see who must re-join before flipping the switch.
	h.OnUnproven = func(name, over string) {
		unproven := 0
		for _, a := range h.Rooms() {
			if !a.Proven {
				unproven++
			}
		}
		log.Printf("[hub] room %q attached over %s without a certificate, so its name is "+
			"unproven. %d attached room(s) are unproven", name, over, unproven)
		proxy.RecordAudit(name, "room-unproven", "attached over "+over+
			" without a certificate. re-join it with a new join string from `"+
			atriumCmd("rooms token")+" "+name+"`")
	}
	// A proven name claimed on the old path: somebody else, or a room with a join string older than its certificate.
	h.OnUnprovenRefused = func(name, over, why string) {
		proxy.RecordAudit(name, "room-unproven", "refused over "+over+" without a certificate: "+why+
			". if this is that room, check it dials with the certificate `"+atriumCmd("room join")+"` left it")
	}
	// An unknown room arriving over an overlay is parked for the operator, not turned away.
	h.OnOverlayRoom = parkOverlayRoom(store)
	h.Enrolled = func(name string) bool {
		enrolled, err := store.Enrolled(name)
		// A store that cannot answer refuses the old path for this one name.
		return err != nil || enrolled
	}
	h.Proved = func(name string) {
		if r, err := store.ByName(name); err == nil {
			_ = store.MarkEnrolled(r.ID)
		}
	}
	h.OnDetach = func(name, why string) {
		proxy.RecordAudit(name, "room-detached", why)
	}
	// THE HUB STARTED, which is also how a restart reads. Recorded once
	// here, so the board shows the gap and the next line as a restart.
	proxy.RecordAudit("", "hub-started", "the hub came up on build "+id)

	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM)
	defer stop()
	proxy.SetStop(stop)

	notifier.Start(ctx)
	proxy.SetNotify(notifier)
	proxy.SetPush(link.NewPush(store, notifier))
	proxy.SetGrowler(growler)
	growler.Start(ctx)
	reminders := proxy.NewReminders(store)
	proxy.SetReminders(reminders)
	go reminders.Run(ctx)
	go journalAskLoop(ctx, store, growler)
	go proxy.WarmDictation(ctx)
	startCIHook(ctx, f.ciHookService, store, ht, proxy)
	ht.Add(link.TransportItem{
		Name: link.TransportBoardZiti, Label: "Board over ziti", Kind: "board-ziti", DefaultService: "atrium-board",
		Listen: func(svc, identity string) (net.Listener, error) {
			return (&linktransport.Ziti{Identity: identity, Service: svc}).ListenService(svc)
		},
		Serve: func(ctx context.Context, ln net.Listener) error {
			_, svc := ht.Effective(link.TransportBoardZiti)
			srv := &http.Server{
				Handler:           zitiBoardEdge(edge.MarkReach(guard.AuthGuard(hubAPI.Wrap(proxy)), edge.ReachOverlay), svc),
				ReadHeaderTimeout: 10 * time.Second,
			}
			go func() {
				<-ctx.Done()
				_ = srv.Close()
			}()
			return srv.Serve(ln)
		},
	}, boardZitiSeed(boardTransport, boardService))
	proxy.SetTransports(ht)
	if f.firstRun != nil {
		proxy.SetFirstRun(firstRunHub{store: store, side: side, l: *f.firstRun})
	}
	ht.Start(ctx)
	// THE ACCESS SCREEN'S ENTRIES, each starting the listeners it stands for through the transports above.
	access := newHubAccess(store, guard, keys.Dir)
	access.rt = &accessRuntime{transports: ht, share: func(mode string) (func(), string, error) {
		bs, ln, err := openBoardShare(mode)
		if err != nil {
			return nil, "", err
		}
		reach := edge.ReachZrokPrivate
		if bs.Mode == "public" {
			reach = edge.ReachZrokPublic
			publicBoard.Store(true)
		}
		sctx, cancel := context.WithCancel(ctx)
		serveBoardOn(sctx, ln, edge.Named(edge.MarkReach(guard.AuthGuard(proxy), reach), bs.Address), "zrok share")
		return func() {
			cancel()
			bs.release()
			if bs.Mode == "public" {
				publicBoard.Store(false)
			}
		}, bs.Address, nil
	}}
	proxy.SetHubAccess(access)
	go access.StartAll()
	previews := newHubPreviews(keys.Dir, proxy)
	proxy.SetHubPreviews(previews)
	previews.run(ctx)

	// A room attaching is synced and collected, off the attach path. The timers stop and the
	// git children are cancelled within ten seconds of the hub stopping.
	attachedBefore := h.OnAttach
	h.OnAttach = func(name, host, ver string) {
		attachedBefore(name, host, ver)
		gitHub.Attached(ctx, name)
	}
	// Read again whenever a mirror pass moved, a collect ran or a room attached, and on a timer. See
	// link/lifecycle_git.go.
	gitHub.Store().Checker = func(g gitsync.CheckerGit, dir, branch string) gitsync.EvidenceChecker {
		return evidenceChecker{&deployready.Checker{Git: g, Dir: dir, Branch: branch}}
	}
	proxy.SetLandGit(landGit{store: store, hub: gitHub})
	proxy.SetHubBuild(runningCommit())
	gitHub.Observed = func() { go proxy.RefreshAllGitSteps(ctx, true) }
	{
		before := h.OnAttach
		h.OnAttach = func(name, host, ver string) {
			before(name, host, ver)
			go proxy.RefreshAllGitSteps(ctx, false)
		}
	}
	go proxy.RunGitSteps(ctx)
	go proxy.RunEfficacy(ctx)
	go proxy.RunTasks(ctx)
	go proxy.RunMerges(ctx)
	// WHAT AN ITEM'S CARDS SPENT, read from each room's usage export. See link/workusage.go.
	go proxy.RunWorkUsage(ctx)
	gitHub.Start(ctx, 10*time.Second)

	// Checked against the integration branch and this hub's build commit. See internal/link/deps.go.
	proxy.SetDeps(store, Commit)
	proxy.SetCapabilities(store)
	// Nothing deploys on its own.
	proxy.SetDeployReady()
	// For the deploy queue to compare with the branch and with each room's commit.
	proxy.SetRunningCommit(runningCommit())
	go proxy.RunDeps(ctx)
	// EACH ROOM'S SETUP, read on attach and every few minutes, for the rooms pill. See internal/link/setupwatch.go.
	go proxy.RunSetupWatch(ctx)
	go proxy.RunCapabilityWatch(ctx)

	if zrokFirst != nil {
		b, on := zrokBinder(zrokFirst, h, nil), true
		ht.Add(link.TransportItem{
			Name: link.TransportRoomZrok, Label: "Room link over zrok", Kind: "zrok", NoIdentity: true,
			Detail: zrokFirst.detail, Locked: "the room link's first transport, bound for as long as the hub runs",
			Listen: func(_, _ string) (net.Listener, error) { return b.Listen() },
			Serve:  b.Serve,
		}, link.TransportSeed{On: &on})
	}
	for i, ln := range lns {
		go func(ln net.Listener, via string) {
			if err := h.ServeVia(ctx, ln, via); err != nil && ctx.Err() == nil {
				log.Printf("[hub] the room listener over %s stopped: %v", via, err)
				h.SetListener(via, false, err)
			}
		}(ln, lnVia[i])
	}

	// Snapshots of its own store, so a corrupt database has something to go back to.
	go store.BackUp(ctx, backupsIn(keys.Dir, db))

	// THE ADDRESS A DIRECT ROOM DIALS, checked against this machine's own. See advertisecheck.go.
	for _, s := range set.sides {
		if s.kind == "direct" {
			go watchAdvertise(ctx, s.path.Addr)
		}
	}

	// Recomputed on a timer and pushed to every attached room when it changes. See advertiseset.go.
	go watchPaths(ctx, pathsEvery, func() []wire.Path { return set.paths(hubOrder(store.RoomTransportOrder)) }, h.PushPaths)

	// The room cache is rewritten on every announce, so its file never shrinks on its own. Bounded batches.
	go store.VacuumLoop(ctx)
	go store.FileSweepLoop(ctx)

	srv := &http.Server{
		Addr: board,
		// The browser edge. See internal/edge.
		Handler: edge.For(board, proxy),
		// No write timeout: the event stream and the terminal stay open for hours.
		ReadHeaderTimeout: 10 * time.Second,
	}
	boardLn, err := net.Listen("tcp", board)
	if err != nil {
		return fmt.Errorf("board listener: %w", err)
	}
	srv.Handler = hubBoardHandler(board, hubAPI.Wrap(proxy), boardLn)
	if err := writeHubAddrs(keys.Dir, hubAddrs{Board: boardLn.Addr().String(), Link: port, Advertise: advertise}); err != nil {
		log.Printf("[hub] could not record this hub's addresses, so commands here assume the default ports: %v", err)
	}
	// A browser tries localhost as ::1 first, and on Windows a refused ::1 costs about 2s per new connection.
	if v6 := loopbackV6(boardLn.Addr().String()); v6 != nil {
		go func() { _ = srv.Serve(v6) }()
	}

	// A second listener over an overlay serves the same handler. Not fatal: the loopback board must come up even when
	// the overlay is down.
	if bt := strings.TrimSpace(boardTransport); bt != "" && bt != "none" {
		switch bt {
		case "zrok":
			if strings.TrimSpace(boardShareMode) == "public" {
				if c := guard.AuthConfig(); !c.Enabled || c.Ready() != nil {
					log.Printf("[hub] a public zrok share hands the board to anyone with the link, so it needs " +
						"the board's OIDC sign-in first. set it under who may open it. serving loopback only")
					break
				}
			}
			bs, shareLn, err := openBoardShare(boardShareMode)
			if err != nil {
				log.Printf("[hub] could not put the board on a zrok share, "+
					"serving loopback only: %v", err)
				break
			}
			defer bs.release()
			publicBoard.Store(bs.Mode == "public")
			log.Printf("[hub] serving the board on a %s zrok share: %s", bs.Mode, bs.Address)
			proxy.RecordAudit("", "board-share-opened",
				"the board is on a "+bs.Mode+" zrok share: "+bs.Address)
			// The share's address is the one name it answers besides loopback.
			// MARKED, so the git store can refuse a public share and take a private one as the operator's.
			reach := edge.ReachZrokPrivate
			if bs.Mode == "public" {
				reach = edge.ReachZrokPublic
			}
			serveBoardOn(ctx, shareLn, edge.Named(edge.MarkReach(guard.AuthGuard(proxy), reach), bs.Address), "zrok share")

		case "ziti":
			// bound by the board-ziti transport, which this flag seeds
		default:
			return fmt.Errorf("no board transport called %q. one of: zrok, ziti", bt)
		}
	}

	greet(store, side, board, id, up != nil)
	firstStart(store.Fresh(), f.noOpen, up != nil, board)
	if up != nil {
		// Off the serving path: making a room enrols over the link, and the
		// board should answer while that happens.
		go func() {
			if err := up(store, keys, side); err != nil {
				log.Printf("[hub] this machine's room: %v", err)
			}
		}()
	}

	go func() {
		<-ctx.Done()
		log.Printf("[hub] stopping... rooms will reconnect when it comes back")
		_ = srv.Close()
	}()
	if err := srv.Serve(boardLn); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// hubBoardHandler is the loopback board, with the room's profiler on it and on no other listener. See roomconf/pprof.go.
func hubBoardHandler(board string, proxy http.Handler, ln net.Listener) http.Handler {
	return roomconf.WithProfiling(edge.For(board, proxy), ln)
}

// serveBoardOn serves the hub board on a second listener, closed when the hub stops.
func serveBoardOn(ctx context.Context, ln net.Listener, h http.Handler, what string) {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && ctx.Err() == nil {
			log.Printf("[hub] the board's %s stopped: %v", what, err)
		}
	}()
}

// greet prints the next thing to do for somebody running this for the first time. No join string: that needs a named
// room.
func greet(store *hubstore.Store, side *hubSide, boardAddr, id string, withRoom bool) {
	fmt.Println()
	fmt.Println("  the board is at   http://127.0.0.1" + portOf(boardAddr))
	fmt.Println("  rooms dial in on  " + side.says)
	fmt.Println("  board build       " + id)
	host, _ := os.Hostname()
	for _, l := range bannerHints(boardAddr, runsAsAdmin(), os.Getenv, host) {
		fmt.Println("  " + l)
	}
	fmt.Println()

	rooms, err := store.Rooms()
	if err != nil {
		log.Printf("[hub] could not read the room list: %v", err)
		return
	}
	if len(rooms) == 0 && withRoom {
		fmt.Println("  No rooms yet. This machine's room is being made now, and shows on the")
		fmt.Println("  board when it attaches.")
		fmt.Println()
		return
	}
	if len(rooms) == 0 {
		fmt.Println("  No rooms yet, and a hub with no room has nothing to show. Give it one:")
		fmt.Println()
		fmt.Println("      " + atriumCmd("rooms add") + " <name>")
		fmt.Println()
		fmt.Println("  That prints a join string for that name and nothing else. Paste it into")
		fmt.Println("  `" + atriumCmd("room join") + "` on the machine your agents are on.")
		fmt.Println()
		return
	}
	fmt.Printf("  %d room(s) on this hub:\n", len(rooms))
	for _, r := range rooms {
		fmt.Println("      " + r.Name + "   " + sinceHeard(r))
	}
	fmt.Println()
	fmt.Println("  `" + atriumCmd("rooms ls") + "` says more. `" + atriumCmd("rooms add") +
		" <name>` adds one.")
	fmt.Println()
}

// bannerHints are the start-up banner's lines for an administrator and for a start over ssh, none when neither.
func bannerHints(boardAddr string, admin bool, getenv func(string) string, host string) []string {
	var out []string
	if admin {
		out = append(out, "agents run as you, an administrator")
	}
	if strings.TrimSpace(getenv("SSH_CONNECTION")) != "" {
		if host == "" {
			host = "<host>"
		}
		port := strings.TrimPrefix(portOf(boardAddr), ":")
		out = append(out, "forward the board: ssh -L "+port+":127.0.0.1:"+port+" "+host)
	}
	return out
}

// sinceHeard is a room's line on that list, in the terms somebody reads it in.
func sinceHeard(r hubstore.Room) string {
	switch {
	case r.Marked():
		return "marked for deletion"
	case r.LastSeen == nil:
		// The state the durable list exists for. A room that has never
		// connected is inventory, not work.
		return "never connected"
	case r.LikelyAttached():
		return "attached"
	default:
		return "last heard from " + r.LastSeen.Local().Format("2006-01-02 15:04")
	}
}

// boardFrom picks the board this hub serves and hashes it. The page reloads itself when the hash differs from
// `/v1/health`. See `rewriteHealth` in internal/link.
func boardFrom(dir string) (fs.FS, string, error) {
	if strings.TrimSpace(dir) == "" {
		return api.EmbeddedBoard(), api.BuildID, nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, "", err
	}
	if _, err := os.Stat(filepath.Join(abs, "index.html")); err != nil {
		return nil, "", fmt.Errorf("%s does not look like a board: no index.html", abs)
	}
	fsys := os.DirFS(abs)
	log.Printf("[hub] serving the board from %s", abs)
	return fsys, api.BoardID(fsys), nil
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// advertiseFor decides the address a join string carries for the room link: --link-advertise, else a dialable bind. A
// wide bind with no --link-advertise is refused, since no room could dial it.
func advertiseFor(bind, override string) (string, error) {
	// A comma list is a set of addresses. The join string carries the first.
	if o, _, _ := strings.Cut(override, ","); strings.TrimSpace(o) != "" {
		return strings.TrimSpace(o), nil
	}
	host, port, err := net.SplitHostPort(bind)
	if err != nil {
		return "", fmt.Errorf("--link %q is not a host:port: %w", bind, err)
	}
	if host == "0.0.0.0" || host == "::" {
		return "", fmt.Errorf(
			"--link is bound wide to %s but --link-advertise is not set. rooms cannot "+
				"dial %s, so the join string would be useless. pass --link-advertise "+
				"<host:port> with the address a room reaches this hub at", bind, host)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port), nil
}

// loopbackBoard checks the board's bind address and pins it to loopback, because the board has no login. An empty host
// binds every interface, so it is refused. See docs/fabric/overlays.md.
func loopbackBoard(addr string) (string, error) {
	return loopbackListen("--addr", "the board", addr,
		"to reach the board from elsewhere use an overlay (--board-transport zrok); to let a "+
			"room dial in from elsewhere bind --link wide instead")
}

// loopbackAgent is loopbackBoard for the room's agent listener, which carries
// the hooks, the permission chain and the card's git remote, with no login.
func loopbackAgent(flag, addr string) (string, error) {
	return loopbackListen(flag, "the agent listener", addr,
		"hooks and agents on this machine reach it on loopback, and nothing off this machine needs it")
}

func loopbackListen(flag, what, addr, elsewhere string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("%s %q is not a host:port for %s: %w", flag, addr, what, err)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if !isLoopbackHost(host) {
		return "", fmt.Errorf(
			"%s %q would put %s on a non-loopback address, and %s "+
				"has no login, so anything that can reach it can read every command and "+
				"answer permission requests. keep %s on loopback (127.0.0.1). %s",
			flag, addr, what, what, flag, elsewhere)
	}
	return net.JoinHostPort(host, port), nil
}

// isLoopbackHost is true for a loopback IP or localhost. Another name is refused, not resolved, since what it points at
// can change.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func portOf(addr string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return ":" + port
}

// zitiBoardEdge is the hub board's browser edge on a ziti service. $ATRIUM_HOSTS names the intercept address. With none
// the service answers any Host. See zitiEdge in internal/daemon.
func zitiBoardEdge(h http.Handler, service string) http.Handler {
	if len(edge.EnvNames()) == 0 {
		log.Printf("[hub] the ziti service %q answers any Host. set %s to its intercept address "+
			"to refuse a rebound one", service, edge.EnvHosts)
		return edge.Unnamed(h)
	}
	return edge.Named(h)
}

// flowGit is the merge flow's reach into the hub's repository, named by the `flow.repo` hub setting on every use.
type flowGit struct {
	store *hubstore.Store
	hub   *gitsync.Hub
}

func (f flowGit) repo() string { return landGit{store: f.store}.repo() }

func (f flowGit) ItemFacts(ctx context.Context, branch, sha string) (gitsync.ItemFacts, error) {
	if name := f.repo(); name != "" {
		return f.hub.Store().ItemFacts(ctx, name, branch, sha)
	}
	return gitsync.ItemFacts{}, nil
}

// landGit is the lifecycle's reach into the same repository, named the same way.
type landGit struct {
	store *hubstore.Store
	hub   *gitsync.Hub
}

func (f landGit) repo() string {
	name, _ := f.chooseRepo()
	return name
}

// chooseRepo is the repository the flow reads: the flow_repo setting, else the one repository the hub holds. With none
// to choose it answers why, in words a step can carry.
func (f landGit) chooseRepo() (name, why string) {
	set, _ := f.store.HubSetting(hubstore.SettingFlowRepo)
	repos, _ := f.store.GitRepos()
	var held []string
	for _, r := range repos {
		held = append(held, r.Name)
	}
	return pickFlowRepo(set, held)
}

// pickFlowRepo is the choice itself, pure. A named repository wins, a hub holding exactly one stands in for an unset
// name, and anything else is no repository and the reason.
func pickFlowRepo(set string, held []string) (name, why string) {
	if set = strings.TrimSpace(set); set != "" {
		return set, ""
	}
	switch len(held) {
	case 0:
		return "", "flow_repo is unset and the hub holds no repository"
	case 1:
		return held[0], ""
	}
	return "", "flow_repo is unset and the hub holds " + strconv.Itoa(len(held)) + " repositories, so none can be chosen"
}

func (f landGit) LandFacts(ctx context.Context, branch, sha, workID string, forge func() gitsync.ForgeMain) (gitsync.LandFacts, error) {
	if name := f.repo(); name != "" {
		return f.hub.Store().LandFacts(ctx, name, branch, sha, workID, forge)
	}
	_, why := f.chooseRepo()
	return gitsync.LandFacts{Why: why}, nil
}

// evidenceChecker is deployready.Checker in gitsync's words.
type evidenceChecker struct{ c *deployready.Checker }

func (e evidenceChecker) Since(ctx context.Context, from, to string) (int, error) {
	return e.c.Since(ctx, from, to)
}

func (e evidenceChecker) Coverage(ctx context.Context, base, tip string, alsoOn ...string) (gitsync.Coverage, error) {
	cov, err := e.c.Coverage(ctx, base, tip, alsoOn...)
	return gitsync.Coverage{Total: cov.Total, Covered: cov.Covered, Held: cov.Held, TipCovered: cov.TipCovered}, err
}

// ItemEvidence is the tested and reviewed steps' reach into the same repository. See link.EvidenceGit.
func (f landGit) ItemEvidence(ctx context.Context, branch string, shas []string) (gitsync.Evidence, error) {
	if name := f.repo(); name != "" {
		return f.hub.Store().ItemEvidence(ctx, name, branch, shas)
	}
	return gitsync.Evidence{}, nil
}

// RepoName and RevertScan are the efficacy collectors' reach into the same repository.
func (f landGit) RepoName() string { return f.repo() }

func (f landGit) RevertScan(ctx context.Context) ([]gitsync.Revert, error) {
	if name := f.repo(); name != "" {
		return f.hub.Store().RevertScan(ctx, name)
	}
	return nil, nil
}

func (f landGit) ForgeMain(ctx context.Context, force bool) gitsync.ForgeMain {
	if name := f.repo(); name != "" {
		return f.hub.Store().ForgeMainTip(ctx, name, force)
	}
	return gitsync.ForgeMain{Why: "no repository is set for the merge flow"}
}

// PageChangedSince is the page-changed hint's reach into the same repository. See link.PageChangeGit.
func (f landGit) PageChangedSince(ctx context.Context, since, path string) (gitsync.PageChange, bool, error) {
	name := f.repo()
	if name == "" {
		return gitsync.PageChange{}, false, nil
	}
	return f.hub.Store().PageChangedSince(ctx, name, since, path)
}

// FileAt is the landed check's reach into the same repository. See link.DocsFileGit.
func (f landGit) FileAt(ctx context.Context, sha, path string) (string, bool, error) {
	name := f.repo()
	if name == "" {
		return "", false, nil
	}
	return f.hub.Store().FileAt(ctx, name, sha, path)
}

func (f landGit) Contains(ctx context.Context, build, sha string) (bool, bool, error) {
	if name := f.repo(); name != "" {
		return f.hub.Store().Contains(ctx, name, build, sha)
	}
	return false, false, nil
}

func (f flowGit) CoveredBy(ctx context.Context, base, sha string) (bool, error) {
	if name := f.repo(); name != "" {
		return f.hub.Store().CoveredBy(ctx, name, base, sha)
	}
	return false, nil
}

func (f flowGit) EpochPlan(ctx context.Context) (gitsync.EpochPlan, error) {
	name := f.repo()
	if name == "" {
		return gitsync.EpochPlan{}, errors.New("no repository is set for the merge flow: set it with atrium flow repo <host/owner/repo>")
	}
	return f.hub.Store().EpochPlan(ctx, name)
}

func (f flowGit) EpochMove(ctx context.Context, n int64, branch, expectOld string) (string, string, error) {
	name := f.repo()
	if name == "" {
		return "", "", errors.New("no repository is set for the merge flow: set it with atrium flow repo <host/owner/repo>")
	}
	return f.hub.Store().EpochMove(ctx, name, n, branch, expectOld)
}
