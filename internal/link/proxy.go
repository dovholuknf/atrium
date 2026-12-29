package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"github.com/dovholuknf/atrium/internal/base/text"
	"github.com/dovholuknf/atrium/internal/daemon/dictate"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/calllog"
	"github.com/dovholuknf/atrium/internal/base/cardcolors"
	"github.com/dovholuknf/atrium/internal/base/cardurl"
	"github.com/dovholuknf/atrium/internal/base/edge"
	"github.com/dovholuknf/atrium/internal/base/webasset"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link/deploy"
	"github.com/dovholuknf/atrium/internal/link/docs"
	"github.com/dovholuknf/atrium/internal/link/jsonio"
	"github.com/dovholuknf/atrium/internal/link/notify"
	"github.com/dovholuknf/atrium/internal/link/settings"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// What the hub actually answers with.
//
// ONE RULE, AND IT IS WORTH STATING BEFORE THE CODE: if the hub has the file,
// the hub serves it. Everything else goes to the room.
//
// That rule is the whole feature. `index.html`, the CSS and the JS are files
// the hub has, so changing them and restarting the hub changes the board.
// `/v1/tasks`, the event stream and the terminal websocket are not files, so
// they go to the process that owns the database and the pseudo terminals,
// which has been up for a week and is not being restarted.
//
// The board's JavaScript is untouched and cannot tell. Every URL it asks for is
// relative, so it asks whoever served the page, which is the hub.
//
// Resolved against the directory rather than against a list of prefixes. A list
// needs editing every time somebody adds a stylesheet, and the failure when
// they forget is a 404 in production for a file sitting on disk.

// Proxy serves the board from a hub.
type Proxy struct {
	// release is the hub's read of the newest GitHub release, nil on a hub that keeps none. See release.go.
	release *ReleaseCheck
	// authView and authSave are the hub board's own sign-in, nil on a hub that keeps none. See hubauth.go.
	authView func() any
	authSave func([]byte) error
	// access is the Accessing Atrium screen's list of ways in, nil on a hub that keeps none. See hubaccess.go.
	access HubAccess
	// previews is the hub's own share of published pages. See previews.go.
	previews HubPreviews
	// remind is atrium_remind's endpoint and loop, nil on a hub that never turned it on. See remind.go.
	remind *Reminders
	// handlers are what serveHubAPI dispatches through. See hubroutes.go.
	handlersOnce sync.Once
	handlers     hubHandlers
	// work is the goroutines that read or write the hub's store off a request's path. WaitWork waits for them
	// before the store closes.
	work sync.WaitGroup
	// hostname is the machine the hub runs on, spelled the way a room spells its own `Host`: both come from
	// os.Hostname. A test gives it a name of its own.
	hostname func() (string, error)
	// launchProbe is how long a room has to say whether it has a launch directory, launchProbeWait unless a test
	// shortens it.
	launchProbe time.Duration
	// resourcesDir is the state dir resources.md is read from. See resources_mcp.go.
	resourcesDir string
	hub          *Hub
	board        fs.FS
	assets       *webasset.Server
	// boardID is the hash of THIS hub's board tree. See `rewriteHealth` for why
	// it is here and not taken from the room.
	boardID string
	// views are the board views, one per worker worktree. Nil leaves them off. See views.go.
	views *views
	room  func() string
	proxy *httputil.ReverseProxy

	// clients are per-room, for the aggregate fan-out and the event streams.
	// The scoped proxy path does not use them: it goes through `proxy` and its
	// single transport.
	mu      sync.Mutex
	clients map[string]*http.Client
	// stock is every room this hub knows about, attached or not.
	stock Inventory
	dict  HubDictation
	inst  *dictate.Installer

	// feeds is the one upstream event stream per room, and the boards watching
	// them. See events.go.
	feeds *feeds

	// cardRoom is a short-lived index of which attached room holds a bare card
	// id. A card-scoped write with a bare id under more than one room resolves
	// its owning room by asking each room, and a single upload posts several
	// requests, so the answer is cached briefly to resolve once rather than fan
	// out on every one. See roomHolding.
	cardMu   sync.Mutex
	cardRoom map[string]cardLoc

	// readWaitOverride shortens `roomReadWait` for a test. Zero in a real hub.
	readWaitOverride time.Duration

	// control is the hub-side control MCP server, mounted at /_hub/mcp. Nil
	// until SetControl wires it, and a hub without one answers that path 404.
	// See control_mcp.go.
	control http.Handler

	// stopHub ends this hub's own process. Nil until SetStop, and a hub without one refuses `/v1/shutdown`.
	stopHub func()

	// audit is the operational audit log. Nil until SetAuditLog wires it, and a
	// hub without one answers /_hub/audit empty. See audit.go.
	audit AuditLog

	// approver enforces the hub-wide auto-approve flag on the permission relay.
	// Nil until an inventory is wired, because the flag it reads lives in the
	// hub's store. See autoapprove.go.
	approver *notify.AutoApprover

	// restart is the gate a hub-only deploy asks before it restarts this hub.
	// See restartgate.go.
	restart *restartGate

	// transports is the hub's ziti binds, switchable from the gear. See hubtransports.go.
	transports *HubTransports

	// firstRun answers the board's first-run panel. Nil on a hub that cannot start a room. See firstrun.go.
	firstRun FirstRun

	// capStore holds the per-room launch caps. Nil until SetLaunchCaps wires
	// it, and then every room gets the default cap. See launchcaps.go.
	capStore HubSettings
	// capBad is the stored launch_caps value last logged as unusable, so the
	// log says it once and not on every read.
	capBad string
	// deps is the item gates. Nil until SetDeps wires it, and a hub without one answers
	// /_hub/deps 404 and checks no launch. See deps.go.
	deps *deps
	// ctl is the control tools' state, kept so the gate ticker can tell a waiter through
	// the same path atrium_say takes. Nil until SetControl.
	ctl *controlMCP
	// taskMu serialises the task scheduler. See tasks.go.
	taskMu sync.Mutex
	// deploySvc is the deploy readiness, queue and owner. See deploy_forward.go.
	deploySvc  *deploy.Service
	notifyH    notifyHolder
	settingsH  settingsHolder
	forgeH     forgeHolder
	deployOnce sync.Once
	// docsSvc is the hub.s documents and file drop. See docs_forward.go.
	docsSvc  *docs.Service
	docsOnce sync.Once
	// cr is the change requests between rooms. See changerequest.go.
	cr *changeRequests
	// backlog is the hub-wide backlog and director reports. Nil answers 404. See backlog.go.
	backlog *hubstore.Store
	// items is where the hub owns items. Nil answers 404. itemRoomCall replaces the call to a room in a test. See items.go.
	items        *hubstore.Store
	itemRoomCall itemRoomCallFunc
	// roomLines replaces reading a room's ndjson routes in a test. See workusage.go.
	roomLines roomLinesFunc
	// designGit replaces the hub's git store as what the design steps read, in a test. See lifecycle_engine.go.
	designGit designGit
	flowGit   FlowGit
	landGit   LandGit
	ciRuns    func(context.Context) ([]CIPoint, error)
	hubBuild  string
	// live is the root board's version when it is read from disk. See boardlive.go.
	live *liveBoard
	// specs is the store of room specs and locks. See roomspec.go.
	specs *hubstore.Store
	// setup is what each attached room's setup was last read as. See setupwatch.go.
	setup setupWatch
	cap   capWatch
}

// NewProxy wires a hub, its board and a room chooser into one handler.
//
// `boardID` is the hash of the board being served. Empty turns the rewrite off,
// which is right for a test and wrong for a running hub.
func NewProxy(hub *Hub, board fs.FS, boardID string, room func() string) *Proxy {
	p := &Proxy{hub: hub, board: board, boardID: boardID, room: room,
		hostname: os.Hostname, launchProbe: launchProbeWait}
	if board != nil {
		p.assets = webasset.New(board)
	}
	p.feeds = newFeeds(p)
	// An ssh stream's open, close and refusal are audit lines under the target room.
	if hub.OnStream == nil {
		hub.OnStream = p.RecordAudit
	}
	// A ROOM'S CLAUDE LOGIN GONE is said once, as a notice about the room. See internal/daemon/loginneeded.go.
	if hub.OnLogin == nil {
		hub.OnLogin = func(room, reason string) {
			if n := p.notifier(); n != nil {
				n.Remind(Notice{Name: "room " + room, Reason: ReasonLogin, Room: room})
			}
		}
	}
	if hub.OnRunaway == nil {
		hub.OnRunaway = func(room, proc string) {
			if n := p.notifier(); n != nil {
				n.Remind(Notice{Name: "room " + room + " " + proc, Reason: ReasonRunaway, Room: room})
			}
		}
	}
	everyOf(hub).mu.Lock()
	everyOf(hub).onChange = p.feeds.everywhereChanged
	everyOf(hub).mu.Unlock()
	// A ROOM'S STREAM COMING UP is when the board-wide approver sweeps that room.
	// See autoapprove.go.
	p.feeds.connected = func(room string) {
		if ap := p.autoApprover(); ap != nil {
			ap.SweepRoomIfOn(context.Background(), room)
		}
	}
	p.restart = newRestartGate(func(state map[string]any) {
		data, err := json.Marshal(state)
		if err != nil {
			return
		}
		p.feeds.broadcast(wire.Event{Kind: restartEvent, Data: data})
	}, p.feeds.watchers, func(kind, detail string) { p.RecordAudit("", kind, detail) })

	p.proxy = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			// A HOST PER ROOM, AND THE ROOM'S NAME IS IN IT ON PURPOSE.
			//
			// Nothing resolves this name: which connection the request goes
			// down is decided by `DialContext` below, from the room on the
			// context. But `http.Transport` KEYS ITS CONNECTION POOL BY HOST,
			// and `DialContext` only runs when the pool has nothing to reuse.
			//
			// With one fixed host, a request for beta would happily reuse an
			// idle connection dialled to alpha and land in the wrong room,
			// which is a click in the aggregate view opening somebody else's
			// card. Putting the room in the host gives each one its own pool.
			r.Out.URL.Scheme = "http"
			name, _ := r.Out.Context().Value(roomKey{}).(string)
			r.Out.URL.Host = hostFor(name)
			// THE TAG COMES OFF BEFORE THE ROOM SEES IT. A room minted the
			// bare id and knows nothing about `room~id`, so sending the tagged
			// form would be a 404 on every card clicked from an aggregate list.
			r.Out.URL.Path = untag(r.Out.URL.Path)
			// A TAGGED PULL ANSWER IS READ AND REWRITTEN, so it must not arrive compressed. See retagPR.
			if t, _ := r.Out.Context().Value(taggedKey{}).(string); t != "" && prIDIn(r.Out.URL.Path) != "" {
				r.Out.Header.Del("Accept-Encoding")
			}
			// So is an open's, and a placed paste's, which a room too old to read the hub's rows may refuse. See
			// retagOpen and retryDeaf.
			if pp, _ := r.Out.Context().Value(placedKey{}).(*placedPaste); r.Out.URL.Path == "/v1/open" || pp != nil {
				r.Out.Header.Del("Accept-Encoding")
			}
			// So is an answer to a page, which the item's record is added to. See recordVerdict.
			if verdictPath(r.Out.URL.Path) {
				r.Out.Header.Del("Accept-Encoding")
			}
			// The browser's Host is forwarded, so anything building a link
			// builds one pointing at the hub, which is the address a browser
			// can reach. Nothing in the room reads it today, which is what
			// makes this safe rather than what makes it unnecessary.
			r.Out.Host = r.In.Host
			// Always set or removed here, so a browser cannot name the host itself.
			r.Out.Header.Del(seenhost.HeaderName)
			if b := seenhost.Base(""); b != "" {
				r.Out.Header.Set(seenhost.HeaderName, b)
			}
			r.SetXForwarded()
		},
		Transport: &http.Transport{
			DialContext: p.dial,
			// KEEP-ALIVE IS THE POINT. One pooled connection answers hundreds
			// of requests, so the room dials rarely.
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 64,
			// COMFORTABLY MORE THAN THE EVENT STREAM'S KEEPALIVE, which is 25
			// seconds. An idle timeout under that would cut the stream between
			// pings and the board would spend its life reconnecting.
			IdleConnTimeout: 90 * time.Second,
			// ZERO, meaning no limit, and this is not an oversight. The event
			// stream sends its first byte when something happens, which may be
			// an hour after the request. A response header timeout would kill
			// exactly the endpoint the board depends on most.
			ResponseHeaderTimeout: 0,
			ExpectContinueTimeout: time.Second,
			// The link is already encrypted by the transport. There is no
			// second TLS layer inside it to configure.
			ForceAttemptHTTP2: false,
		},
		// IMMEDIATE FLUSH, and this is the single line that decides whether a
		// proxied atrium feels like atrium.
		//
		// -1 means every write goes straight out. The event stream and the
		// terminal both send small messages that matter the instant they
		// happen, and any buffering turns a live board into one that updates in
		// clumps.
		FlushInterval:  -1,
		ModifyResponse: p.rewrite,
		ErrorHandler:   p.oops,
	}
	return p
}

func (p *Proxy) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	// THE ROOM COMES OFF THE REQUEST, not off this connection.
	//
	// `http.Transport` calls this with no request in hand, so the room has to
	// arrive through the context. `Rewrite` puts it there, because that is the
	// last place both the request and the outbound connection are in scope.
	name, _ := ctx.Value(roomKey{}).(string)
	if name == "" && p.room != nil {
		name = p.room()
	}
	if name == "" {
		name = p.hub.Only()
	}
	if name == "" {
		return nil, ErrNoRoom
	}
	c, err := p.hub.Dial(ctx, name)
	return lagWrap(c, name), err
}

// roomKey carries the chosen room from the rewrite into the dial.
type roomKey struct{}

type taggedKey = wire.TaggedKey

func hostFor(room string) string { return wire.HostFor(room) }

// roomFor answers which room a request is for, and whether it named one.
//
// A HEADER ON JSON AND A QUERY PARAMETER ON THE WEBSOCKET, because a websocket
// cannot set a header. Both are read here so nothing else has to know there are
// two spellings.
//
// An id of the form `room~card` names a room too, and that is what makes an
// aggregate board clickable: the board got the id from a merged list and hands
// it straight back in the next url without knowing what it means.
//
// THE CARD BEATS THE HEADER. A card lives on one room, so a header naming
// another can only be wrong about it. See cardroute.go.
func (p *Proxy) roomFor(r *http.Request) (name string, named bool) {
	if v, _ := r.Context().Value(cardRoomKey{}).(string); v != "" {
		return v, true
	}
	if room, _ := wire.SplitTag(cardIDIn(r.URL.Path)); room != "" {
		return room, true
	}
	if room, _ := wire.SplitTag(prIDIn(r.URL.Path)); room != "" {
		return room, true
	}
	if v := strings.TrimSpace(r.Header.Get(wire.RoomHeader)); v != "" {
		return v, true
	}
	if v := strings.TrimSpace(r.URL.Query().Get(wire.RoomParam)); v != "" {
		return v, true
	}
	// Exactly one room needs no choosing. The operator was explicit: do not
	// ask when there is nothing to ask about.
	//
	// UNLESS THE HUB REMEMBERS ANOTHER ONE'S WORK. One room attached is not the
	// same as one room existing: a laptop that is shut still has cards on it,
	// the hub knows what they were, and scoping straight to the single live
	// room would drop them from the board entirely. That is the case decision
	// 16 is about, and it is the common one, because rooms are machines and
	// machines get shut.
	if only, merged := p.merged(); !merged {
		return only, false
	}
	return "", false
}

// merged reports whether a request that names no room gets the merged view, and
// the one room it gets otherwise.
//
// ONE ANSWER FOR THE LISTS AND THE STREAM. `roomFor` decides whether `/v1/tasks`
// comes back tagged, and `serveEvents` decides whether an event does. They
// disagreed once: the stream asked only whether one room was attached, so with
// one room live and another remembered the list said `sg4~01a0`, every event said
// `01a0`, and the board drew each card twice.
func (p *Proxy) merged() (only string, merged bool) {
	only = p.hub.Only()
	if only == "" || p.rememberingOthers(only) {
		return "", true
	}
	return only, false
}

// rememberingOthers reports whether the hub is holding cards for a room other
// than this one.
func (p *Proxy) rememberingOthers(besides string) bool {
	stock := p.inventory()
	if stock == nil {
		return false
	}
	names, err := stock.Holding()
	if err != nil {
		return false
	}
	for _, n := range names {
		if !wire.EqualFold(n, besides) {
			return true
		}
	}
	return false
}

// cardIDIn pulls the id out of `/v1/tasks/<id>/...`, which is the only shape
// that carries one.
func cardIDIn(path string) string {
	const pre = "/v1/tasks/"
	if !strings.HasPrefix(path, pre) {
		return ""
	}
	rest := strings.TrimPrefix(path, pre)
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// untag rewrites `/v1/tasks/room~id/...` back to `/v1/tasks/id/...` on the way
// to a room, so the room sees the id it minted and needs to know nothing.
func untag(path string) string {
	// A pull row's `room~pr_...` comes off the same way. See pulls.go.
	if id := prIDIn(path); id != "" {
		if room, bare := wire.SplitTag(id); room != "" {
			return strings.Replace(path, "/v1/prs/"+id, "/v1/prs/"+bare, 1)
		}
		return path
	}
	id := cardIDIn(path)
	if id == "" {
		return path
	}
	room, bare := wire.SplitTag(id)
	if room == "" {
		return path
	}
	return strings.Replace(path, "/v1/tasks/"+id, "/v1/tasks/"+bare, 1)
}

// cardLoc is one cached card->room answer, with when it was learned.
type cardLoc struct {
	room string
	at   time.Time
}

// cardRoomTTL is how long a resolved card->room answer is trusted. A card does
// not move between rooms, so the only thing this can get wrong is a room
// detaching, and cachedCardRoom rechecks the live attachment before it trusts a
// cached answer anyway. Minutes rather than seconds since item 63, because every
// request naming a card now resolves, including the board's scoped polls.
const cardRoomTTL = 2 * time.Minute

// roomHolding finds which attached room holds a bare card id.
//
// A card id is globally unique, so at most one attached room owns it. This asks
// each room for the card - a bounded GET `/v1/tasks/<id>` per room - and takes
// the first that answers 200. It runs on every request that names a bare card,
// header or not (see cardroute.go), so the answer is cached. See cardRoomTTL.
//
// A quiet room contributes nothing, exactly as the aggregate fan-out treats one:
// it is skipped rather than failing the whole resolution.
//
// RETURN ON THE FIRST ROOM THAT CLAIMS IT, not once every room has answered.
// This resolution gates a terminal attach: the websocket upgrade is not
// forwarded until the owning room is known, and the browser's socket sits in
// CONNECTING the whole time. Waiting for the slowest room meant one room
// mid-restart or asleep held every attach for its whole card lookup, the
// connecting socket was torn down and retried, and the flicker got worse with
// every room added. Because the id is globally unique there is no second opinion
// to wait for: the first room to answer yes is the owner, so a slow non-owner
// can no longer stall the attach. The all-miss case still drains every answer,
// which is correct - a card no room claims is genuinely gone.
func (p *Proxy) roomHolding(r *http.Request, bare string, rooms []wire.Attached) (string, bool) {
	if room, ok := p.cachedCardRoom(bare); ok {
		return room, true
	}
	type held struct {
		room string
		has  bool
	}
	results := make(chan held, len(rooms))
	for _, room := range rooms {
		go func(name string) {
			results <- held{room: name, has: p.roomHasCard(r, name, bare)}
		}(room.Name)
	}
	for range rooms {
		if h := <-results; h.has {
			p.rememberCardRoom(bare, h.room)
			return h.room, true
		}
	}
	return "", false
}

// roomHasCard reports whether one room holds a card, by asking it for the card
// and reading only the status. Bounded, and any error is a no rather than a
// failure, so a quiet room is simply not the owner.
func (p *Proxy) roomHasCard(r *http.Request, room, bare string) bool {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://"+hostFor(room)+"/v1/tasks/"+url.PathEscape(bare), nil)
	if err != nil {
		return false
	}
	res, err := p.roomClient(room).Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	// THE ID IT ANSWERED WITH MUST BE THE ID ASKED ABOUT. A room that learns to
	// answer a name (handle-addressed-http R2) answers 200 for `rnd` on every
	// room that has one, and the first to answer would be cached as the owner.
	// So a name can never be "held" through this path, whatever a room answers.
	var body struct {
		ID string `json:"id"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body)
	// Drained so the pooled connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	return res.StatusCode == http.StatusOK && err == nil && body.ID == bare
}

// cachedCardRoom returns a recently resolved owner for a bare id, and only while
// that room is still attached: a cached name for a room that has since gone is
// worse than resolving again.
func (p *Proxy) cachedCardRoom(bare string) (string, bool) {
	p.cardMu.Lock()
	defer p.cardMu.Unlock()
	loc, ok := p.cardRoom[bare]
	if !ok || time.Since(loc.at) > cardRoomTTL {
		return "", false
	}
	if !p.hub.Has(loc.room) {
		return "", false
	}
	return loc.room, true
}

// rememberCardRoom records which room a bare id resolved to.
func (p *Proxy) rememberCardRoom(bare, room string) {
	p.cardMu.Lock()
	defer p.cardMu.Unlock()
	if p.cardRoom == nil {
		p.cardRoom = map[string]cardLoc{}
	}
	p.cardRoom[bare] = cardLoc{room: room, at: time.Now()}
}

// ServeHTTP is the rule.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t0 := time.Now()
	seenhost.Note(r)
	// THE ROOM'S SSH ROUTE IS NOT REACHABLE FROM A BOARD REQUEST, and neither are the headers it trusts. Everything
	// under `/_link/` is a 404 here, and the two headers the hub sets itself on a stream are dropped from whatever is
	// forwarded, so no request can reach the route or forge who is calling. See stream.go.
	r.Header.Del("X-Atrium-Caller")
	r.Header.Del("X-Atrium-Stream")
	if r.URL.Path == "/_link" || strings.HasPrefix(r.URL.Path, "/_link/") {
		http.NotFound(w, r)
		return
	}
	// A BOARD VIEW IS NAMED BY THE HOST, `<name>.localhost`, and carried on the
	// context so the files and every `build` answer come from that view. The rest
	// of the hub is the same for every view. See views.go.
	if v, ok := p.viewOf(r); !ok {
		p.noView(w, r)
		return
	} else if v != nil {
		r = r.WithContext(context.WithValue(r.Context(), viewKey{}, v))
	}
	// A ROOM'S LOOPBACK PORT, at /<room>/preview/<port>/. See preview.go.
	if p.servePreview(w, r) || p.servePage(w, r) {
		return
	}
	// THE CONTROL MCP SERVER, ahead of the rest of the hub API because it sets
	// its own content type and streams: serveHubAPI marks everything JSON, which
	// is wrong for this. Loopback only, and refused otherwise. See serveControl.
	if strings.HasPrefix(r.URL.Path, "/_hub/mcp") {
		p.serveControl(w, r)
		return
	}
	// The hub's own, under a reserved prefix so it can never collide with a
	// board route the room grows later.
	if strings.HasPrefix(r.URL.Path, "/_hub/") {
		p.serveHubAPI(w, r)
		return
	}
	// THE HUB'S GIT STORE, for the operator. Its own file, because who may reach it depends on which
	// listener the request came in on. See git_store.go.
	if strings.HasPrefix(r.URL.Path, "/git/") {
		p.serveGitStore(w, r)
		return
	}
	// STOPPING A ROOM IS NOT SOMETHING THE HUB MAY DO, and refusing it here is
	// closing a hole rather than withholding a feature.
	//
	// `POST /v1/shutdown` is guarded by a loopback check on `r.RemoteAddr`
	// (internal/daemon/shutdown.go). Through a link, the room sees a connection
	// that terminates inside its own process, so that check would pass for
	// anybody who could reach the hub. The rule the daemon already states for
	// shares applies here word for word: once something else can reach it,
	// loopback stops meaning "this machine".
	if r.URL.Path == "/v1/shutdown" && r.Method == http.MethodPost && p.stopHub != nil && edge.LocalOperator(r) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"hub":true}`)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		go p.stopHub()
		return
	}
	if r.URL.Path == "/v1/shutdown" || r.URL.Path == "/v1/restart-wrap" || r.URL.Path == "/v1/restart-pty-host" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":"a hub cannot stop a room. `+
			`run atrium stop on the machine the room is on."}`)
		return
	}
	// OVERLAY SETUP AND TEARDOWN ARE FOR THE MACHINE THEY RUN ON. The room checks the caller's address, and through
	// a link every caller is the hub, so the room's own gate cannot see who is asking. Refused here as with shutdown.
	if strings.HasPrefix(r.URL.Path, "/v1/overlays/") &&
		(strings.HasSuffix(r.URL.Path, "/setup") || strings.HasSuffix(r.URL.Path, "/teardown")) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":"set up overlays from the machine they are for"}`)
		return
	}
	// GIT SYNC IS BETWEEN THE HUB AND ITS ROOMS, NOT THE BOARD. A room serves its claude/*
	// branches and takes sync requests at /v1/git/, and the hub reaches them through
	// Hub.Transport, never through this proxy. Forwarding them would let anybody who can
	// reach the board list and fetch every branch under the room's git root and start a sync.
	if r.URL.Path == "/v1/git" || strings.HasPrefix(r.URL.Path, "/v1/git/") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":"git on a room is reached by the hub's own sync and collect, never through the board"}`)
		return
	}
	// THE RECOGNISER TABLE IS THE HUB'S, in every view. See recognisers.go.
	if p.hubRecognisersRoute(w, r) {
		return
	}
	// AND A PASTE WITH NO ROOM NAMED IS RECOGNISED BY THE HUB, whatever build a room runs. See recogniseroute.go.
	if p.hubRecognise(w, r) {
		return
	}
	// A CLIP FROM THE HUB'S BOARD IS TRANSCRIBED ON THE HUB when it has speech to text, whichever room holds the
	// card. See hubdictate.go.
	if p.hubDictate(w, r) {
		return
	}
	// A REQUEST THAT NAMES A CARD GOES WHERE THE CARD IS, whatever the header
	// says. Ahead of startsNothing so that sees the room the work would land on.
	// See cardroute.go.
	var placed bool
	if r, placed = p.placeCard(w, r); !placed {
		return
	}
	// A REQUEST THAT NAMES A PULL REVIEW GOES WHERE THE REVIEW IS. See pulls.go.
	if r, placed = p.placePR(w, r); !placed {
		return
	}
	// A NEW PULL REVIEW WITH NO ROOM NAMED GOES TO THE LEAST BUSY ROOM. See prclaim.go.
	if r, placed = p.placeNewPR(w, r); !placed {
		return
	}
	// A PASTED LINK TO OPEN GOES TO THE ROOM THAT HOLDS IT, OR THE LEAST BUSY ONE. See openroute.go.
	if r, placed = p.placeOpen(w, r); !placed {
		return
	}
	// A PASTED PR'S WORKTREE GOES TO THE ROOM THAT HOLDS THE PR, OR THE LEAST BUSY ONE. See prworktreeroute.go.
	if r, placed = p.placePRWorktree(w, r); !placed {
		return
	}
	w = p.releaseOnRefusal(w, r)
	// AN UNSCOPED LAUNCH GOES TO THE ROOM ON THE CALLER'S MACHINE THAT HAS THE
	// DIRECTORY. Ahead of startsNothing so that sees the room it lands on. See
	// launchroute.go.
	if r, placed = p.placeLaunch(w, r); !placed {
		return
	}
	// A ROOM ON ITS WAY OUT STARTS NOTHING NEW.
	//
	// That is the whole difference between marking a room for deletion and
	// deleting one. Everything already running carries on and is worked out
	// normally, the room stays on every list, and nothing is destroyed: the one
	// thing that changes is that no more work lands there.
	//
	// Checked here rather than on the room, because it is the HUB's decision.
	// The room has no idea it has been marked, and telling it would be a second
	// copy of a fact somebody can change while that room is offline.
	if p.startsNothing(w, r) {
		return
	}
	// THE EVENT STREAM IS NEVER PROXIED. It is fanned in once per room and
	// dealt back out, so a browser holds one stream rather than one per room
	// per tab, and so a stream can say which room it wants in its URL, which
	// is the only place an EventSource can say anything.
	if p.eventsFor(w, r) {
		return
	}
	// The phone page lives in a directory of the board. Without the slash it is sent to the slash, the way the
	// room's own file server does, so a typed /m lands on it.
	if r.URL.Path == "/m" && p.board != nil {
		http.Redirect(w, r, "/m/", http.StatusMovedPermanently)
		return
	}
	// A DOCUMENT'S ADDRESS, /d/<slug> and /d/<slug>@<n>, is the phone page: the same /m shell,
	// which reads the path and asks /_hub/docs for the rest. No new HTML. The hub does not look
	// the slug up, so a deleted or unknown one answers with the shell too and the page says what
	// the metadata call does. See docs_api.go.
	if strings.HasPrefix(r.URL.Path, "/d/") && p.board != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if _, _, ok := ParseDocPath(r.URL.Path); !ok {
			http.NotFound(w, r)
			return
		}
		p.serveAsset(w, r, "m/index.html")
		return
	}
	// THE DOCUMENT LIST, /m/docs, is the same shell, so a reload on the phone's list is not a 404.
	if (r.URL.Path == "/m/docs" || r.URL.Path == "/m/docs/") && p.board != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		p.serveAsset(w, r, "m/index.html")
		return
	}
	// A CARD'S READABLE ADDRESS is the board page, and the page resolves the
	// name. See internal/cardurl.
	if p.board != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if page, isCard := cardurl.Page(r.URL.Path); isCard {
			if page == "" {
				cardurl.NotFound(w, r.URL.Path)
				return
			}
			p.serveAsset(w, r, page)
			return
		}
	}
	if name, ok := p.asset(r.Context(), r.URL.Path); ok {
		p.serveAsset(w, r, name)
		return
	}

	// The input-lag switch, read off a settings write in every scope so the hub
	// times its own hop whichever view the checkbox was pressed in. See
	// inputlagsetting.go.
	lagOn, lagNamed := p.settingsService().NoteInputLag(r)
	// The context limit per harness, the hub's in every scope. See contextlimits.go.
	limits, limitsNamed, limitsErr := p.settingsService().NoteContextLimits(r)
	// The default worker model and budget, the hub's too. See workerpolicy.go.
	policy, policyNamed, policyErr := p.settingsService().NoteWorkerPolicy(r)
	// The terminal list's sort and grouping, the hub's the same way. See settings/listview.go.
	view, viewNamed, viewErr := p.settingsService().NoteListView(r)
	// The usage pause's switch and limits, the hub's so one number stops every room. See settings/usagepause.go.
	usage, usageNamed, usageErr := p.settingsService().NoteUsagePause(r)

	// The strip's order goes to every room, named or not. See pinorder.go.
	if ids, ok := pinOrderIn(r); ok {
		p.fanPinOrder(w, r, ids)
		return
	}

	if p.hubAuth(w, r) || p.hubAccess(w, r) || p.hubPreviewsBoard(w, r) || p.hubFlags(w, r) {
		return
	}
	room, named := p.roomFor(r)
	if room != "" && !named && p.oneRoomSettings(w, r, room) {
		return
	}
	if room == "" {
		// NO ROOM NAMED AND MORE THAN ONE ATTACHED: the aggregate view.
		if limitsNamed {
			if limitsErr != nil {
				writeErrBody(w, http.StatusBadRequest, limitsErr.Error())
				return
			}
			p.settingsService().AnswerContextLimits(w, r, limits)
			return
		}
		if usageNamed {
			if usageErr != nil {
				writeErrBody(w, http.StatusBadRequest, usageErr.Error())
				return
			}
			p.settingsService().AnswerUsagePause(w, r, usage)
			return
		}
		if viewNamed {
			if viewErr != nil {
				writeErrBody(w, http.StatusBadRequest, viewErr.Error())
				return
			}
			p.settingsService().AnswerListView(w, r, view)
			return
		}
		if policyNamed {
			if policyErr != nil {
				writeErrBody(w, http.StatusBadRequest, policyErr.Error())
				return
			}
			p.settingsService().AnswerWorkerPolicy(w, r, policy)
			return
		}
		if lagNamed {
			p.settingsService().FanInputLag(w, r, lagOn)
			return
		}
		// The terminal width floor goes to every room. See mincolssetting.go.
		if payload, ok := settings.MinColsIn(r); ok {
			p.fanMinCols(w, r, payload)
			return
		}
		// Clearing a column from the ALL view clears it on every room. See prune.go.
		if payload, ok := pruneIn(r); ok {
			p.fanPrune(w, r, payload)
			return
		}
		if r.URL.Path == "/v1/health" {
			p.health(w, r)
			return
		}
		// Paged, sorted and cut at the hub, which a row in the merge table
		// cannot express. See `history`.
		if r.URL.Path == "/v1/history" && r.Method == http.MethodGet && len(p.hub.Rooms()) > 0 {
			p.history(w, r)
			return
		}
		// Every room's says, merged by time and paged with a cursor per room. See says.go.
		if r.URL.Path == "/v1/says" && r.Method == http.MethodGet && len(p.hub.Rooms()) > 0 {
			p.says(w, r)
			return
		}
		// THE BOARD SKIN IS THE HUB'S IN THE ALL VIEW, not borrowed from a room.
		// Read gives the hub's skin over the borrowed settings; a skin-only save
		// lands on the hub rather than being refused for want of a room. Anything
		// else about `/v1/settings` falls through to the borrow below unchanged.
		if p.hubSettings(w, r) {
			return
		}
		// The pulls index is merged at the hub, with counts. See pulls.go.
		if p.pullsList(w, r) {
			return
		}
		if p.aggregate(w, r, r.URL.Path) {
			return
		}
		if room == "" && p.themesMerged(w, r) {
			return
		}
		// A READ THE BOARD CANNOT DRAW WITHOUT goes to the first room rather
		// than being refused.
		//
		// These are machine-shaped and merging them would be a lie: four
		// machines have four editors and four sets of terminal themes. But the
		// board asks for them to DRAW ITSELF, not to tell you about a machine,
		// and refusing left it collecting 409s and rendering panes empty.
		//
		// One room's answer, which is a choice the operator can override by
		// scoping to the room they mean. Writing one is still refused, because
		// that is the question `needsARoom` exists to ask.
		// A board stall report is a log line, and any room's log will do.
		if (r.Method == http.MethodGet && borrowed[r.URL.Path]) || (r.Method == http.MethodPost && r.URL.Path == "/v1/board/stall") {
			if first := p.firstRoom(); first != "" {
				room = first
			}
		}
		// A write, or a read nothing knows how to merge, with more than one room
		// attached and no room named. A question.
		//
		// Never for a request that names a card: `placeCard` already resolved a
		// bare id to its owning room, which is what fixed the paste-into-a-terminal
		// 409. Only a genuinely machine-shaped write like `/v1/settings` gets here.
		if room == "" {
			if rooms := p.hub.Rooms(); len(rooms) > 1 {
				needsARoom(w, rooms)
				return
			}
		}
	}
	// Carried on the context, which is the only thing that reaches the dial.
	ctx := context.WithValue(r.Context(), roomKey{}, room)
	// Whether the room was named BY A TAG, in the path or a launch's body, which
	// decides whether the answer needs one putting back, is already on the
	// context. See `placeCard` and `retagCard`.
	// A READ THAT A SILENT ROOM HOLDS IS ANSWERED, and not left open. See
	// `roomReadWait`. The timer only covers the wait for the headers and any body
	// `rewrite` reads: it stops on the way out, so a large download is not cut short.
	if r.Method == http.MethodGet && !isStream(r) {
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		wait := time.AfterFunc(p.readWait(), func() { cancel(errRoomSlow) })
		defer wait.Stop()
		ctx = context.WithValue(ctx, headerWaitKey{}, wait)
	}
	r = r.WithContext(ctx)
	if isUpload(r) {
		var done func(string)
		w, r, done = timeUpload(w, r, t0)
		defer done(room)
	}
	// The other rooms get the list from the hub; this one gets the write itself.
	if limitsNamed && limitsErr == nil {
		go p.fanContextLimits(context.Background(), limits, room)
	}
	if policyNamed && policyErr == nil {
		go p.fanWorkerPolicy(context.Background(), policy, room)
	}
	if usageNamed && usageErr == nil {
		go p.settingsService().FanUsagePause(context.Background(), usage, room)
	}
	if viewNamed && viewErr == nil {
		go p.settingsService().FanListView(context.Background(), view, room)
	}
	p.proxy.ServeHTTP(w, r)
}

// roomReadWait is how long a proxied read waits for a room's headers.
//
// THE TRANSPORT HAS NO RESPONSE HEADER TIMEOUT, on purpose: the event stream
// sends nothing until something happens. But that left every other read
// unbounded too. After a hub-only restart a room can sit attached and silent
// for minutes, and each board poll then held a request open here for as long
// as that lasted. Six of them fill a browser's connections to the hub, shared
// by every tab and popped-out window, and after that not even the hub's own
// `/_hub/*` answers get through. So a read that hears nothing in this long is
// answered with a 503 naming the room. That is under the board's own 15s bound
// in `api()`, so the board sees the reason and not just its own give-up.
const roomReadWait = 12 * time.Second

// errRoomSlow is the cause a read is cancelled with when its room says nothing
// for `roomReadWait`. `oops` reads it to say so, rather than calling it a
// cancelled request.
var errRoomSlow = errors.New("the room did not answer in time")

type headerWaitKey struct{}

// readWait is `roomReadWait`, or the test's override.
func (p *Proxy) readWait() time.Duration {
	if p.readWaitOverride > 0 {
		return p.readWaitOverride
	}
	return roomReadWait
}

// asset decides whether the hub has this file.
func (p *Proxy) asset(ctx context.Context, urlPath string) (string, bool) {
	board, _ := p.boardFor(ctx)
	if board == nil {
		return "", false
	}
	clean := path.Clean("/" + strings.TrimPrefix(urlPath, "/"))
	if clean == "/" {
		clean = "/index.html"
	}
	name := strings.TrimPrefix(clean, "/")
	if name == "" {
		return "", false
	}
	// `..` cannot survive path.Clean on an absolute path, so what is left is a
	// name under the board directory or nothing.
	f, err := board.Open(name)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return "", false
	}
	if st.IsDir() {
		// A directory answers with its index page, as the room's file server does (/m/ is the phone page).
		idx := name + "/index.html"
		if g, err := board.Open(idx); err == nil {
			_ = g.Close()
			return idx, true
		}
		return "", false
	}
	return name, true
}

func (p *Proxy) serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	// The same server the room's own board uses: gzip, ETags, and the same
	// caching rules. See internal/webasset.
	_, assets := p.boardFor(r.Context())
	// The build this page is, read by checkBuild in js/terminal-links.js. The same id health answers.
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		w.Header().Set("Server-Timing", `build;desc="`+p.buildFor(r.Context())+`"`)
		r.Header.Del("If-None-Match")
	}
	if !assets.Serve(w, r, name) {
		http.NotFound(w, r)
	}
}

// rewrite is everything the hub changes on the way back out.
func (p *Proxy) rewrite(res *http.Response) error {
	// Stopped on the way out, not on arrival: a retag below reads the whole body before the board gets a header.
	if res.Request != nil {
		if wait, ok := res.Request.Context().Value(headerWaitKey{}).(*time.Timer); ok {
			defer wait.Stop()
		}
	}
	if err := p.rewriteHealth(res); err != nil {
		return err
	}
	if err := p.rewriteOldRoom(res); err != nil {
		return err
	}
	// A pull row's answer has its own `pr` object to tag and a findings list that must not be re-marshalled.
	if res.Request != nil && prIDIn(res.Request.URL.Path) != "" {
		return p.retagPR(res)
	}
	// A placed paste a room too old to read the hub's rows refused goes on to the next room. See recogniseroute.go.
	placed, err := p.retryDeaf(res)
	if err != nil {
		return err
	}
	if placed != "" {
		res.Header.Set(PlacedRoomHeader, placed)
	}
	if res.Request != nil && res.Request.URL.Path == "/v1/open" {
		room, _ := res.Request.Context().Value(openRoomKey{}).(string)
		if placed != "" {
			room = placed
		}
		return p.retagOpen(res, room)
	}
	if err := p.recordVerdict(res); err != nil {
		return err
	}
	return p.retagCard(res)
}

// retagCard puts the room back on a single card's id.
//
// THE OTHER HALF OF `untag`, AND WITHOUT IT THE TAG SURVIVES EXACTLY ONE HOP.
//
// A merged list hands the board `athens~01a0`. The board clicks it and asks for
// `/v1/tasks/athens~01a0`, which the hub strips to `/v1/tasks/01a0` because the
// room minted that id and knows nothing about rooms. The room then answers with
// its own payload, in which `id` is `01a0`.
//
// So the board, which had a tagged id, now holds a bare one, and every url it
// builds from THAT is unaddressable: the terminal websocket went to
// `/v1/tasks/01a0/attach`, which names no room, and with two rooms attached the
// hub can only refuse it. The symptom is a terminal that never attaches and a
// board quietly collecting 409s.
//
// Only in aggregate mode, and only for a request that arrived carrying a tag.
// A scoped board asked a room directly and wants the room's own answer.
func (p *Proxy) retagCard(res *http.Response) error {
	if res.Request == nil || res.StatusCode != http.StatusOK {
		return nil
	}
	// FROM THE CONTEXT, NOT THE PATH. `res.Request` is the OUTBOUND request,
	// and `Rewrite` already took the tag off it, so reading the path here finds
	// the bare id every time and this quietly does nothing.
	room, _ := res.Request.Context().Value(taggedKey{}).(string)
	if room == "" {
		return nil
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		// A download, a terminal, an icon. Nothing with an id in it, and
		// reading it into memory to find out would be the one place this
		// design promises not to.
		return nil
	}
	orig := res.Body
	raw, err := io.ReadAll(io.LimitReader(orig, 8<<20))
	if err != nil {
		orig.Close()
		return err
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		// Not an object we understand. Passed through rather than failed.
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), orig), orig}
		return nil
	}
	// The same fields the list and the event stream tag, for the same reason:
	// all three have to describe the same card.
	obj["room"] = room
	for _, field := range []string{"id", "task_id"} {
		if id, ok := obj[field].(string); ok && id != "" {
			obj[field] = wire.TagFor(room, id)
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		orig.Close()
		res.Body = io.NopCloser(bytes.NewReader(raw))
		return nil
	}
	orig.Close()
	res.Body = io.NopCloser(bytes.NewReader(out))
	res.ContentLength = int64(len(out))
	res.Header.Set("Content-Length", fmt.Sprint(len(out)))
	return nil
}

// rewriteHealth answers /v1/health's `build` field with the hub's board hash. A room hashes its own copy of the board,
// so passing it through would make every poll report a new build and reload every tab.
func (p *Proxy) rewriteHealth(res *http.Response) error {
	if p.boardID == "" || res.Request == nil || res.Request.URL.Path != "/v1/health" {
		return nil
	}
	if res.StatusCode != http.StatusOK {
		return nil
	}
	orig := res.Body
	raw, err := io.ReadAll(io.LimitReader(orig, 1<<20))
	if err != nil {
		orig.Close()
		return err
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		// Not JSON we understand. Passed through rather than failed: health is
		// how the board decides atrium is up, and breaking it here would be
		// worse than a build id that is briefly wrong.
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), orig), orig}
		return nil
	}
	// Kept under its own name, so the room's build is still visible to anybody
	// debugging a version skew between the two halves.
	if was, ok := body["build"]; ok {
		body["room_build"] = was
	}
	body["build"] = p.buildFor(res.Request.Context())
	// One room attached scopes health to it, and `atrium wait` reads the link from these, which a room never sends.
	if _, ok := body["rooms"]; !ok {
		rooms := p.hub.Rooms()
		names := make([]string, 0, len(rooms))
		for _, a := range rooms {
			names = append(names, a.Name)
		}
		sort.Strings(names)
		body["rooms"], body["room_names"] = len(rooms), names
	}
	out, err := json.Marshal(body)
	if err != nil {
		orig.Close()
		res.Body = io.NopCloser(bytes.NewReader(raw))
		return nil
	}
	orig.Close()
	res.Body = io.NopCloser(bytes.NewReader(out))
	res.ContentLength = int64(len(out))
	res.Header.Set("Content-Length", fmt.Sprint(len(out)))
	return nil
}

// oops is what a request gets when the room cannot answer.
//
// IT SAYS WHICH HALF IS DOWN. "Bad gateway" on a split system sends somebody to
// read the wrong logs. A hub with no room is a normal state that happens every
// time a room restarts, and the board should say so in words.
func (p *Proxy) oops(w http.ResponseWriter, r *http.Request, err error) {
	code := http.StatusBadGateway
	msg := "the room did not answer: " + err.Error()
	if errors.Is(context.Cause(r.Context()), errRoomSlow) {
		room, _ := r.Context().Value(roomKey{}).(string)
		code = http.StatusServiceUnavailable
		msg = fmt.Sprintf("the room %s is attached but did not answer in %s. it may still be "+
			"reconnecting after a restart. the board tries again on its next poll.", room, p.readWait())
		if room == "" {
			msg = fmt.Sprintf("the room is attached but did not answer in %s. it may still be "+
				"reconnecting after a restart. the board tries again on its next poll.", p.readWait())
		}
		err = errRoomSlow
	} else if errors.Is(err, ErrNoRoom) {
		code = http.StatusServiceUnavailable
		msg = "no room is attached to this hub. the hub serves the board and holds nothing, " +
			"so until a room connects there is nothing to show. run `atrium room join` on the " +
			"machine your agents are on."
		// A REQUEST FOR A ROOM THE HUB KNOWS ABOUT SAYS SO BY NAME.
		//
		// This is what every operation on a card from an offline room lands on,
		// and "no room is attached" is wrong there in a way that matters: there
		// are rooms attached, just not that one. The board shows this sentence,
		// so it has to be about the thing that was clicked.
		//
		// NO QUEUEING BEHIND IT. Not "we will apply this when the machine
		// returns": a queue of intentions against a machine nobody has heard
		// from is a second source of truth, and reconciling it is the part that
		// goes wrong. An offline room is a room you cannot act on.
		// OFF THE CONTEXT, NOT OFF THE PATH. By the time this runs the request
		// is the OUTBOUND one: its `room~id` has already been rewritten to the
		// room's own id, so reading the path here finds no room at all. The
		// rewrite puts the name in the context precisely because it is the last
		// place both halves are in scope.
		room, _ := r.Context().Value(roomKey{}).(string)
		if room == "" {
			room, _ = p.roomFor(r)
		}
		if room != "" && !p.hub.Has(room) {
			if k, ok := p.awayRoom(room); ok {
				msg = "the room " + room + " is away: " + k.awayWords() + ". nothing on it can be opened or " +
					"changed, and what is shown of it is what it last said. it works again once that machine " +
					"is back and its room attaches."
			} else {
				msg = "the room " + room + " is not answering, so nothing on it can be " +
					"opened or changed. what is shown of it is what it last said. it will " +
					"work again when that machine is back."
			}
		}
	}
	// A dropped terminal or event stream is noise at this level: the client
	// reconnects by design, and logging every one buries the failures worth
	// reading.
	if !isStream(r) {
		log.Printf("[hub] %s %s: %v", r.Method, text.LogLine(r.URL.Path), err)
	}
	jsonio.Fail(w, code, msg)
}

func isStream(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/event-stream") ||
		strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// ── the inventory ──

// Known is one room as the rooms tab sees it: what the hub has written down
// about it, and whether it is answering right now.
//
// THE TWO HALVES COME FROM DIFFERENT PLACES AND MUST NOT BE CONFUSED. The
// record is durable and is the hub's own truth. `Attached` is a socket in this
// process. A room can be one without the other in both directions: added this
// morning and never dialled in, or dialled in and holding cards while somebody
// marks it for deletion.
type Known struct {
	Name string `json:"name"`
	// SelfName is what the machine calls itself. Observed, shown beside the
	// name, never instead of it.
	SelfName string `json:"self_name,omitempty"`
	// Transport earns a badge and never a column. See docs/hub-room-requirements.
	Transport string `json:"transport"`
	// Via and Fallback are the live half of the transport: what the room is
	// attached over right now, and whether that is its first choice. Empty while
	// it is not attached.
	Via      string `json:"via,omitempty"`
	Fallback bool   `json:"fallback,omitempty"`
	// Starved is attached in name only: no data connection is arriving, so the
	// board cannot reach it. See Attached.Starved.
	Starved bool   `json:"starved,omitempty"`
	State   string `json:"state"`
	// Attached is the live half, from this hub's own connection list rather
	// than from anything written down.
	Attached bool `json:"attached"`
	// Since is when the current connection was made, and is nothing when there
	// is no current connection.
	Since *time.Time `json:"since,omitempty"`
	// FirstSeen being absent is what "never connected" means, and it is the one
	// state that draws nowhere but this tab.
	FirstSeen *time.Time `json:"first_seen,omitempty"`
	LastSeen  *time.Time `json:"last_seen,omitempty"`
	// ClearedAt is when this room last said, while connected, that it holds
	// nothing. It is what a removal rests on, and the board draws it as the
	// difference between a room waiting to be tidied and one that is ready.
	ClearedAt *time.Time `json:"cleared_at,omitempty"`
	// ExpectedOffline is an operator's word that this room is off on purpose. Cleared when it reconnects.
	ExpectedOffline     bool   `json:"expected_offline,omitempty"`
	ExpectedOfflineNote string `json:"expected_offline_note,omitempty"`
	// ExpectedOfflineBy and ExpectedOfflineAt say who marked the room away and when.
	ExpectedOfflineBy string     `json:"expected_offline_by,omitempty"`
	ExpectedOfflineAt *time.Time `json:"expected_offline_at,omitempty"`
	// Draining is an operator's word that this room takes no new cards without approval. The cards on it run on. An
	// attach does not clear it.
	Draining   bool       `json:"draining,omitempty"`
	DrainingBy string     `json:"draining_by,omitempty"`
	DrainingAt *time.Time `json:"draining_at,omitempty"`
	// CardsLeft is the cards a draining room still holds that are not finished, from the cache.
	CardsLeft int    `json:"cards_left,omitempty"`
	Host      string `json:"host,omitempty"`
	Version   string `json:"version,omitempty"`
	// Cards is how many this room was last holding, from the cache. Only worth
	// showing when the room is not attached, and worth saying is a memory.
	Cards int `json:"cards"`
	// Waiting is a join string minted and not yet used.
	Waiting bool `json:"waiting"`
	// RemoteAccess is what an attached room said about its ssh switch. Observed, and the hub cannot change it.
	RemoteAccess *RemoteAccess `json:"remote_access,omitempty"`
	// LoginNeeded is why an attached room says its claude login needs doing. See Attached.LoginNeeded.
	LoginNeeded string `json:"login_needed,omitempty"`
	// DiskLow is the room's disk notice. See Attached.DiskLow.
	DiskLow string `json:"disk_low,omitempty"`
	// HostRunaway is the room's host watch lines. See Attached.HostRunaway.
	HostRunaway string `json:"host_runaway,omitempty"`
	// Paths is each rung as the room last reported it, with the hub's own listeners laid over. See MergePaths.
	Paths []PathState `json:"paths,omitempty"`
	// RestartingAt is when the room said it was winding down to restart, until it is back.
	RestartingAt *time.Time `json:"restarting_at,omitempty"`
}

// Inventory is a hub that knows which rooms exist, not only which are here.
//
// AN INTERFACE FOR THE SAME REASON `OwnRoom` IS ONE. Knowing which rooms exist
// means a database, and this package holds none and must not learn to. Whoever
// builds the hub implements it, and a hub without one answers the inventory
// with what is attached, which is what a hub with no store can honestly say.
// ── what the board may do to a room ──
//
// It may read the list, and it may mark a room for deletion or take that mark
// back off. Marking destroys nothing and is one click to undo, which is the
// whole reason decision 9 made it the reversible step.
//
// IT MAY NOT MINT A JOIN STRING, and that is not an oversight. Atrium has no
// login: it is loopback, and reaching it from elsewhere is an overlay's job.
// A board that could mint one would mean anybody who can open that page can
// enrol a machine that runs agents, and a board served over an overlay is
// exactly the case that matters. So adding a room, replacing its join string
// and forgetting it are things somebody does at a terminal ON the hub, where
// being there is the credential.
//
// That line is where it already was: the join dialog has always said what to
// run rather than minting anything.
type Inventory interface {
	Known() ([]Known, error)
	// MarkRoom puts a room on its way out, or takes the mark back off.
	MarkRoom(name string, marked bool) error
	// ExpectOffline marks a room as offline on purpose, with an optional note, or takes the mark off.
	ExpectOffline(name string, on bool, note string) error
	// DrainRoom puts a room into drain, or takes it out. See Known.Draining.
	DrainRoom(name string, on bool) error
	// ForgetRoom drops a room's durable record, so it disappears from the
	// picker and the rooms tab.
	//
	// FORGET, NOT BAN. It removes what the hub wrote down and nothing else: the
	// machine is untouched, and a room that dials in again is written down afresh
	// and reappears. The caller refuses an attached room before calling this, the
	// same division startsNothing and changeInventory follow, because attachment
	// is a live socket this package cannot see from a durable record.
	ForgetRoom(name string) error
	// Remembered is what a room last said it was holding.
	//
	// ONLY EVER CALLED FOR A ROOM THAT IS NOT ANSWERING. A connected room is
	// asked, every time, and its answer is the answer. This is what the board
	// draws instead of nothing for a machine somebody shut.
	Remembered(name string) ([]CardState, error)
	// Holding names every room that has connected before and has cards
	// remembered for it, whether or not it is here now.
	//
	// ASKED ON EVERY LIST THE BOARD DRAWS, so it has to be one cheap question.
	// It decides whether there is anything to merge at all, which is why it
	// cannot be worked out by reading every room and counting its cards.
	Holding() ([]string, error)
	// HubSkin is the skin the ALL view wears, which is the hub's own and not a
	// room's. Empty means unset, read by the serving side as the default. See
	// `hubSettings` in fanout.go.
	HubSkin() (string, error)
	// SetHubSkin records the skin the ALL view wears, which is how a skin saved
	// while looking at all rooms lands somewhere instead of being refused for
	// want of a room.
	SetHubSkin(name string) error
	// HubCardColors and SetHubCardColors are the board's card colours, the hub's own like the skin.
	HubCardColors() (cardcolors.Colors, error)
	SetHubCardColors(c cardcolors.Colors) error
	// BoardAuto reports the hub-wide auto-approve flag: whether it is on, and
	// when it stops (nil for no deadline). Board policy, held by the hub and
	// enforced hub-side on the permission relay, so it reaches every session the
	// instant a request appears, whatever room registered it. See
	// `autoapprove.go` and `docs/runtime/auto-mode.md`.
	BoardAuto() (on bool, until *time.Time, err error)
	// SetBoardAuto turns the hub-wide flag on (optionally with a deadline) or
	// off, which is how the board's ALL view lands the toggle somewhere instead
	// of being refused for want of a room.
	SetBoardAuto(on bool, until *time.Time) error
}

// SetInventory wires the durable room list up. Optional.
//
// STARTS THE AUTO-APPROVER, because the hub-wide flag it enforces lives in this
// store. A hub with no inventory has no flag to hold and so no approver: the
// permission chain is then whatever each room's own gate does, exactly as
// before. See autoapprove.go.
func (p *Proxy) SetInventory(s Inventory) {
	everyOf(p.hub).setHolding(s)
	// WHEN AN OFFLINE ROOM WAS LAST HEARD, for the sentence a refused ssh stream gets.
	if p.hub.LastSeen == nil {
		p.hub.LastSeen = func(room string) (time.Time, bool) {
			known, err := s.Known()
			if err != nil {
				return time.Time{}, false
			}
			for _, k := range known {
				if strings.EqualFold(k.Name, room) && k.LastSeen != nil {
					return *k.LastSeen, true
				}
			}
			return time.Time{}, false
		}
	}
	p.mu.Lock()
	p.stock = s
	if p.approver == nil {
		p.approver = notify.NewAutoApprover(p.notifyCalls())
	}
	ap := p.approver
	p.mu.Unlock()
	ap.Start()
}

func (p *Proxy) autoApprover() *notify.AutoApprover {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.approver
}

func (p *Proxy) inventory() Inventory {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stock
}

// startsNothing refuses a request that would put new work on a room that is
// marked for deletion.
//
// A SHORT LIST OF PATHS, NOT EVERY WRITE. Marking is not read-only mode: a card
// already on that machine can still be renamed, tagged, answered, paused and
// finished, because the whole point is that work in flight is worked out
// normally. What stops is arriving.
//
// Missing one of these is not a hole anybody can walk through, it is a card
// started on a machine somebody is decommissioning, which they will see on the
// board and can shelve. So this is a list that can grow without being a
// liability, which is why it is a list rather than a rule about methods.
func (p *Proxy) startsNothing(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case "/v1/launch", "/v1/launch/task", "/v1/tasks", "/v1/intake", "/v1/dispatch",
		// A PULL REVIEW IS NEW WORK, so a new one is refused like a launch is: it puts a run, a
		// checkout and forks on the machine somebody is decommissioning. `POST /v1/prs`, the door
		// that makes a row, and a walker LAUNCH, which makes a card. A retry, an abort, a start, a
		// walk mark, and a walker `set` or `clear` belong to a row already on that machine, which is
		// work in flight and is worked out normally, the same as a card's restart or exit.
		// See pulls.go.
		"/v1/prs",
		// Opening a link makes a worktree, a row and a card. See openroute.go.
		"/v1/open", "/v1/tangent":
	default:
		if !walkerLaunch(r) {
			return false
		}
	}
	stock := p.inventory()
	if stock == nil {
		return false
	}
	// WHICHEVER ROOM THIS WOULD LAND ON, however it was chosen. Not only a room
	// named explicitly: a hub with one room attached routes there without
	// anybody saying so, and that is exactly the case where somebody is about
	// to start work on the machine they are decommissioning.
	room, _ := p.roomFor(r)
	if room == "" {
		return false
	}
	known, err := stock.Known()
	if err != nil {
		return false
	}
	for _, k := range known {
		if wire.EqualFold(k.Name, room) && k.Draining && k.State != "marked-for-deletion" {
			if drainApproved(r) || ontoCard(r) {
				return false
			}
			jsonio.Fail(w, http.StatusConflict, "the room "+k.Name+" is draining, so it takes no new cards without "+
				"approval. what is already on it carries on as normal. "+DrainApprovedHeader+": yes approves one")
			return true
		}
		if !wire.EqualFold(k.Name, room) || k.State != "marked-for-deletion" {
			continue
		}
		jsonio.Fail(w, http.StatusConflict, "the room "+k.Name+" is marked for deletion, so it "+
			"starts no new work. what is already running on it carries on as normal. "+
			"take the mark off if you want to use it again")
		return true
	}
	return false
}

// serveInventory answers the rooms tab.
//
// UNSORTED HERE. Live before offline before never connected is the board's
// grouping, and it is drawn there rather than baked in, because the same list
// is also the answer to "what exists" and that question has no groups in it.
func (p *Proxy) serveInventory(w http.ResponseWriter, _ *http.Request) {
	// Built by `inventoryView`, the same function the `rooms` event uses. A hub
	// with nothing written down says so (`durable` false) rather than pretending
	// its connection list is an inventory. The board draws the difference.
	rooms, durable, err := p.inventoryView()
	if err != nil {
		jsonio.Fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"durable": durable, "rooms": rooms})
}

// inventoryPost opens a POST route that edits the room record. It answers the refusal itself, and reports whether
// the handler goes on with the store and the decoded body.
func (p *Proxy) inventoryPost(w http.ResponseWriter, r *http.Request, nothingTo string, body any) (Inventory, bool) {
	stock := p.inventory()
	if stock == nil {
		jsonio.Fail(w, http.StatusNotImplemented, "this hub keeps no record of its rooms, so there is nothing to "+nothingTo)
		return nil, false
	}
	if r.Method != http.MethodPost {
		jsonio.Fail(w, http.StatusMethodNotAllowed, "that has to be a POST")
		return nil, false
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(body); err != nil {
		jsonio.Fail(w, http.StatusBadRequest, "could not read that: "+err.Error())
		return nil, false
	}
	return stock, true
}

// changeInventory marks a room for deletion, or takes the mark back off. A room that is not there is a 409, so the
// board shows the sentence.
func (p *Proxy) changeInventory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		Marked bool   `json:"marked"`
	}
	stock, ok := p.inventoryPost(w, r, "mark", &body)
	if !ok {
		return
	}
	if err := stock.MarkRoom(body.Name, body.Marked); err != nil {
		jsonio.Fail(w, http.StatusConflict, err.Error())
		return
	}
	p.feeds.roomsChanged()
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// expectOffline marks a room as offline on purpose, or takes the mark off.
func (p *Proxy) expectOffline(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		On   bool   `json:"on"`
		Note string `json:"note"`
	}
	stock, ok := p.inventoryPost(w, r, "mark", &body)
	if !ok {
		return
	}
	if err := stock.ExpectOffline(body.Name, body.On, body.Note); err != nil {
		jsonio.Fail(w, http.StatusConflict, err.Error())
		return
	}
	p.feeds.roomsChanged()
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// drainRoom puts a room into drain, or takes it out.
func (p *Proxy) drainRoom(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		On   bool   `json:"on"`
	}
	stock, ok := p.inventoryPost(w, r, "drain", &body)
	if !ok {
		return
	}
	if err := stock.DrainRoom(body.Name, body.On); err != nil {
		jsonio.Fail(w, http.StatusConflict, err.Error())
		return
	}
	p.feeds.roomsChanged()
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// forgetInventory drops a room's durable record so it leaves the picker. An attached room is refused, because the
// hub sees the live socket and the store cannot, and the record would come back on its next beat.
func (p *Proxy) forgetInventory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	stock, ok := p.inventoryPost(w, r, "forget", &body)
	if !ok {
		return
	}
	if p.hub.Has(body.Name) {
		jsonio.Fail(w, http.StatusConflict, "the room "+body.Name+" is attached right now, so it "+
			"is not stale. detach it first (stop atrium on that machine), then forget it")
		return
	}
	if err := stock.ForgetRoom(body.Name); err != nil {
		jsonio.Fail(w, http.StatusConflict, err.Error())
		return
	}
	everyOf(p.hub).drop(body.Name)
	p.feeds.roomsChanged()
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// SetStop lets a loopback `POST /v1/shutdown` end this hub. The rooms behind it are never stopped through it.
func (p *Proxy) SetStop(stop func()) { p.stopHub = stop }

// SetControl mounts the hub-side control MCP server at /_hub/mcp. boardAddr is this hub's own board listen address,
// which the control tools reach over loopback. A hub that never calls it answers /_hub/mcp with 404.
func (p *Proxy) SetControl(boardAddr string) {
	c := newControl(loopbackBase(boardAddr), p.hub, p.RecordAudit)
	// Read at each launch rather than copied, so a PUT to /_hub/launch-caps
	// takes effect on the next launch, and SetLaunchCaps may come later.
	c.away = p.awayWords
	c.drained = p.drainWords
	c.capFor = func(room string) int { return p.launchCaps().For(room) }
	c.spread, c.leaving = p.spreadLight, p.leavingOut
	// Read at each launch too, so SetDeps may come later. See deps.go.
	c.gate = p.launchGate
	// The same store the launch caps are kept in. See deploy_mcp.go.
	c.settings = func() HubSettings {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.capStore
	}
	c.docs = p.docStore
	if dir := p.resourcesStateDir(); dir != "" {
		c.calls = calllog.New(dir, "hub-calls.log", 0)
	}
	c.rooms = p.roomsForResources
	c.growler = p.growler
	p.control = c.handler()
	p.mu.Lock()
	p.ctl = c
	p.mu.Unlock()
	// THE SAME TOOLS CARRY A MESSAGE BETWEEN ROOMS, through the same loopback
	// board, so a relayed message is resolved and delivered exactly the way a
	// hub-side atrium_say is. See control_relay.go.
	if p.hub != nil {
		p.hub.Relay = c.Relay
	}
}

// serveControl answers the hub-side control MCP server.
//
// LOOPBACK ONLY, for the same reason `/v1/shutdown` is refused through a hub.
// These tools restart daemons and drive other sessions, and the room is not the
// place to guard them: over a link the room sees a connection that terminates in
// its own process, so a loopback check there would pass for anybody who could
// reach the hub. The gate belongs here, on the browser-facing listener, and it
// is the CALLER's own address that has to be loopback. The overlay is not an
// auth layer: once something else can reach the hub, loopback on the far side
// stops meaning "this machine".
func (p *Proxy) serveControl(w http.ResponseWriter, r *http.Request) {
	if p.control == nil {
		http.NotFound(w, r)
		return
	}
	if !edge.LocalOperator(r) {
		jsonio.Fail(w, http.StatusForbidden, "the control server is reachable only from the machine the "+
			"hub runs on. it is not exposed over an overlay"+edge.ProxyNote(r))
		return
	}
	p.control.ServeHTTP(w, r)
}

// serveNudge is a CLI in another process saying it just wrote the hub's store.
//
// `atrium rooms token`, `rm --force` and the rest open the database file
// themselves, so this process cannot know they ran. It takes NO ARGUMENTS and
// trusts nothing in the request: the hub re-reads its own store and decides
// whether a board has anything new. That is what makes it safe to leave open to
// anything on this machine, and it is loopback only anyway, like the control
// server. A hub that is down never hears it, which costs nothing: a board
// reconnecting fetches the lists.
func (p *Proxy) serveNudge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonio.Fail(w, http.StatusMethodNotAllowed, "that has to be a POST")
		return
	}
	if !edge.LocalOperator(r) {
		jsonio.Fail(w, http.StatusForbidden, "only the machine the hub runs on can tell it its store changed"+edge.ProxyNote(r))
		return
	}
	p.feeds.roomsChanged()
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// serveHubAPI answers the few things only the hub knows.
func (p *Proxy) serveHubAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	sub := strings.TrimPrefix(r.URL.Path, "/_hub/")
	if sub == "restart" || strings.HasPrefix(sub, "restart/") {
		p.serveRestart(w, r, strings.TrimPrefix(strings.TrimPrefix(sub, "restart"), "/"))
		return
	}
	if strings.HasPrefix(sub, "ssh/") {
		p.serveSSH(w, r, strings.TrimPrefix(sub, "ssh/"))
		return
	}
	if sub == "files" || strings.HasPrefix(sub, "files/") {
		p.hubRoutes().Files(w, r, sub)
		return
	}
	if sub == "docs" || strings.HasPrefix(sub, "docs/") {
		p.hubRoutes().Docs(w, r, sub)
		return
	}
	if sub == "push" || strings.HasPrefix(sub, "push/") {
		p.hubRoutes().Push(w, r, strings.Trim(strings.TrimPrefix(sub, "push"), "/"))
		return
	}
	if strings.HasPrefix(sub, "growls/") {
		p.hubRoutes().Growls(w, r, sub)
		return
	}
	if sub == "ci-hook" || sub == "ci-hook/routes" {
		p.hubRoutes().CIHook(w, r, sub)
		return
	}
	if sub == "previews" || strings.HasPrefix(sub, "previews/") {
		p.servePreviews(w, r, strings.Trim(strings.TrimPrefix(sub, "previews"), "/"))
		return
	}
	if sub == "remind" {
		p.serveRemind(w, r)
		return
	}
	if sub == "cruft" {
		p.serveCruft(w, r)
		return
	}
	if sub == "events" || sub == "events/subs" {
		p.serveHubEvents(w, r, sub)
		return
	}
	if sub == "forge" || strings.HasPrefix(sub, "forge/") {
		p.hubRoutes().ForgeAdmin(w, r, strings.Trim(strings.TrimPrefix(sub, "forge"), "/"))
		return
	}
	if sub == "pr-claims" || strings.HasPrefix(sub, "pr-claims/") {
		p.hubRoutes().PRClaims(w, r, sub)
		return
	}
	if sub == "change-requests" || strings.HasPrefix(sub, "change-requests/") {
		p.serveChangeRequests(w, r, sub)
		return
	}
	if sub == "backlog" || strings.HasPrefix(sub, "backlog/") || sub == "reports" || strings.HasPrefix(sub, "reports/") {
		p.hubRoutes().Backlog(w, r, sub)
		return
	}
	if sub == "journal" {
		p.serveJournal(w, r)
		return
	}
	if sub == "doc-debt" {
		p.serveDocDebt(w, r)
		return
	}
	if sub == "items" || strings.HasPrefix(sub, "items/") {
		p.hubRoutes().Items(w, r, sub)
		return
	}
	if sub == "room-events" {
		p.serveRoomEvents(w, r)
		return
	}
	if sub == "shepherds" || strings.HasPrefix(sub, "shepherds/") {
		p.serveShepherds(w, r, sub)
		return
	}
	if sub == "profile" {
		p.serveProfile(w, r)
		return
	}
	if sub == "work" || strings.HasPrefix(sub, "work/") {
		p.hubRoutes().Work(w, r, sub)
		return
	}
	if sub == "prices" {
		p.servePrices(w, r)
		return
	}
	if sub == "flow" || strings.HasPrefix(sub, "flow/") {
		p.hubRoutes().Flow(w, r, sub)
		return
	}
	if sub == "merge" || strings.HasPrefix(sub, "merge/") {
		p.hubRoutes().Merge(w, r, sub)
		return
	}
	if strings.HasPrefix(sub, "rooms/") {
		p.hubRoutes().RoomSpecBoard(w, r, sub)
		return
	}
	if sub == "sshkeys" {
		p.hubRoutes().SSHKeysBoard(w, r)
		return
	}
	if sub == "agent-pack" || sub == "agent-pack/apply" {
		p.serveAgentPackBoard(w, r)
		return
	}
	if sub == "firstrun" || strings.HasPrefix(sub, "firstrun/") {
		p.serveFirstRun(w, r, sub)
		return
	}
	switch sub {
	case "git/pushed":
		p.servePushed(w, r)
	case "rooms":
		// ATTACHED ONLY, and every other pane on the board depends on that.
		// The room picker, the grouping, the counter and the question about
		// where a write lands all mean "which rooms can answer right now", and
		// a list that included a laptop somebody shut last week would put it in
		// the picker, in the groups, and in the count of things wanting
		// attention. The inventory is a different question and has its own
		// endpoint.
		_ = json.NewEncoder(w).Encode(map[string]any{"rooms": p.attachedView()})
	case "capabilities":
		p.serveCapabilities(w, r)
	case "resources":
		p.serveResources(w, r)
	case "capability-list":
		p.serveCapabilityList(w, r)
	case "setup-check":
		p.serveSetupCheck(w, r)
	case "nudge":
		p.serveNudge(w, r)
	case "everywhere":
		p.serveEverywhere(w, r)
	case "release":
		p.serveRelease(w, r)
	case "inventory":
		p.serveInventory(w, r)
	case "inventory/mark":
		p.changeInventory(w, r)
	case "inventory/expect-offline":
		p.expectOffline(w, r)
	case "inventory/drain":
		p.drainRoom(w, r)
	case "inventory/forget":
		p.forgetInventory(w, r)
	case "notify", "notify/test":
		p.hubRoutes().Notify(w, r, sub)
	case "git/sync", "git/collect", "git/status", "git/init", "git/repos", "git/branches", "git/settings", "git/operator-push", "git/release", "git/url", "git/walk", "git/delete":
		p.hubRoutes().Git(w, r, sub)
	case "launch-caps":
		p.hubRoutes().LaunchCaps(w, r)
	case "hosts":
		p.hubRoutes().Hosts(w, r)
	case "transports":
		p.hubRoutes().Transports(w, r)
	case "deploy-owner":
		p.hubRoutes().DeployOwner(w, r)
	case "deploy-ready", "deploy-ready/deploy":
		p.hubRoutes().DeployReady(w, r, sub)
	case "deploy-queue":
		p.hubRoutes().DeployQueue(w, r)
	case "new-contexts":
		p.deployService().ServeNewContexts(w, r)
	case "deps", "deps/clear", "deps/rename", "deps/ready":
		p.hubRoutes().Deps(w, r, sub)
	case "presence":
		p.servePresence(w, r)
	case "growls":
		p.hubRoutes().Growls(w, r, sub)
	case "growl-ladder":
		p.hubRoutes().GrowlLadder(w, r)
	case "audit":
		// THE OPERATIONAL FEED, newest first, filterable. Read-only: the board
		// shows what happened and never writes here. See audit.go.
		p.serveAudit(w, r)
	case "views":
		// THE BOARD VIEWS, one per worker worktree. Read-only. See views.go.
		p.serveViews(w, r)
	case "health":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "rooms": len(p.hub.Rooms()),
			"only": p.hub.Only(), "build": p.buildFor(r.Context()),
		})
	default:
		http.NotFound(w, r)
	}
}

// drainWords is the sentence for a launch on a draining room, and whether the room is draining.
func (p *Proxy) drainWords(name string) (string, bool) {
	stock := p.inventory()
	if stock == nil {
		return "", false
	}
	known, err := stock.Known()
	if err != nil {
		return "", false
	}
	for _, k := range known {
		if wire.EqualFold(k.Name, name) && k.Draining {
			return "the room " + k.Name + " is draining, so it takes no new cards without the human's approval. " +
				"what is already on it carries on as normal", true
		}
	}
	return "", false
}

// awayRoom is the known room of that name when it is marked away.
func (p *Proxy) awayRoom(name string) (Known, bool) {
	stock := p.inventory()
	if stock == nil {
		return Known{}, false
	}
	known, err := stock.Known()
	if err != nil {
		return Known{}, false
	}
	for _, k := range known {
		if wire.EqualFold(k.Name, name) && k.ExpectedOffline {
			return k, true
		}
	}
	return Known{}, false
}

// awayWords is who marked a room away, when, and why.
func (k Known) awayWords() string {
	s := "marked away"
	if k.ExpectedOfflineBy != "" {
		s += " by " + k.ExpectedOfflineBy
	}
	if k.ExpectedOfflineAt != nil {
		s += " at " + k.ExpectedOfflineAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	if k.ExpectedOfflineNote != "" {
		s += " (" + k.ExpectedOfflineNote + ")"
	}
	return s
}

// awayWords lists the rooms marked away and not attached, other than `besides`, for a launcher to pick another.
func (p *Proxy) awayWords(besides string) string {
	stock := p.inventory()
	if stock == nil {
		return ""
	}
	known, err := stock.Known()
	if err != nil {
		return ""
	}
	var out []string
	for _, k := range known {
		if k.ExpectedOffline && !k.Attached && !wire.EqualFold(k.Name, besides) {
			out = append(out, k.Name+" "+k.awayWords())
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "away: " + strings.Join(out, "; ")
}
