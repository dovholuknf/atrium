package conn

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/forge"
	"github.com/dovholuknf/atrium/internal/link/wire"

	"github.com/dovholuknf/atrium/internal/gitsync"
)

// The git kind: a room fetching a repository from its hub. See docs/fabric/git-sync-design.md.
//
// ── dialled by the room, like everything else ───────────
//
// The room dials, says hello with kind `git` and the control connection's session, and
// after the welcome the connection is plain HTTP/1.1 with the hub answering. A room's
// forwarder (internal/gitsync) dials one of these per TCP connection git opens to it, so
// no link connection outlives the git command that wanted it.
//
// ── and nothing is guessed ──────────────────────────────
//
// A hub says it serves git in its welcome and a room says it can take a sync in its hello.
// A room never dials this kind at a hub that did not say so, and a hub never asks a room
// that did not. Nothing is probed by being refused, and nothing is stored to remember it.

// gitKind is the connection kind. A hub that predates it refuses with the sentence in
// hearHello, and a room never gets that far because that hub did not say Git.
const gitKind = wire.GitKind

// ErrNoGit is a room that has no way to fetch from this hub right now.
var ErrNoGit = errors.New("this hub predates git sync (it did not say it serves git), or this room is not attached to it")

// ErrHubNoGit is ErrNoGit under the name the room side reads it by.
var ErrHubNoGit = ErrNoGit

// gitIdle bounds how long a git connection may sit between requests, and gitHeaderWait how
// long the hub waits for the first bytes of one. Neither may be unbounded: a link
// connection held open forever is a slot held forever.
const (
	gitIdle       = 30 * time.Second
	gitHeaderWait = 30 * time.Second
)

// ── the room's side ─────────────────────────────────────

// DialGit opens one `git` connection to the hub. What comes back is an ordinary HTTP/1.1
// socket, so it is the shape http.Transport's DialContext wants. The caller owns it.
//
// It answers ErrNoGit, without dialling, when the hub did not say Git in its welcome.
func (r *Room) DialGit(ctx context.Context) (net.Conn, error) {
	r.mu.Lock()
	up, session, ok := r.up, r.session, r.hubGit
	r.mu.Unlock()
	if !up || !ok {
		return nil, ErrNoGit
	}
	dialCtx, cancel := context.WithTimeout(ctx, r.T.DialWait)
	conn, err := r.Dial.Dial(dialCtx)
	cancel()
	if err != nil {
		// A warm pool keeps a room's data link looking healthy while every new dial fails, so a push's dial counts too.
		r.dataFailed(err)
		return nil, fmt.Errorf("the hub is not answering: %w", err)
	}
	br := bufio.NewReader(conn)
	w, err := sayHello(conn, br, hello{Kind: gitKind, Room: r.Name, Session: session})
	if err != nil {
		_ = conn.Close()
		if !w.OK && w.Error != "" {
			return nil, fmt.Errorf("the hub refused a git connection: %s", w.Error)
		}
		r.dataFailed(err)
		return nil, fmt.Errorf("the hub is not answering: %w", err)
	}
	r.dataWorked()
	return movingConn{&buffered{Conn: conn, br: br}, r, new(int64)}, nil
}

// gitBusyFor is how recently a git connection must have carried bytes for the link to count as alive.
const gitBusyFor = 15 * time.Second

// gitBusy says a git connection carried bytes within gitBusyFor. A push that fills an overlay's channel makes new
// dials time out behind it, and dropping the link for those failures killed the push itself: every push from sgg over
// ziti past about 20 MB died that way. Bytes moving is proof the link is up, so the redial waits until they stop.
func (r *Room) gitBusy() bool {
	t := r.gitMoved.Load()
	return t != 0 && time.Since(time.Unix(0, t)) < gitBusyFor
}

// movingConn is a git connection that stamps its room each time it carries bytes.
type movingConn struct {
	*buffered
	r *Room
	// sent counts what this connection wrote, so a push and not a fetch request starts a spare. Written by one goroutine.
	sent *int64
}

func (c movingConn) Read(p []byte) (int, error) {
	n, err := c.buffered.Read(p)
	c.moved(n)
	return n, err
}

func (c movingConn) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > gitWriteChunk {
			chunk = chunk[:gitWriteChunk]
		}
		c.r.pace.starts()
		c.r.yieldToControl()
		c.r.paceWrite(len(chunk))
		n, err := c.buffered.Write(chunk)
		c.r.pace.wrote(time.Now())
		c.moved(n)
		total += n
		if err != nil {
			return total, err
		}
		p = p[len(chunk):]
	}
	if *c.sent += int64(total); *c.sent >= spareFrom {
		c.r.keepSpare()
	}
	return total, nil
}

// A push that fills the overlay's channel starves every other dial to the hub (link calls, says, hooks) behind it.
// Control dials say when they are waiting, and git writes hold back between chunks until none is, so a fast link
// loses nothing and a saturated one lets the dial through. A chunk waits at most gitYieldMax, so a push still ends.
const (
	gitWriteChunk = 32 << 10
	gitYieldPoll  = 5 * time.Millisecond
	gitYieldMax   = 5 * time.Second
)

// controlDialing marks a non-git dial to the hub as waiting. The caller runs the returned func when the dial returns.
func (r *Room) controlDialing() func() {
	r.ctlDialing.Add(1)
	return func() { r.ctlDialing.Add(-1) }
}

func (r *Room) yieldToControl() {
	if r.pace.paced() {
		return
	}
	sleep := r.yieldSleep
	if sleep == nil {
		sleep = time.Sleep
	}
	for waited := time.Duration(0); r.ctlDialing.Load() > 0 && waited < gitYieldMax; waited += gitYieldPoll {
		sleep(gitYieldPoll)
	}
}

func (c movingConn) moved(n int) {
	if n > 0 {
		c.r.gitMoved.Store(time.Now().UnixNano())
	}
}

// GitTransport is an http.RoundTripper whose every connection is a DialGit. For the
// forwarder a room's git command talks to.
func (r *Room) GitTransport() http.RoundTripper {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return r.DialGit(ctx)
		},
		MaxIdleConns:          4,
		IdleConnTimeout:       gitIdle / 2,
		ResponseHeaderTimeout: 0,
		ForceAttemptHTTP2:     false,
	}
}

// HubServesGit says whether the hub this room is attached to said it serves git.
func (r *Room) HubServesGit() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.up && r.hubGit
}

// ── the hub's side ──────────────────────────────────────

// serveGit answers HTTP on one connection a room dialled, with the hub's Git handler.
func (h *Hub) serveGit(name, session string, conn net.Conn, br *bufio.Reader) {
	if h.Git == nil {
		_ = writeJSON(conn, welcome{OK: false, Error: "this hub serves no repositories"})
		return
	}
	// THE SESSION MUST BE THE ROOM'S CURRENT ONE, as a data connection's must. A git connection
	// carrying a stale session is from a link that has since gone, and a certificate that is not
	// attached right now could be anything.
	h.mu.Lock()
	a := h.rooms[wire.KeyOf(name)]
	h.mu.Unlock()
	if a == nil || session == "" || session != a.session {
		_ = writeJSON(conn, welcome{OK: false, Error: "that session is not current. reconnect"})
		return
	}
	if err := writeJSON(conn, welcome{OK: true}); err != nil {
		return
	}
	one := newOneConn(&buffered{Conn: conn, br: br})
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// THE HUB'S OWN STORE is served to a room as that room, named by the certificate the hello was
			// checked against. The card headers the room's forwarder adds are read there, and only there.
			if strings.HasPrefix(r.URL.Path, PRClaimPrefix) {
				if h.PRClaim == nil {
					http.NotFound(w, r)
					return
				}
				r.Header.Set(PRClaimRoomHeader, name)
				h.PRClaim.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(r.URL.Path, ForgePrefix) {
				if h.Forge == nil {
					http.NotFound(w, r)
					return
				}
				r.Header.Set(ForgeRoomHeader, name)
				h.Forge.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == gitsync.LinkLookupPath && h.GitLookup != nil {
				serveLinkLookup(w, r, h.GitLookup)
				return
			}
			if h.GitStore != nil && strings.HasPrefix(r.URL.Path, gitsync.StorePrefix) {
				ctx := gitsync.WithCaller(r.Context(), gitsync.Caller{Kind: gitsync.CallerRoom, Room: name})
				h.GitStore.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			h.Git.ServeHTTP(w, r)
		}),
		// BOTH BOUNDED, so a git client that opened a connection and went quiet does not
		// hold a link connection for ever.
		ReadHeaderTimeout: gitHeaderWait,
		IdleTimeout:       gitIdle,
		ConnState: func(_ net.Conn, s http.ConnState) {
			if s == http.StateClosed || s == http.StateHijacked {
				one.finish()
			}
		},
		ErrorLog: log.New(discard{}, "", 0),
	}
	_ = srv.Serve(one)
}

// serveLinkLookup is atrium_git_url for a room's card, asked over the link: the same Lookup /_hub/git/url gives, with
// its URLs on gitsync.LinkBase for the room to put on its forwarder (URLAnswer.ForCard).
func serveLinkLookup(w http.ResponseWriter, r *http.Request, lookup func(context.Context, gitsync.URLQuery) gitsync.URLAnswer) {
	if r.Method != http.MethodGet {
		http.Error(w, "that has to be a GET", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("repo")) == "" && strings.TrimSpace(q.Get("commit")) == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "say which repository"})
		return
	}
	ans := lookup(r.Context(), gitsync.URLQuery{Repo: q.Get("repo"), Branch: q.Get("branch"), Room: q.Get("room"),
		Commit: q.Get("commit"), Base: gitsync.LinkBase})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ans)
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// oneConn is a listener that hands out one connection and then waits to be told it is
// done, so http.Server.Serve returns when that connection closes.
type oneConn struct {
	c    net.Conn
	once sync.Once
	done chan struct{}
	gave bool
	mu   sync.Mutex
}

func newOneConn(c net.Conn) *oneConn { return &oneConn{c: c, done: make(chan struct{})} }

func (o *oneConn) Accept() (net.Conn, error) {
	o.mu.Lock()
	first := !o.gave
	o.gave = true
	o.mu.Unlock()
	if first {
		return o.c, nil
	}
	<-o.done
	return nil, net.ErrClosed
}

func (o *oneConn) finish()        { o.once.Do(func() { close(o.done) }) }
func (o *oneConn) Close() error   { o.finish(); return nil }
func (o *oneConn) Addr() net.Addr { return hubAddr("atrium-link-git") }

// Transport is an http.RoundTripper to an attached room's handler, over the data pool the
// room dialled. For the hub's own git commands, which fetch from a room.
func (h *Hub) Transport(room string) http.RoundTripper {
	return &http.Transport{
		DialContext:       h.dialer(room),
		MaxIdleConns:      4,
		IdleConnTimeout:   gitIdle,
		ForceAttemptHTTP2: false,
	}
}

// RoomSaysGit reports whether an attached room said, in its hello, that it takes git
// syncs. A room that did not is never asked.
func (h *Hub) RoomSaysGit(room string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	a := h.rooms[wire.KeyOf(room)]
	return a != nil && a.git
}

// Forge asks the hub a forge question over the git kind: in is posted to path and the answer decoded into out. A
// refusal comes back as a *forge.HubError with the hub's sentence. A hub that cannot be asked is an error that says
// so, and the room never falls back to a forge of its own.
func (r *Room) Forge(ctx context.Context, path string, in, out any) error {
	if !r.HubServesGit() {
		return errors.New("the hub cannot be asked about the forge right now: this room is not attached, or its hub " +
			"serves no git. a room reads pull requests and issues only through its hub")
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.claimRT == nil {
		r.claimRT = r.GitTransport()
	}
	rt := r.claimRT
	r.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://hub"+path, strings.NewReader(string(raw)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := rt.RoundTrip(req)
	if err != nil {
		return fmt.Errorf("the hub could not be asked about the forge: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var he forge.HubError
		if json.Unmarshal(body, &he) == nil && he.Message != "" {
			return &he
		}
		if res.StatusCode == http.StatusNotFound {
			return errors.New("the hub does not run a forge for its rooms. it is older than this room, or has no " +
				"store: update the hub")
		}
		return fmt.Errorf("the hub answered %d to a forge question", res.StatusCode)
	}
	return json.Unmarshal(body, out)
}

// ClaimPR asks the hub to claim a PR key over the git kind. An error is a hub that could not be asked, which the
// caller records as `claim: pending`.
func (r *Room) ClaimPR(ctx context.Context, ask any) (PRClaimAnswer, error) {
	var ans PRClaimAnswer
	if !r.HubServesGit() {
		return ans, ErrNoGit
	}
	raw, err := json.Marshal(ask)
	if err != nil {
		return ans, err
	}
	r.mu.Lock()
	if r.claimRT == nil {
		r.claimRT = r.GitTransport()
	}
	rt := r.claimRT
	r.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://hub"+PRClaimPrefix, bytes.NewReader(raw))
	if err != nil {
		return ans, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := rt.RoundTrip(req)
	if err != nil {
		return ans, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		return ans, wire.ErrStatus(res.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&ans)
	return ans, err
}

// PRClaimAnswer is the hub's answer to a claim. Forward is the owner's own answer to the paste, when the hub handed
// the paste to it.
type PRClaimAnswer struct {
	Key           string          `json:"key"`
	Owner         string          `json:"owner"`
	Made          bool            `json:"made"`
	Forwarded     bool            `json:"forwarded,omitempty"`
	ForwardStatus int             `json:"forward_status,omitempty"`
	Forward       json.RawMessage `json:"forward,omitempty"`
	// Live is the card the owner has live for the key, the id on the owner's room, when a Take found one. The claim did
	// not move, and nothing is to be launched.
	Live string `json:"live,omitempty"`
	// Holder is the owner's live card for the key when the owner is another room and nothing moved, so a refusal can
	// say where to go. Live is the Take's answer, which launches nothing. Holder only decorates a refusal.
	Holder string `json:"holder,omitempty"`
}

// ForgePrefix is where a room's forge questions are served on the git kind. ForgeRoomHeader carries the room the
// hello named.
const (
	ForgePrefix     = "/_forge/"
	ForgeRoomHeader = "X-Atrium-Forge-Room"
)

// PRClaimPrefix is where a room's claim is served on the git kind. PRClaimRoomHeader carries the room the hello named.
const (
	PRClaimPrefix     = "/_claim/pr"
	PRClaimRoomHeader = "X-Atrium-Claim-Room"
)

// GitRooms adapts this hub to what internal/gitsync needs of the link.
func (h *Hub) GitRooms() gitsync.Rooms { return hubGitRooms{h} }

type hubGitRooms struct{ h *Hub }

func (g hubGitRooms) Attached() []gitsync.RoomInfo {
	var out []gitsync.RoomInfo
	for _, a := range g.h.Rooms() {
		out = append(out, gitsync.RoomInfo{Name: a.Name, Host: a.Host, Git: a.Git})
	}
	return out
}

func (g hubGitRooms) Transport(room string) http.RoundTripper { return g.h.Transport(room) }
