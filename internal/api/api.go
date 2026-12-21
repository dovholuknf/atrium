// Package api is atrium's human-facing surface: the JSON endpoints and SSE
// stream that the TUI, the SPA, and any future app all consume.
//
// This listener is separate from the agent-facing one. When the store halts,
// the agent listener closes so runners park on connection-refused and stop
// burning tokens, while this one stays up to explain what broke.
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"io"
	"log"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/claudeconf"
	"github.com/dovholuknf/atrium/internal/base/forge"
	"github.com/dovholuknf/atrium/internal/base/mcprule"
	"github.com/dovholuknf/atrium/internal/base/rules"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/store"
)

// Server serves the human-facing API.
type Server struct {
	// hk is the seams a test sets on one server. See serverhooks.go.
	hk serverHooks
	st *store.Store
	// fileWatches are the fsnotify watchers of the live previews now open.
	fileWatches fileWatches
	bus         *bus
	// pend coalesces PublishTask per card.
	pend taskPending
	// sweep holds the last sweep of the inventory. See sweep.go.
	sweep sweepState
	// Room is the name this daemon is known by on a hub, or empty. It only
	// words a not-found. See NotOnRoom.
	Room string
	// Preflight answers what this room process can see and run, by fixed key.
	// Human listener only. See internal/daemon/preflight.go for why a body may
	// never name a command.
	Preflight http.HandlerFunc
	// ForgeAccess lists the forge alerts open now, on a room with no hub. See internal/daemon/forgeaccess.go.
	ForgeAccess func() any
	// Decide resolves a permission. This must go through the daemon rather
	// than straight to the store, because the agent is blocked on an in-memory
	// reply channel that only the daemon can signal. Writing the decision without
	// signalling would leave the runner hanging forever.
	Decide func(permID, decision, reason, command string) (*store.Permission, error)
	// DecideBy is Decide with the decider named: "" is the operator by hand, and
	// the only other value a caller may send is "global-auto", the hub's switch
	// (r-020). Owned by the daemon.
	DecideBy func(permID, decision, reason, command, by string) (*store.Permission, error)
	// Launch starts a runner. The daemon owns process spawning, so the API
	// hands the request body straight through rather than reaching for it.
	Launch func(body []byte) (*store.Task, error)
	// TaskLaunch starts a task of an item: the daemon makes the folder and writes the brief.
	TaskLaunch func(body []byte) (*store.Task, error)
	// Kill stops the runner behind a card.
	Kill func(taskID string) error
	// EndThrowaway deletes a throwaway card with its folder, as its runner's exit does.
	EndThrowaway func(taskID string)
	// Closed is told when a close has moved a card to done, so what it still had held for others is released.
	Closed func(t *store.Task)
	// CloseHome removes the card's home folder when it holds no file, and answers why it kept one, "" otherwise.
	CloseHome func(taskID string) string
	// RunAction says a stored action's prompt to a card, and optionally asks
	// the runner to leave afterwards. Owned by the daemon, which owns the
	// terminals and the message queue.
	RunAction http.HandlerFunc
	// RunSource runs one intake source now rather than on its interval, and
	// reports how many new items it produced. Owned by the daemon, which owns
	// process spawning.
	//
	// The error it returns is the source's, not the request's: a source that
	// failed to start is a 200 saying so, because the request worked and the
	// answer is the failure.
	RunSource func(id string) (int, error)
	// Recognise turns a pasted URL into the fields of a launch dialog. Owned by
	// the daemon, which owns process spawning: a recogniser's optional fetch is
	// an operator-written command, and looking at the directory the templates
	// named needs the daemon's filesystem rather than the browser's.
	Recognise func(url string) (*rules.Resolved, error)
	// PRForge picks the forge for a host, for making a worktree of a pull request. Owned by the daemon.
	PRForge func(host string) (forge.Forge, error)
	// advisoryForkURL is where the fork of org/repo for an advisory is, and advisoryForkProtocol the one protocol its
	// fetch may use. A test points them at a local repo.
	advisoryForkURL      func(host, org, repo, ghsa string) string
	advisoryForkProtocol string
	// SCMClone is the scm clone path, for a PR on a repo with no checkout.
	SCMClone func(ctx context.Context, url string) (gitsync.SCMResult, error)
	// SCMHas is whether the scm folder already holds a clone of the repo at a url. Nil reads as no. It lets a PR
	// worktree find the clone while the forge is read. See prWorktree.
	SCMHas func(url string) bool
	// ScopeHub points a new worktree's remote.hub.url at this room's own forwarder. Nil does nothing. Every path
	// that runs `git worktree add` calls it, so the gate never sees a worktree aimed at another room's forwarder.
	ScopeHub func(dir string)
	// ForgeFailed is told of a forge error so the daemon can raise the board alert, and ForgeWorked of a forge that
	// answered so it can clear it. Both are nil-safe seams the daemon fills.
	ForgeFailed func(kind string, err error) bool
	ForgeWorked func(kind, host string)
	// HubSource is a loopback to one repository of the hub's store, for a room with a hub, which reads a PR head
	// from there and never from the forge. An error is a room with no hub, or a hub that cannot be reached.
	HubSource func(ctx context.Context, name string) (url string, done func(), err error)
	// Stash pushes a worktree's work to the hub as stash/<card short id>/<branch>, dirty files in one WIP commit on
	// top, and answers the hub branch and repository. A close calls it for a worktree it was told to stash. Nil is
	// a room that cannot stash. See close.go.
	Stash func(ctx context.Context, card, dir, branch string) (hubBranch, hubRepo string, err error)
	// HubDelete deletes a claude/* branch the card pushed from the hub, by a push the hub takes only for a branch that
	// card pushed. A close calls it for each hub-branch row. Nil is a room with no hub remote. See closehub.go.
	HubDelete func(ctx context.Context, card, dir, hubRepo, branch string) error
	// HubRefresh fetches the hub's claude/main and a hub branch into the clone's remote-tracking refs, so a close judges
	// a branch against the hub as it is now. Best effort: nil, or an error, leaves the refs as last fetched.
	HubRefresh func(ctx context.Context, card, dir, hubRepo, branch string) error
	// measureWait and refreshWait bound a close preview's size walk and hub refresh. Zero is the default, a test sets less.
	measureWait, refreshWait time.Duration
	// walkWait bounds one card diff. Zero is walkDiffWait, a test sets less.
	walkWait time.Duration
	// walkSlowSaid holds the card and folder whose diff ran out of time, so the room log says it once.
	walkSlowSaid sync.Map
	// StashRetentionDays is how long the hub keeps a stash before it removes it, for the expiry date a close names. Nil
	// is 30, the hub's default. The room does not hear the hub's setting, so a hub set to another number removes it
	// on its own date and this one is what the close could say. 0 is never.
	StashRetentionDays func() int
	// PRFetch fetches a PR head into a ref of the checkout. Nil runs git over https. A seam for tests.
	PRFetch func(ctx context.Context, dir string, spec forge.FetchSpec, dst string) error
	// PRRunner runs pull request reviews. Nil means the stub that fails every run
	// as `runner not built`. See prs.go.
	PRRunner PRRunner
	// ClaimPR asks the hub to claim a PR key before this room makes a row. Nil is a room with no hub, which makes the
	// row with no claim. An error is a hub that could not be asked: the row is made and marked `claim: pending`. See
	// prclaim.go.
	ClaimPR func(ctx context.Context, ask PRClaimAsk) (PRClaimReply, error)
	// Settling reports whether the daemon is still bringing back the sessions
	// it had before it restarted. Supplied by the daemon, which is the only
	// thing that knows it is mid-boot. Nil in a build without it, which reads
	// as "not settling" and is the behavior that existed before.
	Settling func() bool
	// LoginNeeded is the room's claude login flag for `/v1/health`: nil when fine. LoginHandler is
	// `/v1/login-needed`, where DELETE lifts it. See internal/daemon/loginneeded.go.
	LoginNeeded func() map[string]any
	// DiskWatch is the room's last disk check, for GET /v1/room/disk. See daemon/diskwatch.go.
	DiskWatch func() any
	// DiskFree reclaims what atrium owns now and answers what it freed.
	DiskFree func() any
	// HostWatch is the room's last look at its host's processes, for GET /v1/room/host. See daemon/hostwatch.go.
	HostWatch    func() any
	LoginHandler http.HandlerFunc
	LoginStatus  http.HandlerFunc
	// ToolchainMissing is the tools a worker launched here lacked, for `/v1/health`: nil when fine.
	ToolchainMissing func() map[string]any
	// Dictate turns a WAV clip into text on this room's whisper-server, primed with words. See internal/daemon/dictate.
	Dictate func(ctx context.Context, wav []byte, words []string) (string, error)
	// DictateFirst is true for the first clip this room's whisper-server has served, for the timing log line.
	DictateFirst func() bool
	// DictateOff answers why dictation cannot work here, or nil when it can, so the board asks before it records.
	DictateOff func() error
	// MicChanged follows the voice switch: off ends this room's whisper-server, on loads it again.
	MicChanged func(on bool)
	// CancelPending answers every outstanding request on a task with a block.
	// Moving a card out of a waiting state has to answer the question rather
	// than hide it, or the agent stays frozen with nobody coming.
	CancelPending func(taskID, reason string) (int, error)
	// Attach upgrades to a WebSocket carrying a supervised runner's terminal.
	// Supplied by the daemon, which owns the processes. Registered only when
	// set, so a build without supervision has no dead route.
	//
	// `?kind=shell` asks for the card's shell instead. Absent means the runner,
	// which is what every caller written before shells existed sends.
	Attach http.HandlerFunc
	// OpenShell starts a plain shell in a card's working directory, beside the
	// runner's own terminal, and ShutShell ends it.
	//
	// The one gap in what the board can do that walking to the machine still
	// answers: when the agent wedges, the terminal on the card belongs to the
	// agent and there is nowhere to type `git status`.
	OpenShell http.HandlerFunc
	ShutShell http.HandlerFunc
	// OlderScrollback serves what this card's terminal held before the last
	// restart, ASKED FOR RATHER THAN PUSHED.
	//
	// It used to be joined onto the front of every attach, and the result was
	// two copies of the last hour: a resumed session reprints its own recent
	// history, so the carried bytes ended mid-conversation and the same
	// conversation began again below the divider. A terminal running claude
	// shows one session, and this is how the older one is reached when it is
	// wanted.
	OlderScrollback http.HandlerFunc
	// RawScrollback hands back a card's live ring exactly as it is, with the
	// widths and the height in headers.
	//
	// A DEVELOPMENT SURFACE, and it earns its place: every change to how
	// scrollback renders is in Go, so seeing one meant a build and a restart
	// and every session interrupted. That loop is slow enough that the
	// rendering was twice changed on unit tests alone, and both times the
	// tests measured the wrong thing. This is how a renderer gets run over a
	// real session offline instead.
	RawScrollback http.HandlerFunc
	// TextScrollback is the same history as plain text, for reading in a tab
	// rather than in a terminal.
	TextScrollback http.HandlerFunc
	// TypingState is atrium's model of the operator's input line on a card's
	// terminal and whether the peer gate is open, for the board's typing
	// readout.
	TypingState http.HandlerFunc
	// LetThrough is the operator's "let it through" on the held messages chip: clear the typed line, deliver what is
	// waiting, type the line back. See internal/daemon/letthrough.go.
	LetThrough http.HandlerFunc
	// TypeAnyway is "type anyway" on the same chip, for a line atrium cannot read: type what is waiting now, past the
	// gate, and leave the line alone. See internal/daemon/forcesay.go.
	TypeAnyway http.HandlerFunc
	// ForceClear is the phone's "Force clear now": discard the text on the card's input line so held messages go in.
	// See internal/daemon/forceclear.go.
	ForceClear http.HandlerFunc
	// DismissAsks takes every outstanding question off a card without telling
	// the session anything.
	//
	// Owned by the daemon rather than answered here, because clearing a
	// question writes to the event log and publishes the card, and both of
	// those belong with the other three ways an ask gets settled.
	DismissAsks http.HandlerFunc
	// Message says something to a running session: typed into its terminal
	// when atrium owns one, queued for the next hook otherwise.
	Message http.HandlerFunc
	// Say is a message by address rather than by card id, `name` on this room
	// or `name@room` on another, and RoomPeers is who is on the other rooms.
	// Owned by the daemon, which owns the relay to the hub. See
	// internal/daemon/relay.go.
	Say http.HandlerFunc
	// Move answers /v1/move/, the steps of a move between rooms. See daemon/moveroutes.go.
	Move      http.Handler
	RoomPeers http.HandlerFunc
	// TaskSays lists the says a card sent or received, `GET /v1/tasks/{id}/says`.
	TaskSays http.HandlerFunc
	// Says lists every say the room recorded, `GET /v1/says`.
	Says http.HandlerFunc
	// RoomCard and RoomExit read and exit a card on another room by address,
	// `name@room` or `room~id`, through the same relay.
	RoomCard http.HandlerFunc
	RoomExit http.HandlerFunc
	// RoomLaunch starts a session on another room, through the hub.
	RoomLaunch http.HandlerFunc
	// Report is a session on a card reporting to whoever launched it: the
	// hub's `atrium_done` and `atrium_blocked`. Owned by the daemon, which owns the launcher's
	// queue. See internal/daemon/finish.go.
	Report http.HandlerFunc
	// Stamp reads a card's own directory for the hub's `atrium record`: the commit, the dirty flag and the branch, and keeps
	// the log. Owned by the daemon, which knows where the card is. See internal/daemon/record.go.
	Stamp http.HandlerFunc
	// RestartWake queues, reads or clears the prompt typed into a card once its
	// runner is back after a restart. Owned by the daemon, which owns the
	// terminal. See internal/daemon/restartwake.go.
	RestartWake http.HandlerFunc
	// Need is a lean worker naming what it lacks, which the daemon adds and restarts it with.
	Need http.HandlerFunc
	// Gate is a session setting the gate on its own card: the verb waiting on the human and the stage. See daemon/help.go.
	Gate http.HandlerFunc
	// GitClone is `POST /v1/tasks/{id}/git/clone`: a clone in the scm folder for a card. Owned by the daemon,
	// which holds the settings and asks the one yes. See internal/daemon/gitclone.go.
	GitClone http.HandlerFunc
	// HubRemote is where this room's hub forwarder is, `http://127.0.0.1:<agent port>/git/`, for the hub's
	// atrium_git_url to build a card's URLs on. Empty until the agent listener is bound. Owned by the daemon.
	HubRemote func() string
	// HubGitURL is the hub's atrium_git_url answer for a card here, `GET /v1/hub/git/url?repo=&branch=&room=`, asked
	// of the hub over the link, with the URLs on the link's base for the caller to put on the forwarder. Owned by
	// the daemon, which holds the link. See internal/daemon/hubremote.go.
	HubGitURL http.HandlerFunc
	// HubCI is `atrium ci` for a session here, `POST /v1/hub/ci`, asked of the hub over the link, which runs the forge CLI
	// and answers the runs, logs and artifacts. Owned by the daemon. See internal/daemon/hubci.go.
	HubCI http.HandlerFunc
	// HubAsk is atrium_backlog and `atrium reports` for a session here, `POST /v1/hub/ask`, asked of the hub over the
	// link. Owned by the daemon. See internal/daemon/hubask.go.
	HubAsk http.HandlerFunc
	// RoomCaps and RoomCapsRun are `GET /v1/capabilities` and `POST /v1/capabilities/run`. Owned by the daemon.
	RoomCaps, RoomCapsRun http.HandlerFunc
	// HubCall is one ask of the hub over the link, answered as a status, the hub's data and a refusal's sentence. It is
	// what a card's subscriptions ride. Owned by the daemon. See internal/daemon/hubask.go.
	HubCall func(ctx context.Context, from, method, path string, body json.RawMessage) (int, json.RawMessage, string)
	// ItemAct is `POST /v1/items/{id}/{unblock|cancel}`, which the hub calls for an item's owner. Owned by the daemon.
	// See internal/daemon/item_hub.go.
	ItemAct http.HandlerFunc
	// PoolSubmit is `POST /v1/pools/{pool}/items`, which the hub calls to queue an item on a pool. Owned by the daemon.
	PoolSubmit http.HandlerFunc
	// Hold reads, sets or lifts the room deploy hold. Owned by the daemon, which
	// runs the permission chain it acts in. See internal/daemon/roomhold.go.
	Hold http.HandlerFunc
	// NewContext starts a card's capture, clear and wake sequence, reads it or
	// takes its chip off. Owned by the daemon, which owns the terminal. See
	// internal/daemon/newcontext.go.
	NewContext http.HandlerFunc
	// Resume wakes a parked card. Supplied by the daemon. See daemon/park.go.
	Resume http.HandlerFunc
	// Park stops a card's process on the operator's say. Supplied by the daemon. See daemon/park.go.
	Park http.HandlerFunc
	// MoveIn ends a session joined from outside atrium and resumes it under atrium. See daemon/movein.go.
	MoveIn http.HandlerFunc
	// SendNote turns a card's note into one message and clears it. Owned by
	// the daemon, which owns delivery.
	SendNote http.HandlerFunc
	// SwitchModel types `/model <id>` into a live claude card and records the
	// choice, `POST /v1/tasks/{id}/model`. Owned by the daemon, which owns the
	// terminal. See daemon/modelswitch.go.
	SwitchModel http.HandlerFunc
	// CloneSource answers what the board's clone form is filled from, `GET /v1/tasks/{id}/clone`. See daemon/clone.go.
	CloneSource http.HandlerFunc
	// DrainAuto approves everything already waiting, when auto mode is turned
	// on with a full queue. Supplied by the daemon for the same reason Decide
	// is: each waiting agent is parked on an in-memory reply channel, and a
	// decision written straight to the store never reaches it.
	DrainAuto func() (int, error)
	// Shutdown winds the daemon down. Supplied by the daemon, which is the only
	// thing that can stop itself and owns the access rules for doing so.
	Shutdown http.HandlerFunc
	// HostState answers `GET /v1/preflight` with whether the pty host is on, whether it would die with the room's
	// task, and its build. Supplied by the daemon.
	HostState http.HandlerFunc
	// RestartWrap asks the working sessions to wrap up before a restart, and answers when they have or the wait
	// is out. Supplied by the daemon, with Shutdown's access rules.
	RestartWrap http.HandlerFunc
	// RestartPtyHost restarts the room's pty host and reopens its cards, with the room staying up. Supplied by the
	// daemon, with Shutdown's access rules.
	RestartPtyHost http.HandlerFunc
	// Shelve stops the runner behind a card being put down. The card and its
	// resume id stay, so the work is paused rather than ended.
	Shelve func(taskID string) error
	// StopRunner asks a runner to exit the way its harness says to, rather
	// than killing it. Supplied by the daemon, which owns the terminal.
	StopRunner func(taskID string) error
	// StopRunnerBy is StopRunner naming who asked, so the exit is recorded as asked for. Preferred when set.
	StopRunnerBy func(taskID, by string) error
	// Cull asks a merged worker to leave and removes its worktree and branch.
	// Supplied by the daemon, which owns the terminal and makes every check.
	// See internal/daemon/cull.go.
	//
	// `tip` is a merge proof made on another machine: the commit the area branch
	// was checked to contain, which this room's worktree has to be sitting on.
	// Empty when the proof is made here.
	Cull func(taskID, into, tip string) (any, error)
	// Homes is the Disk view and HomeRemove its remove button, which takes a ledger row id and never a path. See
	// internal/daemon/homedisk.go.
	Homes      func() (any, error)
	HomeRemove func(id string) (any, error)
	HomeOpen   func(id string) (any, error)
	// GitPush is POST /v1/tasks/{id}/git-push: the room pushes one plain branch from the card's own directory to the
	// hub through its hub forwarder, under the same rules as `git push hub <branch>`. See internal/daemon/hubremote.go.
	GitPush func(ctx context.Context, taskID, branch string) (any, error)
	// HoldCull keeps a worker: the merged-cull mark is dropped and nothing marks
	// it again. A route of its own, and not a flag on cull, because a room that
	// predates the hold would read `hold=true` as an ordinary cull and cull it.
	HoldCull func(taskID, by string) error
	// WorktreesAudit is POST /v1/worktrees/audit, `atrium worktree audit`: one line per worktree of a repository. Nil leaves the
	// route off. See internal/daemon/worktrees.go.
	WorktreesAudit func(w http.ResponseWriter, r *http.Request)
	// Merged is the post-merge hook's request: mark the finished workers a merge
	// into `into` covered, limited to `branches` when given. Human listener only,
	// never the guest allowlist.
	Merged func(into string, branches []string) (any, error)
	// ArchiveWorkers is the one-time tidy of done worker cards. Human listener
	// only. `dryRun` changes nothing and lists what would go.
	ArchiveWorkers func(dryRun bool) (any, error)
	// MergeProof is the proof half of a cross-room cull: is `ref` (a fetched
	// `<room>/claude/<id>`) contained in `into`, in the repository of `dir`.
	// Answers `{into, ref, tip, merged}`. Human listener only.
	MergeProof func(dir, ref, into string) (any, error)
	// RestartRunner asks a runner to exit, waits for it to be gone, and starts
	// the same conversation again on the SAME card. Unshelve without the shelve,
	// for a wedged session or one running an old binary. Supplied by the daemon,
	// which owns the terminal and process spawning.
	RestartRunner func(taskID string) (*store.Task, error)
	// CardOfToken is the card a git token of the room's forwarder belongs to, so a request can prove which card sent it.
	CardOfToken func(token string) (string, bool)
	// Unshelve starts it again from where the conversation left off. Returns
	// whether it started, and why not when it did not, so the board can say so.
	Unshelve func(taskID string) (bool, string, error)
	// SetKeepalive flips a card's cache keep-alive switch and returns what the
	// board draws for it. Owned by the daemon. See internal/daemon/keepalive.go.
	SetKeepalive func(taskID string, on bool) (any, error)
	// UsageOf is a card's token use on record, for its details. Owned by the
	// daemon. See internal/daemon/usage.go.
	UsageOf func(taskID string, limit int) (any, error)
	// Replies is a card's last n replies as text, for the phone's conversation
	// page (r-024), or the n older than before when it is not zero. Owned by the
	// daemon, which reads the transcript. See internal/daemon/replies.go.
	Replies func(taskID string, n int, before time.Time) (any, error)
	// RepliesAll answers `replies?all=1`: every reply the card's transcripts still hold, bounded, for the copy
	// clean button. See internal/daemon/repliesall.go.
	RepliesAll func(taskID string) (any, error)
	// Changes is what a card's worktree has changed, or what one turn's edit calls
	// changed when turn is not zero. Owned by the daemon, which runs git. A refusal
	// is a *ChangesError. See internal/daemon/changes.go.
	Changes func(ctx context.Context, taskID, against string, turn time.Time) (any, error)
	// RoomStats is the last `room-stats` snapshot the sampler pushed, as JSON,
	// or nil before the first. Does no work of its own. Owned by the daemon.
	// See internal/roomstats.
	RoomStats func() []byte
	// KillOrphan is the room alert's kill: a process under a closed card's home, read again first. Owned by
	// the daemon. See internal/daemon/roomalert.go.
	KillOrphan func(pid int) error

	// Overlays reports how the board can be reached from elsewhere, and turns
	// those ways on and off. Supplied by the daemon, which owns the child
	// process a share runs as.
	Overlays func() any
	// SaveOverlay stores one overlay's configuration.
	SaveOverlay func(kind string, body []byte) error
	// StartOverlay opens a share, StopOverlay closes it.
	StartOverlay func(kind string) error
	StopOverlay  func(kind string) error
	// SetupOverlay does the one thing standing between this machine and being
	// able to share at all: a zrok environment, or a ziti identity. Returns
	// what the tool said, on failure as well as success.
	SetupOverlay func(kind string, body []byte) (string, error)
	// AccessZitiDir is where an OpenZiti entry's identity is kept, one file per entry.
	AccessZitiDir func() string
	// TeardownOverlay undoes that.
	TeardownOverlay func(kind string) (string, error)
	// InspectToken reads an enrollment token without acting on it, so the
	// board can show what it is for before anything is done with it.
	InspectToken func(token string) (any, error)
	// ReserveName holds a zrok name so the board's address survives a restart.
	// Returns the name selection to configure the share with.
	ReserveName func(namespace, name string) (string, error)
	// Capabilities asks a ziti network what this identity may bind, so
	// "is this going to work" is answerable without pressing start.
	Capabilities func() any
	// ZrokAccount reports what the zrok account behind this machine is already
	// using, so an account at a limit is visible before a button is pressed
	// rather than several seconds after. `internal/daemon/overlay_limits.go`
	// has what zrok will and will not tell an account token.
	ZrokAccount func() any
	// SetApiEndpoint points this machine at a zrok instance other than the
	// public one. Empty puts it back on zrok's default.
	SetApiEndpoint func(own bool, endpoint string) error

	// Lending ONE session to one person, which is a different thing from
	// publishing the board and is deliberately not built on it: the board
	// share hands over every card, and this hands over a single terminal.
	ShareCard     func(taskID, mode string) (any, error)
	StopCardShare func(taskID string) error
	GuestShares   func() any

	// One document from a card on its own public share. See `internal/daemon/docshare.go`.
	MakeDocShare    func(taskID string, req DocShareRequest) (any, error)
	DocShareOf      func(taskID, path string) any
	StopDocShare    func(id string) error
	StopDocShareFor func(taskID, path string) error
	DocShares       func() any
	DocShareSetup   func() any
	Previews        PreviewsAPI

	// BuildExport hands back this atrium's configuration as something a
	// repository can hold, or REFUSES and says why. Refusing is the interesting
	// case: it means something in the configuration looks like a credential,
	// and a secret pushed to a repository is still in its history after it is
	// deleted. See `internal/daemon/export.go`.
	// AuthConfig reports the login in front of the PUBLISHED board, WITHOUT
	// its client secret, and SaveAuth stores one. See `internal/daemon/auth.go`
	// for what this does and does not apply to.
	AuthConfig func() any
	SaveAuth   func(body []byte) error

	// Rooms is the other machines reporting into this hub, and RoomCheckIn is
	// how one does it. Held by the daemon, in memory, because a room's cards
	// belong to that room's database and a durable copy here would be a second
	// source of truth. See `internal/daemon/rooms.go`.
	Rooms       func() any
	RoomCheckIn func(w http.ResponseWriter, r *http.Request)
	// RoomDecide answers a permission request raised on one of those machines.
	// It queues the decision for the room to collect, and nothing more: the
	// blocked channel is in that room's process, so the room unblocks its own
	// request. This is not `Decide`, which resolves a request in this store.
	RoomDecide func(w http.ResponseWriter, r *http.Request)
	// RoomJoin is what to run on another machine to make it a room. Read only,
	// and pressing nothing here creates anything: a room exists exactly when
	// it checks in. RoomForget drops one early, which is the same thing time
	// does and is equally not durable.
	RoomJoin func() any
	HubLink  func() any
	// SSHWizard runs the read only checks for turning ssh on, `GET /v1/ssh/wizard`. A check only reads, so the
	// route is served on every board including through the hub. Nothing on this surface writes. 404 on a daemon.
	SSHWizard func(r *http.Request) any
	// PackSync starts the room applying the hub's agent pack now, and PackSyncFailed is why the last apply failed, "" when it did not.
	PackSync       func()
	PackSyncFailed func() string
	RoomForget     func(w http.ResponseWriter, r *http.Request)

	// The other direction: work queued for another machine, which rides the
	// reply to the check-in that room was already making. Unlike the room list
	// this IS durable, because it is this machine's own record of something it
	// asked for rather than a copy of somebody else's card.
	// `DispatchResult` is the room reporting back and carries its own token, so
	// it is not gated on anything this layer knows.
	Dispatches     func() any
	QueueDispatch  func(body []byte) (any, error)
	CancelDispatch func(id string) error
	DispatchResult func(w http.ResponseWriter, r *http.Request)

	// BoardDir serves board files from disk for development, allowing changes
	// without restarting the daemon. Empty uses the embedded copy.
	BoardDir string
	// StateDir is the room's state folder, where the operator's board/user.css lives. Empty serves an empty one.
	StateDir string

	BuildExport func() (any, error)
	// ApplyImport reads one back. `apply` false answers what it WOULD do, which
	// is the question somebody restoring a machine actually has, and is the
	// default for that reason.
	ApplyImport func(body []byte, apply, force bool) (any, error)

	// The browse roots the settings answer last showed. See `browseRootsShown`.
	rootsMu sync.Mutex
	rootsShown

	// CloneFromHub clones a repository from the hub's copy into the scm folder, for the launch dialog's repo list. Nil
	// or an error is a room with no hub to clone from, and it never reads a forge. See checkouts.go.
	CloneFromHub func(ctx context.Context, url string) (gitsync.SCMResult, error)
	// BranchCheck says whether a launch's branch exists or is held by another worktree. See home.BranchCheck.
	BranchCheck func(repo, branch string) (any, error)
	// checkouts is the launch dialog's list of this room's checkouts, kept so opening it reads no disk.
	checkouts checkoutCache
	// rootMemo keeps the open roots resolved for a few seconds, so a probe resolves no root it has just resolved.
	rootMemo rootMemo
}

// forever turns a one-off decision into a standing rule, so the same command
// never asks again.
func (s *Server) forever(permID, decision, reason, prefix, kind string) error {
	p, err := s.st.GetPermission(permID)
	if err != nil {
		return err
	}
	// An MCP tool has no command to cut a prefix from: what it would cut is the
	// compacted JSON of this one call, a rule that matches that input and nothing
	// else. The rule is about the tool, so it is written as one, and the name is
	// what is recorded against the request.
	if mcprule.Is(p.Tool) {
		rule, err := s.st.AddMCPRule(p.Tool, decision, reason, "")
		if err != nil {
			return err
		}
		return s.st.NoteRuleCreated(permID, rule.Tool)
	}
	if prefix == "" {
		prefix = store.DefaultPrefix(p.Tool, p.Command)
	}
	var addErr error
	if kind == store.KindPath {
		_, addErr = s.st.AddPathRule(p.Tool, prefix, decision, reason, "")
	} else {
		_, addErr = s.st.AddRule(p.Tool, prefix, decision, reason, "")
	}
	if addErr != nil {
		return addErr
	}
	// Recorded against the request so the audit log shows the rule at the
	// moment it was agreed to, not just its existence afterwards.
	return s.st.NoteRuleCreated(permID, prefix)
}

// New builds a server over a store.
func New(st *store.Store) *Server {
	return &Server{st: st, bus: newBus(), advisoryForkURL: advisoryForkURL, advisoryForkProtocol: "https"}
}

// NotOnRoom words a card this room does not hold, naming the card and the room,
// so nobody reads the store's "sql: no rows" and has to guess. Backlog-2 item 63.
func NotOnRoom(id, room string) error {
	if room == "" {
		return fmt.Errorf("card %s is not on this atrium", id)
	}
	return fmt.Errorf("card %s is not on room %s", id, room)
}

// Broadcast publishes a change to every connected client.
func (s *Server) Broadcast(kind string, payload any) { s.bus.publish(kind, payload) }

// Handler returns the mux for the human-facing listener.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("GET /v1/human-base", s.humanBase)
	mux.HandleFunc("GET /v1/room/stats", s.roomStats)
	mux.HandleFunc("GET /v1/room/disk", s.roomDisk)
	mux.HandleFunc("GET /v1/room/host", s.roomHost)
	if s.DiskFree != nil {
		mux.HandleFunc("POST /v1/room/disk/free", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.DiskFree()) })
	}
	mux.HandleFunc("POST /v1/room/procs/kill", s.roomKill)
	mux.HandleFunc("GET /v1/settings", s.getSettings)
	mux.HandleFunc("POST /v1/settings", s.setSettings)
	mux.HandleFunc("GET /v1/flags", s.getFlags)
	mux.HandleFunc("PUT /v1/flags", s.putFlags)
	mux.HandleFunc("GET /v1/fixtures", s.getFixtures)
	mux.HandleFunc("PUT /v1/fixtures/{id}", s.putFixture)
	mux.HandleFunc("POST /v1/fixtures", s.putFixture)
	mux.HandleFunc("DELETE /v1/fixtures/{id}", s.deleteFixture)
	mux.HandleFunc("POST /v1/fixtures/{id}/start", s.startFixture)
	mux.HandleFunc("GET /v1/themes", s.getThemes)
	mux.HandleFunc("PUT /v1/themes/{name}", s.putTheme)
	mux.HandleFunc("DELETE /v1/themes/{name}", s.deleteTheme)
	mux.HandleFunc("POST /v1/themes/import", s.importThemes)
	mux.HandleFunc("GET /v1/overlays", s.getOverlays)
	mux.HandleFunc("PUT /v1/overlays/{kind}", s.putOverlay)
	mux.HandleFunc("POST /v1/overlays/{kind}/start", s.startOverlay)
	mux.HandleFunc("POST /v1/overlays/{kind}/stop", s.stopOverlay)
	mux.HandleFunc("POST /v1/overlays/{kind}/setup", s.setupOverlay)
	mux.HandleFunc("POST /v1/overlays/{kind}/teardown", s.teardownOverlay)
	mux.HandleFunc("POST /v1/overlays/inspect-token", s.inspectToken)
	mux.HandleFunc("POST /v1/access/ziti/{way}", s.accessZiti)
	if s.Rooms != nil {
		mux.HandleFunc("GET /v1/rooms", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, s.Rooms())
		})
	}
	if s.RoomCheckIn != nil {
		mux.HandleFunc("POST /v1/rooms", s.RoomCheckIn)
	}
	if s.RoomDecide != nil {
		mux.HandleFunc("POST /v1/rooms/{room}/permissions/{id}/decide", s.RoomDecide)
	}
	// HOW THIS ROOM'S LINK TO ITS HUB IS DOING, for the room's own board. Read per request because the room
	// sets it after the server is built, and 404 on a plain daemon, which has no hub to be down.
	mux.HandleFunc("GET /v1/hub-link", func(w http.ResponseWriter, r *http.Request) {
		if s.HubLink == nil {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, s.HubLink())
	})
	// WHAT TURNING SSH ON WOULD DO, as the wizard's steps. Read only: it never writes the switch, a key or a file.
	mux.HandleFunc("GET /v1/ssh/wizard", func(w http.ResponseWriter, r *http.Request) {
		if s.SSHWizard == nil {
			http.NotFound(w, r)
			return
		}
		// The self test makes the room ssh into itself, so a GET, a reload or a prefetch must not start it: only
		// self_test=1 does.
		q := r.URL.Query()
		if q.Get("self_test") != "1" {
			q.Set("self_test", "0")
			r.URL.RawQuery = q.Encode()
		}
		writeJSON(w, http.StatusOK, s.SSHWizard(r))
	})
	if s.RoomJoin != nil {
		// Before the wildcard, or `join` is read as a room called join. Go's
		// mux prefers the more specific pattern, but stating it here keeps the
		// two lines in the order somebody reads them.
		mux.HandleFunc("GET /v1/rooms/join", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, s.RoomJoin())
		})
	}
	if s.RoomForget != nil {
		mux.HandleFunc("DELETE /v1/rooms/{name}", s.RoomForget)
	}
	if s.Dispatches != nil {
		mux.HandleFunc("GET /v1/dispatch", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, s.Dispatches())
		})
	}
	if s.QueueDispatch != nil {
		mux.HandleFunc("POST /v1/dispatch", s.queueDispatch)
	}
	if s.CancelDispatch != nil {
		mux.HandleFunc("DELETE /v1/dispatch/{id}", s.cancelDispatch)
	}
	if s.DispatchResult != nil {
		mux.HandleFunc("POST /v1/dispatch/{id}/result", s.DispatchResult)
	}
	mux.HandleFunc("GET /v1/auth", s.getAuth)
	mux.HandleFunc("PUT /v1/auth", s.putAuth)
	mux.HandleFunc("GET /v1/config/export", s.exportConfig)
	mux.HandleFunc("POST /v1/config/import", s.importConfig)
	mux.HandleFunc("GET /v1/shares", s.listGuestShares)
	mux.HandleFunc("POST /v1/tasks/{id}/docshare", s.makeDocShare)
	mux.HandleFunc("GET /v1/tasks/{id}/docshare", s.getDocShare)
	mux.HandleFunc("DELETE /v1/tasks/{id}/docshare", s.stopDocShareFor)
	mux.HandleFunc("DELETE /v1/docshares/{id}", s.stopDocShare)
	mux.HandleFunc("GET /v1/tasks/{id}/docshare/setup", s.previewsSetup)
	mux.HandleFunc("GET /v1/previews/share", s.previewsView)
	mux.HandleFunc("PUT /v1/previews/share", s.previewsSave)
	mux.HandleFunc("DELETE /v1/previews/share", s.previewsRemove)
	mux.HandleFunc("POST /v1/previews/share/on", s.previewsSetOn(true))
	mux.HandleFunc("POST /v1/previews/share/off", s.previewsSetOn(false))
	mux.HandleFunc("POST /v1/previews/check", s.previewsCheck)
	mux.HandleFunc("DELETE /v1/previews/pages/{id}", s.previewsStopPage)
	mux.HandleFunc("GET /v1/previews/held/{id}/{rest...}", s.previewsHeld)
	mux.HandleFunc("POST /v1/tasks/{id}/share", s.shareCard)
	mux.HandleFunc("DELETE /v1/tasks/{id}/share", s.unshareCard)
	if s.ReserveName != nil {
		mux.HandleFunc("POST /v1/overlays/zrok/reserve", s.reserveName)
	}
	if s.SetApiEndpoint != nil {
		mux.HandleFunc("POST /v1/overlays/zrok/endpoint", s.setApiEndpoint)
	}
	if s.Capabilities != nil {
		// A GET that talks to a controller. Slow enough to be worth its own
		// press rather than riding the overlay poll, which runs every time the
		// gear opens.
		mux.HandleFunc("GET /v1/overlays/ziti/services", s.zitiServices)
	}
	if s.ZrokAccount != nil {
		// Same reasoning as the services call above: it talks to somebody
		// else's controller, so it does not ride the overlay poll.
		mux.HandleFunc("GET /v1/overlays/zrok/account", s.zrokAccount)
	}
	mux.HandleFunc("GET /v1/tasks", s.listTasks)
	// What a hub may cache about this room. See state.go: the stored rows, not
	// the view, because the view carries what is true only this second.
	mux.HandleFunc("GET /v1/state", s.roomState)
	mux.HandleFunc("GET /v1/tasks/{id}", s.getTask)
	// Every question this card is waiting on, oldest first.
	//
	// The card itself carries only the oldest, which is what a row draws. This
	// is for the dialog, where somebody is reading the card rather than
	// scanning it, and it is the only place the rest of them exist.
	mux.HandleFunc("GET /v1/tasks/{id}/asks", s.listAsks)
	mux.HandleFunc("POST /v1/tasks/{id}/seen", s.markSeen)
	mux.HandleFunc("POST /v1/tasks/{id}/questions/dismiss", s.dismissQuestions)
	mux.HandleFunc("POST /v1/tasks/{id}/skipped-filed", s.skippedFiled)
	if s.DismissAsks != nil {
		mux.HandleFunc("DELETE /v1/tasks/{id}/asks", s.DismissAsks)
	}
	mux.HandleFunc("PATCH /v1/tasks/{id}", s.patchTask)
	mux.HandleFunc("DELETE /v1/tasks/{id}", s.deleteTask)
	// The way out of a throwaway: move its directory somewhere real and stop
	// it deleting itself. See throwaway.go.
	mux.HandleFunc("POST /v1/tasks/{id}/promote", s.promoteCard)
	mux.HandleFunc("POST /v1/tasks/prune", s.pruneTasks)
	// Before `{id}` would matter if these overlapped, and they do not: Go's
	// mux prefers the literal segment over the wildcard either way.
	mux.HandleFunc("POST /v1/tasks/pin-order", s.pinOrder)
	mux.HandleFunc("POST /v1/intake", s.intake)
	mux.HandleFunc("GET /v1/offered", s.listOffered)
	mux.HandleFunc("GET /v1/history", s.history)
	// Bytes into and out of a card's own directory, and nowhere else. See
	// docs/runtime/file-transfer-design.md.
	mux.HandleFunc("POST /v1/tasks/{id}/files", s.uploadFiles)
	mux.HandleFunc("GET /v1/tasks/{id}/files", s.downloadFile)
	mux.HandleFunc("GET /v1/tasks/{id}/page/{path...}", s.servePage)
	mux.HandleFunc("GET /room/{room}/{id}/files/{path...}", s.serveRoomPage)
	mux.HandleFunc("PUT /v1/tasks/{id}/files/drop", s.dropIn)
	// Finding a file so it can be taken back out. Bounded to the card's own
	// directory, and carried by whatever already carries the board.
	mux.HandleFunc("GET /v1/tasks/{id}/files/list", s.listFiles)
	mux.HandleFunc("POST /v1/tasks/{id}/files/open", s.openFile)
	// The card's directory in a terminal window on the daemon's desktop. Not
	// a pane and not a runner: see `termopen.go`.
	mux.HandleFunc("POST /v1/tasks/{id}/open-terminal", s.openTerminal)
	mux.HandleFunc("GET /v1/tasks/{id}/files/zip", s.zipFiles)
	mux.HandleFunc("DELETE /v1/tasks/{id}/files", s.deleteFiles)
	mux.HandleFunc("POST /v1/tasks/{id}/dictate", s.dictate)
	mux.HandleFunc("GET /v1/tasks/{id}/dictate", s.dictateReady)
	mux.HandleFunc("GET /v1/tasks/{id}/icon", s.getIcon)
	mux.HandleFunc("POST /v1/tasks/{id}/icon", s.putIcon)
	mux.HandleFunc("DELETE /v1/tasks/{id}/icon", s.deleteIcon)
	mux.HandleFunc("GET /v1/sessions/found", s.sessionsFound)
	mux.HandleFunc("GET /v1/tasks/{id}/sessions", s.taskSessions)
	mux.HandleFunc("DELETE /v1/tasks/{id}/sessions/{session}", s.forgetSession)
	// A conversation out to a file, whole or boiled down. See
	// `sessionexport.go` for why this reads outside the card.
	mux.HandleFunc("GET /v1/tasks/{id}/sessions/{session}/export", s.exportSession)
	mux.HandleFunc("POST /v1/tasks/{id}/files/probe", s.probeFiles)
	mux.HandleFunc("GET /v1/tasks/{id}/files/text", s.readText)
	mux.HandleFunc("GET /v1/tasks/{id}/diff", s.walkDiff)
	mux.HandleFunc("GET /v1/tasks/{id}/walk", s.walkStateGet)
	mux.HandleFunc("PUT /v1/tasks/{id}/walk", s.walkStatePut)
	mux.HandleFunc("POST /v1/tasks/{id}/walk/agent", s.walkAgentSync)
	// The same bytes, to be read in a tab. See `fileview.go`.
	mux.HandleFunc("GET /v1/tasks/{id}/files/view", s.viewFile)
	mux.HandleFunc("PUT /v1/tasks/{id}/files/text", s.writeText)
	mux.HandleFunc("GET /v1/sources", s.listSources)
	mux.HandleFunc("PUT /v1/sources/{id}", s.saveSource)
	mux.HandleFunc("DELETE /v1/sources/{id}", s.deleteSource)
	mux.HandleFunc("POST /v1/sources/{id}/run", s.runSourceNow)
	mux.HandleFunc("GET /v1/recognisers", s.listRecognisers)
	mux.HandleFunc("PUT /v1/recognisers/{id}", s.saveRecogniser)
	mux.HandleFunc("DELETE /v1/recognisers/{id}", s.deleteRecogniser)
	mux.HandleFunc("POST /v1/recognise", s.recognise)
	// A pasted link to a live card in its own worktree, in one call. See open.go.
	mux.HandleFunc("POST /v1/open", s.open)
	mux.HandleFunc("POST /v1/tangent", s.tangent)
	mux.HandleFunc("POST /v1/new", s.newWork)
	mux.HandleFunc("GET /v1/open/live", s.openLive)
	mux.HandleFunc("GET /v1/scm/has", s.scmHas)
	// The launch dialog's repo list: this room's checkouts, and cloning one from the hub. See checkouts.go.
	mux.HandleFunc("GET /v1/checkouts", s.listCheckouts)
	mux.HandleFunc("POST /v1/checkouts/clone", s.cloneCheckout)
	mux.HandleFunc("POST /v1/adopt", s.adopt)
	mux.HandleFunc("GET /v1/branches/check", s.branchCheck)
	// A card's inventory, and its disk. See resources.go.
	mux.HandleFunc("GET /v1/tasks/{id}/atrium-review", s.getReview)
	mux.HandleFunc("POST /v1/tasks/{id}/atrium-review", s.postReview)
	mux.HandleFunc("GET /v1/tasks/{id}/artifacts", s.getArtifacts)
	mux.HandleFunc("GET /v1/tasks/{id}/resources", s.getResources)
	mux.HandleFunc("POST /v1/tasks/{id}/resources/measure", s.measureResourcesNow)
	// Ports handed out and processes recorded, as inventory. See cardports.go.
	mux.HandleFunc("POST /v1/tasks/{id}/ports", s.postCardPorts)
	mux.HandleFunc("POST /v1/tasks/{id}/own", s.postOwn)
	mux.HandleFunc("POST /v1/tasks/{id}/parent", s.postParent)
	mux.HandleFunc("POST /v1/tasks/{id}/proc", s.postCardProc)
	mux.HandleFunc("POST /v1/tasks/{id}/overlay", s.postOverlay)
	// Closing a card frees its inventory. See close.go.
	mux.HandleFunc("GET /v1/tasks/{id}/close", s.getClose)
	mux.HandleFunc("POST /v1/tasks/{id}/close", s.postClose)
	mux.HandleFunc("POST /v1/tasks/{id}/restore", s.postRestore)
	mux.HandleFunc("GET /v1/trash", s.getTrash)
	mux.HandleFunc("POST /v1/trash/{id}/delete", s.postTrashDelete)
	mux.HandleFunc("POST /v1/tasks/{id}/item-ended", s.postItemEnded)
	mux.HandleFunc("POST /v1/tasks/{id}/cleanup-offer", s.postCleanupOffer)
	// Closing every card in a worktree, the call gwt makes before it removes one. See cardsarchive.go.
	mux.HandleFunc("POST /v1/cards/archive", s.postCardsArchive)
	// What no live card holds any more. See sweep.go.
	mux.HandleFunc("GET /v1/sweep", s.getSweep)
	mux.HandleFunc("POST /v1/sweep", s.postSweep)
	mux.HandleFunc("POST /v1/sweep/close", s.postSweepClose)
	// Pull request reviews. docs/review/pulls-api.md is the contract.
	mux.HandleFunc("POST /v1/prs", s.postPR)
	mux.HandleFunc("GET /v1/prs", s.listPRs)
	mux.HandleFunc("GET /v1/prs/{id}", s.getPR)
	mux.HandleFunc("POST /v1/prs/{id}/retry", s.retryPR)
	mux.HandleFunc("POST /v1/prs/{id}/abort", s.abortPR)
	mux.HandleFunc("POST /v1/prs/{id}/start", s.startPR)
	mux.HandleFunc("GET /v1/prs/{id}/findings", s.getPRFindings)
	mux.HandleFunc("PUT /v1/prs/{id}/findings/{key}", s.putPRFinding)
	mux.HandleFunc("POST /v1/prs/{id}/findings/{key}/walk", s.walkPRFinding)
	mux.HandleFunc("GET /v1/prs/{id}/panel", s.getPRPanel)
	mux.HandleFunc("POST /v1/prs/{id}/panel", s.applyPRPanel)
	mux.HandleFunc("POST /v1/prs/{id}/walker", s.walkerPR)
	// A review moves with its PR: see `prsmove.go`.
	mux.HandleFunc("GET /v1/prs/export", s.exportPR)
	mux.HandleFunc("POST /v1/prs/import", s.importPR)
	mux.HandleFunc("POST /v1/prs/{id}/archive", s.archivePR)
	// WHERE A REPOSITORY LIVES ON THIS MACHINE, declared rather than guessed.
	// A provider is a root and a layout, and it holds no credential, makes no
	// network call and clones nothing. See `docs/runtime/providers-design.md`, and note
	// that `scm` in `docs/runtime/scm-design.md` is two OTHER features: this is a third
	// thing under a name of its own so that the word keeps meaning one thing.
	mux.HandleFunc("GET /v1/providers", s.listProviders)
	mux.HandleFunc("PUT /v1/providers/{name}", s.saveProvider)
	mux.HandleFunc("DELETE /v1/providers/{name}", s.deleteProvider)
	mux.HandleFunc("POST /v1/providers/{name}/discover", s.discoverNow)
	mux.HandleFunc("POST /v1/providers/{name}/check-worktrees", s.checkWorktrees)
	mux.HandleFunc("POST /v1/providers/{name}/worktree", s.makeProviderWorktree)
	mux.HandleFunc("POST /v1/providers/{name}/pr-worktree", s.makePRWorktree)
	mux.HandleFunc("GET /v1/providers/{name}/repos", s.listProviderRepos)
	mux.HandleFunc("GET /v1/providers/{name}/worktrees", s.listRepoWorktrees)
	mux.HandleFunc("PUT /v1/providers/{name}/repos", s.saveProviderRepo)
	mux.HandleFunc("DELETE /v1/providers/{name}/repos", s.forgetProviderRepo)
	mux.HandleFunc("GET /v1/browse", s.browse)
	if s.Preflight != nil {
		mux.HandleFunc("POST /v1/preflight", s.Preflight)
	}
	if s.HostState != nil {
		mux.HandleFunc("GET /v1/preflight", s.HostState)
	}
	if s.Shutdown != nil {
		mux.HandleFunc("POST /v1/shutdown", s.Shutdown)
	}
	if s.RestartWrap != nil {
		mux.HandleFunc("POST /v1/restart-wrap", s.RestartWrap)
	}
	if s.RestartPtyHost != nil {
		mux.HandleFunc("POST /v1/restart-pty-host", s.RestartPtyHost)
	}
	mux.HandleFunc("GET /v1/tasks/{id}/events", s.taskEvents)
	mux.HandleFunc("GET /v1/tasks/{id}/notices", s.noticesUnread)
	mux.HandleFunc("POST /v1/tasks/{id}/notices-read", s.noticesRead)
	mux.HandleFunc("POST /v1/tasks/{id}/owed-dismiss", s.owedDismiss)
	mux.HandleFunc("GET /v1/tasks/{id}/review", s.reviewTask)
	mux.HandleFunc("GET /v1/waiting", s.waiting)
	mux.HandleFunc("GET /v1/permissions", s.listPermissions)
	mux.HandleFunc("POST /v1/permissions/{id}/decide", s.decidePermission)
	mux.HandleFunc("POST /v1/hub-auto", s.hubAutoLease)
	mux.HandleFunc("GET /v1/permissions/history", s.permissionHistory)
	mux.HandleFunc("GET /v1/rules", s.listRules)
	mux.HandleFunc("POST /v1/rules", s.addRule)
	mux.HandleFunc("DELETE /v1/rules/{id}", s.deleteRule)
	mux.HandleFunc("GET /v1/rules/export", s.exportRules)
	mux.HandleFunc("POST /v1/rules/import", s.importRules)
	mux.HandleFunc("GET /v1/rules/preview-claude", s.previewClaudeRules)
	mux.HandleFunc("GET /v1/hooks", s.hookStatus)
	mux.HandleFunc("POST /v1/hooks/install", s.installHooks)
	mux.HandleFunc("GET /v1/setup", s.setupReport)
	mux.HandleFunc("GET /v1/setup-check", s.setupCheck)
	mux.HandleFunc("POST /v1/setup-check/fix", s.setupFix)
	mux.HandleFunc("POST /v1/pack-sync", s.packSync)
	mux.HandleFunc("GET /v1/harnesses", s.listHarnesses)
	mux.HandleFunc("GET /v1/harnesses/discover", s.discoverRunners)
	mux.HandleFunc("PUT /v1/harnesses/{id}", s.saveHarness)
	mux.HandleFunc("POST /v1/harnesses/{id}/setup/fix", s.fixRunnerSetup)
	mux.HandleFunc("DELETE /v1/harnesses/{id}", s.deleteHarness)
	mux.HandleFunc("POST /v1/launch", s.launch)
	mux.HandleFunc("POST /v1/launch/task", s.launchTask)
	mux.HandleFunc("GET /v1/launch/cwd", s.launchCwd)
	mux.HandleFunc("POST /v1/tasks/{id}/kill", s.kill)
	if s.StopRunner != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/exit", s.exitRunner)
	}
	if s.Cull != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/cull", s.cullRunner)
	}
	if s.Homes != nil {
		mux.HandleFunc("GET /v1/homes", s.homes)
	}
	if s.HomeOpen != nil {
		mux.HandleFunc("POST /v1/homes/open", s.openHome)
	}
	if s.HomeRemove != nil {
		mux.HandleFunc("POST /v1/homes/remove", s.removeHome)
	}
	if s.HoldCull != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/cull/hold", s.holdCull)
	}
	if s.WorktreesAudit != nil {
		mux.HandleFunc("POST /v1/worktrees/audit", s.WorktreesAudit)
	}
	if s.GitPush != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/git-push", s.gitPush)
	}
	mux.HandleFunc("POST /v1/tasks/{id}/pr-sync", s.prSync)
	if s.Merged != nil {
		mux.HandleFunc("POST /v1/merged", s.merged)
	}
	if s.ArchiveWorkers != nil {
		mux.HandleFunc("POST /v1/tasks/archive-workers", s.archiveWorkers)
	}
	if s.MergeProof != nil {
		mux.HandleFunc("POST /v1/merge-proof", s.mergeProof)
	}
	if s.RestartRunner != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/restart", s.restartRunner)
	}
	if s.Attach != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/attach", s.Attach)
	}
	if s.OlderScrollback != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/scrollback/older", s.OlderScrollback)
	}
	// The live ring, unprocessed, so how a replay renders can be worked on
	// without restarting the daemon to see the result. Registered separately
	// because it is the supervisor's rather than the carry directory's.
	if s.RawScrollback != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/scrollback/raw", s.RawScrollback)
	}
	// The same history as plain text in a tab. The pane is a terminal and the
	// terminal is what is under suspicion, so there has to be a way to read a
	// card's scrollback that does not go through one.
	if s.TextScrollback != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/scrollback/text", s.TextScrollback)
	}
	// What atrium thinks is on the operator's line and why a say is held.
	// Polled by the board only while its typing readout is switched on.
	if s.TypingState != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/typing", s.TypingState)
	}
	if s.LetThrough != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/let-through", s.LetThrough)
	}
	if s.ForceClear != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/force-clear", s.ForceClear)
	}
	if s.TypeAnyway != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/type-anyway", s.TypeAnyway)
	}
	if s.OpenShell != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/shell", s.OpenShell)
		mux.HandleFunc("DELETE /v1/tasks/{id}/shell", s.ShutShell)
	}
	mux.HandleFunc("GET /v1/actions", s.listActions)
	mux.HandleFunc("PUT /v1/actions/{id}", s.saveAction)
	mux.HandleFunc("DELETE /v1/actions/{id}", s.deleteAction)
	if s.RunAction != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/action", s.RunAction)
	}
	if s.SendNote != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/note/send", s.SendNote)
	}
	if s.Message != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/message", s.Message)
	}
	if s.SwitchModel != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/model", s.SwitchModel)
	}
	if s.CloneSource != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/clone", s.CloneSource)
	}
	if s.GitClone != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/git/clone", s.GitClone)
	}
	if s.HubRemote != nil {
		mux.HandleFunc("GET /v1/hub-remote", s.hubRemote)
	}
	if s.HubGitURL != nil {
		mux.HandleFunc("GET /v1/hub/git/url", s.HubGitURL)
	}
	if s.HubCI != nil {
		mux.HandleFunc("POST /v1/hub/ci", s.HubCI)
	}
	if s.HubAsk != nil {
		mux.HandleFunc("POST /v1/hub/ask", s.HubAsk)
	}
	if s.RoomCaps != nil {
		mux.HandleFunc("GET /v1/capabilities", s.RoomCaps)
		mux.HandleFunc("POST /v1/capabilities/run", s.RoomCapsRun)
	}
	if s.HubCall != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/subscriptions", s.cardSubscriptions)
		mux.HandleFunc("POST /v1/tasks/{id}/remind", s.cardRemind)
		mux.HandleFunc("POST /v1/tasks/{id}/move", s.cardMove)
		mux.HandleFunc("GET /v1/tasks/{id}/move", s.cardMove)
	}
	mux.HandleFunc("POST /v1/tasks/exist", s.cardsExist)
	if s.ItemAct != nil {
		mux.HandleFunc("POST /v1/items/{id}/{act}", s.ItemAct)
	}
	if s.PoolSubmit != nil {
		mux.HandleFunc("POST /v1/pools/{pool}/items", s.PoolSubmit)
	}
	if s.Say != nil {
		mux.HandleFunc("POST /v1/say", s.Say)
	}
	if s.Move != nil {
		mux.Handle("/v1/move/", s.Move)
	}
	if s.TaskSays != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/says", s.TaskSays)
	}
	if s.Says != nil {
		mux.HandleFunc("GET /v1/says", s.Says)
	}
	if s.RoomPeers != nil {
		mux.HandleFunc("GET /v1/peers/rooms", s.RoomPeers)
	}
	if s.RoomCard != nil {
		mux.HandleFunc("GET /v1/peers/card", s.RoomCard)
	}
	if s.RoomExit != nil {
		mux.HandleFunc("POST /v1/peers/exit", s.RoomExit)
	}
	if s.RoomLaunch != nil {
		mux.HandleFunc("POST /v1/peers/launch", s.RoomLaunch)
	}
	if s.Report != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/report", s.Report)
	}
	if s.Stamp != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/stamp", s.Stamp)
	}
	if s.RestartWake != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/restart-wake", s.RestartWake)
		mux.HandleFunc("GET /v1/tasks/{id}/restart-wake", s.RestartWake)
		mux.HandleFunc("DELETE /v1/tasks/{id}/restart-wake", s.RestartWake)
	}
	if s.Need != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/need", s.Need)
	}
	if s.Gate != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/gate", s.Gate)
	}
	mux.HandleFunc("GET /v1/tasks/{id}/link", s.getLink)
	if s.LoginHandler != nil {
		mux.HandleFunc("GET /v1/login-needed", s.LoginHandler)
		mux.HandleFunc("DELETE /v1/login-needed", s.LoginHandler)
	}
	if s.LoginStatus != nil {
		mux.HandleFunc("GET /v1/login-status", s.LoginStatus)
	}
	if s.Hold != nil {
		mux.HandleFunc("GET /v1/hold", s.Hold)
		mux.HandleFunc("POST /v1/hold", s.Hold)
	}
	if s.NewContext != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/new-context", s.NewContext)
		if s.Resume != nil {
			mux.HandleFunc("POST /v1/tasks/{id}/resume", s.Resume)
		}
		if s.Park != nil {
			mux.HandleFunc("POST /v1/tasks/{id}/park", s.Park)
		}
		mux.HandleFunc("GET /v1/tasks/{id}/new-context", s.NewContext)
		mux.HandleFunc("DELETE /v1/tasks/{id}/new-context", s.NewContext)
	}
	if s.MoveIn != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/move-in", s.MoveIn)
	}
	if s.SetKeepalive != nil {
		mux.HandleFunc("POST /v1/tasks/{id}/keepalive", s.setKeepalive)
	}
	if s.UsageOf != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/usage", s.cardUsage)
	}
	if s.Replies != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/replies", s.cardReplies)
		mux.HandleFunc("POST /v1/tasks/{id}/replytime", s.cardReplyTime)
	}
	if s.Changes != nil {
		mux.HandleFunc("GET /v1/tasks/{id}/changes", s.cardChanges)
	}
	mux.HandleFunc("POST /v1/board/stall", s.boardStall)
	mux.HandleFunc("GET /v1/usage", s.roomUsage)
	mux.HandleFunc("GET /v1/usage/export", s.usageExport)
	mux.HandleFunc("GET /v1/deliveries/export", s.deliveryExport)
	mux.HandleFunc("GET /v1/usage/limits", s.roomLimits)
	mux.HandleFunc("GET /v1/usage/items", s.roomUsageItems)
	mux.HandleFunc("GET /v1/usage/turns", s.roomTurnCost)
	// What has been said and not yet arrived. A queued message waits for the
	// session's next tool call or its Stop hook, which can be a while, and a
	// board that does not show the queue makes that look like nothing
	// happened.
	mux.HandleFunc("GET /v1/tasks/{id}/messages", s.pendingMessages)
	mux.HandleFunc("GET /v1/events", s.events)
	mux.HandleFunc("GET /user.css", s.userCSS)
	mux.Handle("/", stampBuild(s.boardID, webHandler(s.BoardDir)))
	// A card by its handle as well as its id, on every route. See cardnames.go.
	return s.byName(mux)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("[atrium api] encode: %v", err)
	}
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// fail maps a store error to a response. A halted store is reported as 503
// with its cause, since explaining that is what this listener is for.
func (s *Server) fail(w http.ResponseWriter, err error) {
	// A ROW THAT IS NOT THERE IS AN ANSWER, NOT A FAILURE. Every `{id}` route
	// reads its card through here, and an unknown id answered 500, which a
	// script cannot tell from a broken room. The hub's card routing asks rooms
	// for ids it does not own and reads anything but 200 as `not here`.
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such card"})
		return
	}
	if halted, cause := s.st.Halted(); halted {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":  "atrium is halted and will not recover without a restart",
			"cause":  fmt.Sprint(cause),
			"halted": true,
		})
		return
	}
	writeErr(w, http.StatusInternalServerError, err)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	halted, cause := s.st.Halted()
	// `build` is here rather than on its own endpoint because health is the
	// one thing every page already asks, on a timer and on every reconnect.
	body := map[string]any{"ok": !halted, "halted": halted, "build": s.boardID(), "go": runtime.Version()}
	// The room's code fingerprint and commit, beside `build`, so the hub can tell a board-only difference from a code one.
	if CodeID != "" {
		body["code"] = CodeID
	}
	if c := RunningCommit(); c != "" {
		body["commit"] = c
	}
	if halted {
		body["cause"] = fmt.Sprint(cause)
	}
	// Here for the same reason `build` is: this is the one thing every page
	// already asks, on a timer and on every reconnect, and a restart is
	// exactly when a page is reconnecting. See internal/daemon/settling.go.
	if s.Settling != nil && s.Settling() {
		body["settling"] = true
	}
	if s.LoginNeeded != nil {
		if l := s.LoginNeeded(); l != nil {
			body["login_needed"] = l
		}
	}
	if s.ToolchainMissing != nil {
		if tc := s.ToolchainMissing(); tc != nil {
			body["toolchain_missing"] = tc
		}
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) roomDisk(w http.ResponseWriter, r *http.Request) {
	if s.DiskWatch == nil {
		writeJSON(w, http.StatusOK, map[string]any{"level": "ok", "drives": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, s.DiskWatch())
}

func (s *Server) roomHost(w http.ResponseWriter, r *http.Request) {
	if s.HostWatch == nil {
		writeJSON(w, http.StatusOK, map[string]any{"flags": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, s.HostWatch())
}

// roomStats is the first paint of the rooms dashboard: exactly the last
// `room-stats` event, never sampled here.
func (s *Server) roomStats(w http.ResponseWriter, r *http.Request) {
	var b []byte
	if s.RoomStats != nil {
		b = s.RoomStats()
	}
	if b == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("no room stats sampled yet"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

// view is a task shaped for a client: observed values already resolved against
// overrides, plus the derived ages the board renders.
type view struct {
	*store.Task
	DisplayTitle string `json:"display_title"`
	// LauncherID is the BARE id of the card on this room that launched this one, computed by
	// store.LauncherID and never stored. Absent for an operator launch, an unlaunched session and a
	// launcher on another room (spawned_by keeps `name@room`). The hub's aggregate list tags only `id`, so this
	// goes through BARE and a client pairs it with the row's `room`. A remembered (offline) card is served
	// from the cached stored row and has none.
	LauncherID string `json:"launcher_id,omitempty"`
	// DisplayRepo is the repo a client should render: an override, else what
	// the launcher recorded, else a guess read off the worktree path.
	//
	// Beside `display_title` and resolved the same way, rather than replacing
	// `repo`. A client that wants to know whether atrium was TOLD the repo
	// still asks `repo`, which is the difference between what is known and
	// what is shown. See store.DisplayRepo.
	DisplayRepo string `json:"display_repo"`
	IdleSeconds int64  `json:"idle_seconds"`
	WaitSeconds int64  `json:"wait_seconds"`
	// Observed marks a session atrium is only watching. The board uses it to
	// offer resume rather than a prompt box, and to stay quiet about it.
	Observed bool `json:"observed"`
	// Supervised marks a runner atrium owns and can therefore attach to. A
	// window mode launch is not supervised, so offering attach on it would be
	// a button that cannot work.
	Supervised bool `json:"supervised"`
	// Starting marks a card atrium is launching whose runner is not up yet. The board draws it as starting, not as
	// joined from a terminal atrium does not hold.
	Starting bool `json:"starting,omitempty"`
	// Revive marks a card a failure killed: it had a runner, has none, and nobody closed, paused or parked it. The
	// room starts it again on its next start, and the switcher offers it now. See daemon/reopen.go.
	Revive bool `json:"revive,omitempty"`
	// Shell marks a card that already has a plain shell open beside its runner,
	// so the board can offer to go to it rather than to open a second one.
	//
	// Asked every time rather than remembered in the page. A shell outlives a
	// reload and is closed by an idle sweep the browser knows nothing about, so
	// a board keeping its own list would be wrong within the hour.
	Shell bool `json:"shell,omitempty"`
	// Activity is what the runner is doing right now, as opposed to what it
	// needs. Absent when atrium has heard nothing recently, which is the case
	// for a runner with no hooks and after a daemon restart. See
	// docs/runtime/activity-design.md.
	Activity any `json:"activity,omitempty"`
	// Telemetry is how much context the session has burned and how close its
	// account is to a limit, as its statusline last reported. Absent for a
	// runner whose statusline does not post, which is every runner until one
	// is wired up. See docs/runtime/statusline-telemetry.md.
	//
	// Its own field rather than part of Activity: the two expire on different
	// clocks, and a session that has been idle for twenty minutes has no
	// activity worth drawing and a context figure that still decides whether
	// you resume it.
	Telemetry any `json:"telemetry,omitempty"`
	// Escalation is an agent-launched card that is stuck: it stopped without
	// reporting, or one tool call has run too long. Its `count` steps up on the
	// operator's backoff and the board rings each time it does. Absent when
	// the card is fine. See docs/runtime/a2a-reliability-design.md.
	Escalation any `json:"escalation,omitempty"`
	// Budget is an agent-launched card that has spent past the worker budget: what it has spent and the line it
	// crossed, in dollars at list price. Absent when the budget is off or the card is under it. A report, never an
	// action. See internal/daemon/workerpolicy.go.
	Budget any `json:"budget,omitempty"`
	// RestartWake is the prompt waiting to be typed in once this card's runner
	// is back after a restart. Absent when there is none. See
	// docs/runtime/restart-wake.md.
	RestartWake any `json:"restart_wake,omitempty"`
	// Held is the room deploy hold this card is held by: kind, by, since. Absent
	// when it is not held. The board draws it as a badge, never a column.
	Held any `json:"held,omitempty"`
	// NewContext is the card's capture, clear and wake sequence: the step it is
	// on, or why it stopped. Absent when none is under way. See
	// internal/daemon/newcontext.go.
	NewContext any `json:"new_context,omitempty"`
	// Keepalive is the card's cache keep-alive switch and its current idle
	// stretch. Absent on a card with no switch, which is every card that is
	// not Claude. See docs/runtime/cache-keepalive-design.md.
	Keepalive any `json:"keepalive,omitempty"`
	// ContextSize is the card's context in tokens, read from its transcript
	// and never stored, and whether it is past the threshold. Absent on a card
	// that is not Claude or has no transcript yet. See docs/runtime/activity-design.md.
	ContextSize any `json:"context_size,omitempty"`
	// Mem is what the card's processes hold in bytes, from the pty host's job objects or cgroups. Absent with
	// pty_host off.
	Mem int64 `json:"mem,omitempty"`
	// Autocompact is the limit atrium holds the card to and the compaction window its
	// runner is started with, both in thousands of tokens. Absent for a runner that
	// takes no such flag. Worked out by the daemon, never stored.
	Autocompact any `json:"autocompact,omitempty"`
	// OutputAt is when the card's transcript last gained an assistant reply with
	// text, mid-turn too, RFC3339. The phone re-reads the card's replies when it
	// moves. Absent when not known: not Claude, no transcript, or not read since
	// the daemon started. Never stored. See internal/daemon/outputat.go.
	OutputAt string `json:"output_at,omitempty"`
	// HeldNotices is how many notices held on this card it has not read, and
	// OldestHeldAt is when the oldest was held, RFC3339. Only a card that holds its
	// notices carries them, and only while there are some. A read is an
	// `atrium task --notices` by the card itself. See internal/daemon/a2a.go.
	HeldNotices int `json:"held_notices,omitempty"`
	// Owed is how many workers owe this card an answer (the row's `ðŸ“¬ N owed`), OwedSince when the
	// oldest opened, and OwedNoLauncher that an item on this row is its own, with no launcher to
	// keep it. Open items only: reading the notices does not change them.
	Owed           int    `json:"owed,omitempty"`
	OwedSince      string `json:"owed_since,omitempty"`
	OwedNoLauncher bool   `json:"owed_no_launcher,omitempty"`
	OldestHeldAt   string `json:"oldest_held_at,omitempty"`
	// AsksOpen is how many questions this card has outstanding.
	//
	// `Task.Ask` is the OLDEST of them and is what the row draws. That was the
	// whole card until an ask became a row, and it is still the right thing to
	// show first, but on its own it says a card has one question when it may
	// have six. The bug this replaces was a second question DESTROYING the
	// first; drawing one of several without saying so would be the same lie
	// told more quietly.
	//
	// Counted for the whole list in one query rather than per card, the way
	// `UndeliveredCounts` already does for messages. Absent when it is one or
	// zero, because the row says that much by drawing the ask or not.
	AsksOpen int `json:"asks_open,omitempty"`
	// MessagesUndelivered is how many says to this card have been accepted and not yet read by it. They are kept on
	// the card until it next runs. Absent at zero. See docs/changes/r-nothing-gets-lost.md.
	MessagesUndelivered int `json:"messages_undelivered,omitempty"`
	// DiskBytes is what the card's live inventory measured last: its worktree, its directories and its review's run
	// folder. Absent until something was measured. See resources.go.
	DiskBytes int64 `json:"disk_bytes,omitempty"`
	// RepliesOwed is how many says to this card asked for a reply that has not
	// come. Absent at zero. Task JSON only, no chip. See docs/runtime/say-lifecycle-design.md.
	RepliesOwed int `json:"replies_owed,omitempty"`
	// Seen is whether the operator has seen this card's latest turn, and the
	// Open Questions that turn left that nobody has answered. Absent on a card
	// no turn has ever ended on. Durable, unlike Activity. See
	// docs/runtime/seen-design.md.
	Seen *store.SeenView `json:"seen,omitempty"`
	// Mercurius says which server a lean card got under the key `mercurius`
	// when lean_worker_gateway is set: "mercurius: mercurius-worker" or
	// "mercurius: mercurius (wide)". Absent when the setting is off.
	Mercurius string `json:"mercurius,omitempty"`
	// Merged is the chip's data: the branch this worker's merge covered, when it
	// will be culled, and who held it. Absent on a card that is neither marked
	// nor held. Durable.
	// Embedded, so the fields sit flat on the card: cull_at, cull_into, cull_held.
	*store.MergedView
	// LandedKept is why a card whose work landed has not been reclaimed: a tag, a hold, a question, uncommitted changes.
	LandedKept any `json:"landed_kept,omitempty"`
	// Scratch is the folder the room tells this card to put throwaway files in: the one atrium made, else where the room's
	// scratch_root would put it. Absent when the room has no scratch root.
	Scratch string `json:"scratch,omitempty"`
	// Row is always 1. It tells the board this payload is a whole list row, so a
	// "task" event can be upserted without a re-fetch. Never omitted.
	Row int `json:"row"`
}

// IsSupervised reports whether atrium owns this task's runner. Supplied by the
// daemon, since the supervisor lives there.
var IsSupervised func(taskID string) bool

// IsStarting reports whether atrium is still launching this task's runner. Supplied by the daemon.
var IsStarting func(taskID string) bool

// HasShell reports whether this task has a plain shell open beside its runner.
// Supplied by the daemon for the same reason.
var HasShell func(taskID string) bool

// LiveRings counts runner and shell scrollback rings, supplied by the daemon.
// Multiply by the per-ring setting to report total capacity; each companion
// shell allocates its own ring.
var LiveRings func() (runners, shells int)

// CloseShellFor ends a card's shell, called as the card is deleted.
var CloseShellFor func(taskID string)

// ActivityOf returns a task's live activity, or nil. Supplied by the daemon,
// since the activity is held in memory there rather than in the store.
var ActivityOf func(taskID string) any

// TelemetryOf returns a task's last statusline figure, or nil. Supplied by the
// daemon for the same reason: it is held in memory there and never stored.
var TelemetryOf func(taskID string) any

// EscalationOf returns an agent-launched card's escalation, or nil. Supplied
// by the daemon, which works it out on the reaper's tick and holds it in
// memory. See internal/daemon/a2a.go.
var EscalationOf func(taskID string) any

// MemOf returns what a card's processes hold in bytes, or 0. Supplied by the daemon, from the pty host.
var MemOf func(taskID string) int64

// BudgetOf returns a card's crossed worker budget, or nil. Supplied by the daemon, which holds it in memory.
var BudgetOf func(taskID string) any

// RestartWakeOf returns a card's after-restart wake, or nil. Supplied by the
// daemon, which mirrors the store's rows in memory so this is no query per card.
var RestartWakeOf func(taskID string) any

// HeldOf returns the room deploy hold a card is held by, or nil. Supplied by the
// daemon, read from memory.
var HeldOf func(taskID string) any

// LandedKeptOf is why a card whose work landed is still here, or nil. Supplied by the daemon.
var LandedKeptOf func(taskID string) any

// NewContextOf returns a card's new-context sequence, or nil. Supplied by the
// daemon, which holds it in memory.
var NewContextOf func(taskID string) any

// KeepaliveOf returns a card's cache keep-alive view, or nil. Supplied by the
// daemon.
var KeepaliveOf func(taskID string) any

// KeepaliveOfTask is KeepaliveOf for a caller that holds the row, so the list does not read it again per card.
var KeepaliveOfTask func(t *store.Task) any

// OutputAtOf returns when a card's transcript last gained a reply, RFC3339, or
// "". Supplied by the daemon, which holds it in memory.
var OutputAtOf func(taskID string) string

// HeldNoticesOf returns how many held notices a card has not read and when the oldest was
// held, RFC3339. Supplied by the daemon, which knows which cards hold their notices.
var HeldNoticesOf func(t *store.Task) (int, string)

// OwedOf is how many open owed items a card keeps, when the oldest opened, and whether one is
// an orphan kept on the worker's own row. See internal/daemon/owed.go.
var OwedOf func(t *store.Task) (int, string, bool)

func (s *Server) toView(t *store.Task) view {
	v := view{
		Task:         t,
		Row:          1,
		DisplayTitle: t.DisplayTitle(),
		DisplayRepo:  t.DisplayRepo(),
		IdleSeconds:  int64(time.Since(t.LastActivityAt).Seconds()),
		Observed:     t.Observed(),
	}
	if sup := s.supervised(); sup != nil {
		v.Supervised = sup(t.ID)
	}
	if IsStarting != nil && !v.Supervised {
		v.Starting = IsStarting(t.ID)
	}
	if HasShell != nil {
		v.Shell = HasShell(t.ID)
	}
	if ActivityOf != nil {
		v.Activity = ActivityOf(t.ID)
	}
	if TelemetryOf != nil {
		v.Telemetry = TelemetryOf(t.ID)
	}
	if EscalationOf != nil {
		v.Escalation = EscalationOf(t.ID)
	}
	if BudgetOf != nil {
		v.Budget = BudgetOf(t.ID)
	}
	if RestartWakeOf != nil {
		v.RestartWake = RestartWakeOf(t.ID)
	}
	if HeldOf != nil {
		v.Held = HeldOf(t.ID)
	}
	if LandedKeptOf != nil {
		v.LandedKept = LandedKeptOf(t.ID)
	}
	if NewContextOf != nil {
		v.NewContext = NewContextOf(t.ID)
	}
	if KeepaliveOfTask != nil {
		v.Keepalive = KeepaliveOfTask(t)
	} else if KeepaliveOf != nil {
		v.Keepalive = KeepaliveOf(t.ID)
	}
	if ContextSizeOf != nil {
		v.ContextSize = ContextSizeOf(t.ID)
	}
	if MemOf != nil {
		v.Mem = MemOf(t.ID)
	}
	if AutocompactOf != nil {
		v.Autocompact = AutocompactOf(t)
	}
	if OutputAtOf != nil {
		v.OutputAt = OutputAtOf(t.ID)
	}
	if held := s.heldNotices(); held != nil {
		v.HeldNotices, v.OldestHeldAt = held(t)
	}
	if owed := s.owed(); owed != nil {
		v.Owed, v.OwedSince, v.OwedNoLauncher = owed(t)
	}
	v.Scratch = s.scratchOf(t)
	if t.WaitingSince != nil {
		v.WaitSeconds = int64(time.Since(*t.WaitingSince).Seconds())
	}
	return v
}

func (s *Server) toViews(ts []*store.Task) []view {
	out := make([]view, 0, len(ts))
	s.st.Memoized(func() {
		for _, t := range ts {
			out = append(out, s.toView(t))
		}
	})
	return out
}

// withAskCounts stamps how many questions each card has outstanding.
//
// ONE QUERY FOR THE WHOLE LIST. The alternative is asking per card, which is
// the N+1 this board already avoids for undelivered messages, and the list is
// drawn on every event.
//
// A failure here is swallowed on purpose. The count is a decoration on a row
// whose ask is already drawn from the card itself, so a board that cannot say
// "and two more" is worth serving; a board that answers 500 because a count
// query failed is not.
func (s *Server) withAskCounts(vs []view) []view {
	if live, err := s.st.LiveCards(); err == nil && len(live) > 0 {
		was := make(map[string]bool, len(live))
		for _, id := range live {
			was[id] = true
		}
		for i := range vs {
			t := vs[i].Task
			vs[i].Revive = t != nil && was[t.ID] && !vs[i].Supervised && !vs[i].Starting &&
				t.Status != store.StatusPaused && t.ParkedAt == nil && !t.Throwaway
		}
	}
	if disk, err := s.st.CardDisk(); err == nil && len(disk) > 0 {
		for i := range vs {
			if vs[i].Task != nil {
				vs[i].DiskBytes = disk[vs[i].Task.ID]
			}
		}
	}
	if owed, err := s.st.RepliesOwed(); err == nil {
		for i := range vs {
			if vs[i].Task != nil {
				vs[i].RepliesOwed = owed[vs[i].Task.ID]
			}
		}
	}
	if und, err := s.st.UndeliveredCounts(); err == nil {
		for i := range vs {
			if vs[i].Task != nil {
				vs[i].MessagesUndelivered = und[vs[i].Task.ID]
			}
		}
	}
	counts, err := s.st.OpenAskCounts()
	if err != nil {
		return s.withSeen(vs)
	}
	for i := range vs {
		if vs[i].Task != nil {
			vs[i].AsksOpen = counts[vs[i].Task.ID]
		}
	}
	return s.withSeen(vs)
}

// taskEvent builds the row /v1/tasks would return for this one card, with one
// card's worth of queries. A failed decoration query is swallowed, as in
// withAskCounts.
func (s *Server) taskEvent(t *store.Task) view {
	v := s.toView(t)
	v.LauncherID = s.st.LauncherID(t)
	v.Mercurius = store.MercuriusFor(t.Tags, s.st.LeanWorkerGateway())
	if n, err := s.st.RepliesOwedFor(t.ID); err == nil {
		v.RepliesOwed = n
	}
	if n, err := s.st.OpenAskCount(t.ID); err == nil {
		v.AsksOpen = n
	}
	if n, err := s.st.UndeliveredCount(t.ID); err == nil {
		v.MessagesUndelivered = n
	}
	if sn, err := s.st.GetSeen(t.ID); err == nil {
		v.Seen = sn.View()
	}
	if mv, err := s.st.MergedViewFor(t.ID); err == nil {
		v.MergedView = mv
	}
	v.DiskBytes = s.cardDisk(t.ID)
	return v
}

// PublishTask broadcasts a "task" event carrying the same row a /v1/tasks
// list holds for the card, so the board can upsert it without a re-fetch.
// Every "task" broadcast goes through here.
//
// It does not run the queries: it marks the card pending and returns. A mark
// already standing for the card (taskCoalesce) absorbs the call, and the send
// reads the card then, so the event always carries the latest state and a
// burst costs one card's worth of queries per window. See flushTask.
func (s *Server) PublishTask(t *store.Task) {
	if t == nil {
		return
	}
	id := t.ID
	s.pend.mark(id, func() { s.flushTask(id) })
}

// taskCoalesce is the window a card's "task" events are folded into.
const taskCoalesce = 200 * time.Millisecond

// taskPending is one timer per card with an event waiting to go.
type taskPending struct {
	mu     sync.Mutex
	timers map[string]*time.Timer
	closed bool
	// send serialises the read and the broadcast, so a later flush for a
	// card can never overtake an earlier one and put older state on the wire.
	send sync.Mutex
}

func (p *taskPending) mark(id string, fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if _, ok := p.timers[id]; ok {
		return
	}
	if p.timers == nil {
		p.timers = map[string]*time.Timer{}
	}
	p.timers[id] = time.AfterFunc(taskCoalesce, fn)
}

// take clears the mark, so a publish from here on schedules a fresh send. It
// reports false once the server has closed.
func (p *taskPending) take(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	delete(p.timers, id)
	return true
}

func (p *taskPending) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for id, t := range p.timers {
		t.Stop()
		delete(p.timers, id)
	}
}

// flushTask sends the card's "task" event from the row as it is now. A card
// that is gone (deleted between the publish and the send) sends nothing: its
// "task-removed" is the event for that, and a task event here would put it back
// on the board. A halted store sends nothing either, quietly, since every
// call fails the same way.
func (s *Server) flushTask(id string) {
	if !s.pend.take(id) {
		return
	}
	s.pend.send.Lock()
	defer s.pend.send.Unlock()
	t, err := s.st.Get(id)
	if err != nil {
		return
	}
	s.Broadcast("task", s.taskEvent(t))
}

// withSeen stamps each card's seen state, for the whole list in one query and
// swallowing a failure for the same reason `withAskCounts` does: it decorates
// a row that is worth serving without it.
func (s *Server) withSeen(vs []view) []view {
	// One SELECT for a list, the per-card resolve for a single row.
	var launchers map[string]string
	if len(vs) > 1 {
		launchers = s.st.LauncherIDs()
	}
	for i := range vs {
		if vs[i].Task == nil {
			continue
		}
		if launchers != nil {
			vs[i].LauncherID = launchers[vs[i].Task.ID]
		} else {
			vs[i].LauncherID = s.st.LauncherID(vs[i].Task)
		}
	}
	if gw := s.st.LeanWorkerGateway(); gw != "" {
		for i := range vs {
			if vs[i].Task != nil {
				vs[i].Mercurius = store.MercuriusFor(vs[i].Task.Tags, gw)
			}
		}
	}
	if marks, err := s.st.MergedViews(); err == nil {
		for i := range vs {
			if vs[i].Task != nil {
				vs[i].MergedView = marks[vs[i].Task.ID]
			}
		}
	}
	all, err := s.st.SeenAll()
	if err != nil {
		return vs
	}
	for i := range vs {
		if vs[i].Task != nil {
			vs[i].Seen = all[vs[i].Task.ID].View()
		}
	}
	return vs
}

// markSeen is the board saying a window showed this card's terminal to
// somebody. The rule for when it may say so is the board's, because only a
// browser knows whether its window is in front. See docs/runtime/seen-design.md.
//
// `turn_ended_at` is the turn the board was showing. One older than the stored
// turn marks nothing, and the answer carries `stale` and the current state so
// the board can start over on the newer turn.
func (s *Server) markSeen(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		TurnEndedAt *time.Time `json:"turn_ended_at"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&body); err != nil && err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that is not a seen report: " + err.Error()})
		return
	}
	t, err := s.st.Get(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	changed, err := s.st.MarkSeen(t.ID, store.SeenViewed, body.TurnEndedAt)
	if err != nil {
		s.fail(w, err)
		return
	}
	cur, err := s.st.GetSeen(t.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if changed {
		s.PublishTask(t)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"seen": cur.View(), "changed": changed, "stale": !changed && cur.Unseen(),
	})
}

// dismissQuestions is the operator clicking `? N`: the set they were shown is
// answered without a reply. `questions_at` names that set, so a stale render
// cannot dismiss newer questions, and `stale` says that is what happened.
func (s *Server) dismissQuestions(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		QuestionsAt *time.Time `json:"questions_at"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&body); err != nil || body.QuestionsAt == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "questions_at is required and must be a time"})
		return
	}
	t, err := s.st.Get(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, NotOnRoom(id, s.Room))
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	dismissed, stale, err := s.st.DismissQuestions(t.ID, *body.QuestionsAt)
	if err != nil {
		s.fail(w, err)
		return
	}
	if dismissed {
		s.PublishTask(t)
	}
	writeJSON(w, http.StatusOK, map[string]any{"dismissed": dismissed, "stale": stale})
}

// skippedFiled is the board saying it filed the card's skipped note to the backlog, and under which id.
func (s *Server) skippedFiled(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Item string `json:"item"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&body); err != nil || strings.TrimSpace(body.Item) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "item is required"})
		return
	}
	t, err := s.st.Get(r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, NotOnRoom(r.PathValue("id"), s.Room))
		return
	}
	if err == nil {
		err = s.st.SetSkippedFiled(t.ID, strings.TrimSpace(body.Item))
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if t, err = s.st.Get(t.ID); err == nil {
		s.PublishTask(t)
	}
	writeJSON(w, http.StatusOK, map[string]string{"item": strings.TrimSpace(body.Item)})
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	var statuses []string
	if raw := r.URL.Query().Get("status"); raw != "" {
		statuses = strings.Split(raw, ",")
	}
	// ?name= is the one card a handle, alias or id means, as a list of one (or none), for a caller that
	// wants a single card's tags and not the whole board. The row is the thinner one a single GET
	// gives (no per-list decorations beyond asks, seen and launcher_id), not the list's. A room older than this ignores it and answers
	// the whole list, which a caller then matches itself.
	if name := strings.TrimSpace(r.URL.Query().Get("name")); name != "" {
		one := []*store.Task{}
		if t := s.st.LocalCard(name); t != nil {
			one = append(one, t)
		}
		writeJSON(w, http.StatusOK, map[string]any{"tasks": s.withAskCounts(s.toViews(one))})
		return
	}
	tasks, err := s.st.List(statuses...)
	if err != nil {
		s.fail(w, err)
		return
	}
	// launch_cmd was three quarters of the hub's list (b-hub-tasks-4mb-slow). The card details read it from GET one.
	for _, t := range tasks {
		t.LaunchCmd = nil
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": s.withAskCounts(s.toViews(tasks))})
}

func (s *Server) waiting(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.st.Waiting()
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": s.withAskCounts(s.toViews(tasks))})
}

// listAsks answers with the questions a card is still waiting on.
//
// Open ones only. The answered ones are in the event log, which is where a
// history belongs; a dialog listing forty settled questions above the one that
// matters is worse than not listing them.
func (s *Server) listAsks(w http.ResponseWriter, r *http.Request) {
	asks, err := s.st.OpenAsks(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if asks == nil {
		asks = []*store.Ask{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"asks": asks})
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	v := s.withSeen([]view{s.toView(t)})[0]
	v.DiskBytes = s.cardDisk(t.ID)
	writeJSON(w, http.StatusOK, v)
}

// autoModeReason answers a request already waiting when auto mode is switched
// on. Named, because "approved" alone does not separate a human clicking from a
// mode change sweeping the queue.
const autoModeReason = "auto mode was switched on, so this was approved without being asked"

type patchBody struct {
	Status *string `json:"status"`
	Why    *string `json:"why"`
	// Alias is the short name to mention the card by, and "" clears it. A
	// pointer, so leaving it out leaves it alone. See store/alias.go.
	Alias     *string           `json:"alias"`
	Rank      *float64          `json:"rank"`
	Overrides map[string]string `json:"overrides"`
	// AutoApprove turns auto mode on or off for this session.
	AutoApprove *bool `json:"auto_approve"`
	// AutoMinutes is how long to leave it on. Zero or absent means no
	// deadline, which is what this did before deadlines existed.
	AutoMinutes int `json:"auto_minutes"`
	// PeerTyping is whether another session's message goes into this card's
	// terminal or only into its queue. A pointer, so leaving it out is not the
	// same as turning it off.
	PeerTyping *bool `json:"peer_typing"`
	// Tags is the whole set, not an addition. A pointer to a slice so that
	// clearing every tag is distinguishable from not mentioning them.
	Tags *[]string `json:"tags"`
	// Pinned keeps a card at the top of every list and in the terminal
	// switcher whether it is running or not.
	Pinned *bool `json:"pinned"`
	// Theme names the terminal palette. Empty means the board picks one from
	// the project, so clearing it is a meaningful value rather than an
	// omission.
	Theme *string `json:"theme"`
	// Sound names the tone this card rings with. Empty means the board-wide
	// default for whichever kind of alert fired, so clearing it is a
	// meaningful value rather than an omission.
	Sound *string `json:"sound"`
	// Icon is the mark this card wears on a desktop notification. Empty means
	// the atrium mark, so clearing it is a meaningful value rather than an
	// omission, the same as the two above.
	Icon *string `json:"icon"`
	// Where this work came from. Not pointers, because SetOrigin already
	// treats an empty string as "not mentioned": these three are only ever
	// filled in, and unlinking a card from the ticket it came from is not a
	// thing anybody has wanted.
	Source     string `json:"source"`
	ExternalID string `json:"external_id"`
	URL        string `json:"url"`
	// Prompt is the instruction an offered card carries. A pointer, because
	// clearing it is a decision: a source's default wording is a guess by
	// something that has never read the ticket, and deleting it is a
	// reasonable edit.
	Prompt *string `json:"prompt"`
	// Recap is what the session said it did. Editable, because deciding an
	// account was wrong is the operator's call and read-only text somebody
	// disagrees with is worse than no text. A pointer, so clearing it is a
	// decision rather than an omission.
	Recap *string `json:"recap"`
	// Note is the card's scratch pad. A pointer, because clearing it is a
	// decision and it is also what sending does.
	Note *string `json:"note"`
	// AnswerDrafts is the unsent answers to the card's open questions. A pointer so "" clears them.
	AnswerDrafts *string `json:"answer_drafts"`
}

func (s *Server) patchTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body patchBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if body.Status != nil {
		norm := store.NormalizeStatus(*body.Status)
		body.Status = &norm
	}
	// One read up front so the ordering log lines below can say oldâ†’new, and
	// so a card this room does not hold is a 404 that says so, not the store's
	// "sql: no rows" from whichever write below tried first.
	before, err := s.st.Get(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, NotOnRoom(id, s.Room))
		return
	}
	logOrderPatch(id, before, &body)
	canceled := 0
	// Whether resuming started the runner again, and why not when it did not.
	// Returned to the caller so the board can say so rather than leaving the
	// operator to notice nothing happened.
	resumed := false
	resumeNote := ""
	if body.Status != nil {
		// Answer anything outstanding before the card moves. A request left
		// pending on a card that is no longer waiting keeps its agent frozen
		// and stays in the queue to be approved later against a situation the
		// operator has already walked away from.
		if *body.Status != store.StatusNeedsPermission && s.CancelPending != nil {
			reason := fmt.Sprintf("the operator moved this task to %s in atrium", *body.Status)
			if *body.Status == store.StatusPaused {
				reason = "this task was paused in atrium. resume it to answer requests from it."
			}
			n, err := s.CancelPending(id, reason)
			if err != nil {
				s.fail(w, err)
				return
			}
			canceled = n
		}
		// Shelving stops the runner. The card, its history and its resume id
		// stay, so resuming starts the same conversation again. Before the
		// status changes, or the runner's own exit would race it and land the
		// card in dead.
		if *body.Status == store.StatusPaused && s.Shelve != nil {
			if err := s.Shelve(id); err != nil {
				s.fail(w, err)
				return
			}
		}

		was, _ := s.st.Get(id)
		if err := s.st.SetStatus(id, *body.Status); err != nil {
			s.fail(w, err)
			return
		}
		// A card paused by hand is paused, not dormant, and the board reads dormant off parked_at alone.
		if *body.Status == store.StatusPaused && before.ParkedAt != nil {
			if _, err := s.st.Unpark(id, "pause"); err != nil {
				s.fail(w, err)
				return
			}
		}

		// Coming back off the shelf starts the runner again. After the status
		// change, so a relaunch that fails leaves the card where the operator
		// asked for it rather than stuck in paused.
		if was != nil && was.Status == store.StatusPaused &&
			*body.Status != store.StatusPaused && s.Unshelve != nil {
			started, why, err := s.Unshelve(id)
			if err != nil {
				s.fail(w, err)
				return
			}
			resumed, resumeNote = started, why
		}
	}
	if body.Why != nil {
		if err := s.st.SetWhy(id, *body.Why); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Alias != nil {
		// A bad shape is the caller's to fix, and a clash names who holds it,
		// so neither is a server error.
		if err := store.ValidAlias(store.NormalizeAlias(*body.Alias)); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.SetAlias(id, *body.Alias); err != nil {
			var taken *store.AliasTakenError
			if errors.As(err, &taken) {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error": err.Error(), "holder": taken.Holder.ID,
				})
				return
			}
			s.fail(w, err)
			return
		}
	}
	if body.Rank != nil {
		if err := s.st.SetRank(id, *body.Rank); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Tags != nil {
		if err := s.st.SetTags(id, *body.Tags); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Pinned != nil {
		if err := s.st.SetPinned(id, *body.Pinned); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Theme != nil {
		if err := s.st.SetTheme(id, *body.Theme); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Sound != nil {
		if err := s.st.SetSound(id, *body.Sound); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Icon != nil {
		if err := s.st.SetIcon(id, *body.Icon); err != nil {
			s.fail(w, err)
			return
		}
	}
	if err := s.st.SetOrigin(id, body.Source, body.ExternalID, body.URL); err != nil {
		s.fail(w, err)
		return
	}
	if body.Prompt != nil {
		if err := s.st.SetPrompt(id, *body.Prompt); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Recap != nil {
		if err := s.st.SetRecap(id, *body.Recap); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Note != nil {
		if err := s.st.SetNote(id, *body.Note); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.AnswerDrafts != nil {
		if err := s.st.SetAnswerDrafts(id, *body.AnswerDrafts); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if body.AutoApprove != nil {
		if body.AutoMinutes < 0 || body.AutoMinutes > maxAutoMinutes {
			writeErr(w, http.StatusBadRequest, fmt.Errorf(
				"auto mode can be left on for up to %d minutes, or with no deadline at all",
				maxAutoMinutes))
			return
		}
		var until *time.Time
		if *body.AutoApprove && body.AutoMinutes > 0 {
			t := time.Now().UTC().Add(time.Duration(body.AutoMinutes) * time.Minute)
			until = &t
		}
		if err := s.st.SetAutoApproveUntil(id, *body.AutoApprove, until); err != nil {
			s.fail(w, err)
			return
		}
		// Turning it on has to answer what is already waiting, or the session
		// stays frozen behind a question nobody will now be asked.
		if *body.AutoApprove && s.Decide != nil {
			pending, err := s.st.PendingForTask(id)
			if err != nil {
				s.fail(w, err)
				return
			}
			for _, p := range pending {
				if _, err := s.Decide(p.ID, "approve", autoModeReason, ""); err != nil {
					s.fail(w, err)
					return
				}
			}
		}
	}
	if body.PeerTyping != nil {
		if err := s.st.SetPeerTyping(id, *body.PeerTyping); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Overrides != nil {
		if v, ok := body.Overrides[OverrideContextLimitK]; ok {
			clean, err := store.CheckContextLimitText(v)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			// Refused, not capped, so a number typed in is never quietly not the number in force. A limit the
			// runner would compact before is a cycle that never gets to run.
			if k, _ := strconv.Atoi(clean); k > 0 && before != nil {
				if c := runnerCeilingK(s.compactAtK(), before); c > 0 && k > c {
					writeErr(w, http.StatusBadRequest, fmt.Errorf("context_limit_k %dk is above this card's ceiling of %dk: "+
						"its runner compacts on its own at %dk, so atrium has to cycle it first. use %dk or less, or empty "+
						"for the hub's limit", k, c, s.compactAtK()(before), c))
					return
				}
			}
			body.Overrides[OverrideContextLimitK] = clean
		}
		if v, ok := body.Overrides[OverrideContextCycle]; ok {
			clean, err := store.CheckContextCycleText(v)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			body.Overrides[OverrideContextCycle] = clean
		}
		if v, ok := body.Overrides[OverrideColdHandoff]; ok {
			clean, err := store.CheckContextCycleText(v)
			if err != nil {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("cold_handoff is off, or empty for on, not %q", v))
				return
			}
			body.Overrides[OverrideColdHandoff] = clean
		}
		if err := s.st.SetOverrides(id, body.Overrides); err != nil {
			s.fail(w, err)
			return
		}
		// A card renamed `saorch: ...` and wearing no alias takes `@saorch`,
		// the way a launch titled so would have. See store.GiveDefaultAlias.
		if title, ok := body.Overrides["title"]; ok && body.Alias == nil {
			if _, err := s.st.GiveDefaultAlias(id, title); err != nil {
				s.fail(w, err)
				return
			}
		}
	}
	t, err := s.st.Get(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.PublishTask(t)
	out := s.toView(t)
	out.LauncherID = s.st.LauncherID(t)
	if canceled > 0 {
		s.Broadcast("permission", map[string]any{"canceled": canceled, "task": id})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"task": out, "canceled": canceled,
		"resumed": resumed, "resume_note": resumeNote,
	})
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// Before the card goes, not after. A pty holding the card's working
	// directory open once the card is gone is a process nothing on the board
	// accounts for, and on Windows it locks the directory against the removal
	// that is usually the next thing somebody does.
	//
	// The daemon's own sweep catches the bulk paths, where there is no single
	// id to act on. This is here because the operator is watching this one.
	if CloseShellFor != nil {
		CloseShellFor(id)
	}
	// Deleted with its folder, or the folder outlives every record of it.
	if t, err := s.st.Get(id); err == nil && t.Throwaway && s.EndThrowaway != nil && !(s.supervised() != nil && s.supervised()(id)) {
		s.EndThrowaway(id)
		left, err := s.st.Get(id)
		if err != nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if left.Throwaway {
			writeErr(w, http.StatusConflict, errors.New("its temporary folder could not be deleted, so the card stays"))
			return
		}
	}
	// Under the send lock so a flush that read the card before the forget
	// cannot broadcast it after the removal and put it back on the board.
	s.pend.send.Lock()
	err := s.st.Forget(id)
	if err == nil {
		s.Broadcast("task-removed", map[string]string{"id": id})
	}
	s.pend.send.Unlock()
	if err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pinOrder writes the order of the pinned bucket, as the whole list.
//
// NOT A PATCH ON A CARD, which is what every other field on a card is. A
// position is a statement about the cards around it, so one card's new place
// is meaningless without theirs, and a patch per card would be a request per
// row for one drag. The list is the unit and the store writes it in a
// transaction, so a reorder either happened or did not.
//
// Ids nobody recognises are the store's problem rather than this handler's,
// and it ignores them. A card unpinned in another tab between the drag and the
// drop is the ordinary case, not an error worth refusing a reorder over.
// logOrderPatch prints one line for each ordering-relevant field a PATCH is
// about to write, tagged so the operator can grep for the whole story of a
// hand-placed order from the hub log. `before` may be nil when the id is
// unknown; the log line still records what was asked for.
func logOrderPatch(id string, before *store.Task, body *patchBody) {
	if body.Rank != nil {
		was := "?"
		if before != nil {
			was = fmt.Sprintf("%v", before.Rank)
		}
		log.Printf("[atrium api order] rank id=%s %s -> %v", id, was, logLine(*body.Rank))
	}
	if body.Pinned != nil {
		was := "?"
		if before != nil {
			was = fmt.Sprintf("%t", before.Pinned)
		}
		log.Printf("[atrium api order] pinned id=%s %s -> %s", id, was, logLine(*body.Pinned))
	}
	if body.Tags != nil {
		var was []string
		if before != nil {
			was = before.Tags
		}
		log.Printf("[atrium api order] tags id=%s %v -> %v", id, was, logLine(*body.Tags))
	}
	if body.Status != nil {
		was := "?"
		if before != nil {
			was = before.Status
		}
		log.Printf("[atrium api order] status id=%s %s -> %s", id, was, logLine(*body.Status))
	}
}

func (s *Server) pinOrder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	// The aggregate board addresses a card as `room~id`. The hub proxy rewrites
	// that in the request PATH, but these ids ride in the BODY, so they arrived
	// tagged, matched no row, and the drag wrote nothing. A card id is a uuid and
	// has no `~` of its own, so the first `~` is the tag join. This is a safety
	// net under the board's own untagging, the same one Launch carries.
	for i, id := range body.IDs {
		if j := strings.IndexByte(id, '~'); j > 0 {
			body.IDs[i] = id[j+1:]
		}
	}
	log.Printf("[atrium api order] pin-order write ids=%v", logLine(body.IDs))
	if err := s.st.SetPinOrder(body.IDs); err != nil {
		s.fail(w, err)
		return
	}
	// Every board says so, because the bucket is the same bucket in every tab
	// and a drag in one leaves the others showing an order that is no longer
	// true.
	s.Broadcast("tasks-changed", map[string]int{"pinned": len(body.IDs)})
	w.WriteHeader(http.StatusNoContent)
}

// pruneTasks clears out finished cards in one go. Done and dead only: a sweep
// never touches a paused card, however long it has sat there.
func (s *Server) pruneTasks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		// OlderThanHours defaults to now, meaning every finished card goes.
		OlderThanHours *float64 `json:"older_than_hours"`
		// Statuses narrows the sweep to one column. Empty means all prunable.
		Statuses []string `json:"statuses"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body)
	var age time.Duration
	if body.OlderThanHours != nil && *body.OlderThanHours > 0 {
		age = time.Duration(*body.OlderThanHours * float64(time.Hour))
	}
	n, err := s.st.Prune(age, body.Statuses...)
	if err != nil {
		s.fail(w, err)
		return
	}
	if n > 0 {
		s.Broadcast("tasks-pruned", map[string]int{"removed": n})
	}
	writeJSON(w, http.StatusOK, map[string]int{"removed": n})
}

func (s *Server) taskEvents(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := s.st.Events(r.PathValue("id"), limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	// rolled_off tells the board that older events left the db hot window, so it
	// can say history rolled off rather than present the window as the whole
	// history. False under the default, where nothing rolls off.
	rolledOff, err := s.st.HistoryRolledOff(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	// cold_only_kinds names the kinds this room writes to cold sinks and never to
	// the db, so the board can say those rows are missing rather than hide it.
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "rolled_off": rolledOff,
		"cold_only_kinds": s.st.ColdOnlyKinds()})
}

// noticesUnread is the list behind the held count on a card's row: who, what and when, oldest first. It reads and
// changes nothing. The board marks them read with noticesRead, through the `at` of the newest it showed.
func (s *Server) noticesUnread(w http.ResponseWriter, r *http.Request) {
	t, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	list, err := s.st.UnreadHeldNotices(t.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []store.HeldNotice{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"notices": list})
}

// noticesRead is a card saying it read the notices held on it, which is what an
// `atrium task --notices` by that card is. The count on its row drops and the
// board hears it. The body carries `through`, the `at` of the newest notice it was handed,
// and nothing newer than that is marked read.
func (s *Server) noticesRead(w http.ResponseWriter, r *http.Request) {
	t, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	var body struct {
		Through string `json:"through"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&body)
	changed, err := s.st.MarkNoticesRead(t.ID, body.Through)
	if err != nil {
		s.fail(w, err)
		return
	}
	if changed {
		s.PublishTask(t)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changed": changed})
}

// owedDismiss is a launcher closing the owed item a worker left on its card, which is what
// `atrium task --dismiss` is. Only the card the item is kept on can close it: the body
// names the worker, and an item kept elsewhere is left alone.
func (s *Server) owedDismiss(w http.ResponseWriter, r *http.Request) {
	t, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	var body struct {
		Worker string `json:"worker"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&body)
	it, err := s.st.OwedItemOf(strings.TrimSpace(body.Worker))
	if err != nil {
		s.fail(w, err)
		return
	}
	if it == nil || (it.Host != t.ID && it.Launcher != t.ID) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "closed": false})
		return
	}
	closed, err := s.st.CloseOwedItem(it.Worker)
	if err != nil {
		s.fail(w, err)
		return
	}
	if host, err := s.st.Get(it.Host); err == nil {
		s.PublishTask(host)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "closed": closed})
}

// reviewTask answers "what did this session actually do".
//
// The counterpart to auto mode: it folds repeats, groups by tool, and puts the
// decisions nobody saw at the top.
func (s *Server) reviewTask(w http.ResponseWriter, r *http.Request) {
	rev, err := s.st.ReviewTask(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

// permView is a request with the session that made it named.
//
// A permission carries a task id, which tells a reader nothing. With several
// sessions running, the same command means different things from the one
// working on the parser and the one deploying.
type permView struct {
	*store.Permission
	Agent    string `json:"agent"`
	Worktree string `json:"worktree,omitempty"`
	// Sound is the asking card's own tone, so an alert about one request can
	// ring as that agent without the board having to hold every task in memory
	// to look it up. The join is already being done here for the name.
	Sound string `json:"sound,omitempty"`
	// Icon rides along for the same reason and on the same join: a
	// notification about a blocked agent should carry that agent's mark, and
	// the alternative is the board holding every task in memory to look one up.
	Icon string `json:"icon,omitempty"`
}

// namePermissions attaches the asking session to each request.
//
// One pass over the tasks rather than a lookup per permission: the decisions
// log runs to hundreds of rows and this paints it.
func (s *Server) namePermissions(perms []*store.Permission) []permView {
	out := make([]permView, 0, len(perms))
	if len(perms) == 0 {
		return out
	}
	byID := map[string]*store.Task{}
	if tasks, err := s.st.List(); err == nil {
		for _, t := range tasks {
			byID[t.ID] = t
		}
	}
	for _, p := range perms {
		v := permView{Permission: p}
		if t := byID[p.TaskID]; t != nil {
			v.Agent = t.DisplayTitle()
			v.Worktree = t.Worktree
			v.Sound = t.Sound
			v.Icon = t.Icon
		}
		out = append(out, v)
	}
	return out
}

func (s *Server) listPermissions(w http.ResponseWriter, r *http.Request) {
	perms, err := s.st.PendingPermissions()
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permissions": s.namePermissions(perms)})
}

// hubAutoLease is the hub telling the room its board-wide switch is on for the next few seconds, so the room
// decides at once instead of parking the ask for the hub to answer. Zero seconds ends it.
func (s *Server) hubAutoLease(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Seconds int `json:"seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Seconds < 0 || body.Seconds > 300 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("seconds must be 0 to 300"))
		return
	}
	if body.Seconds == 0 {
		s.st.SetHubAutoLease(time.Time{})
	} else {
		s.st.SetHubAutoLease(time.Now().Add(time.Duration(body.Seconds) * time.Second))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) decidePermission(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
		Forever  bool   `json:"forever"`
		Prefix   string `json:"prefix"`
		Command  string `json:"command"`
		// Kind is how Prefix should be read: a command shape, or a folder that
		// covers everything inside it. Empty means command, which is what
		// every caller sent before folders existed.
		Kind string `json:"kind"`
		// By names who decided when it was not the operator by hand. Only
		// "global-auto" is accepted, which is the hub's board-wide auto switch
		// forwarding its approval (r-020). Empty means the operator, as always.
		// Anything else is refused, so no caller can forge a rule's name or
		// another decider into the record.
		By string `json:"by"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if body.Decision != "approve" && body.Decision != "block" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("decision must be approve or block"))
		return
	}
	if body.By != "" && body.By != "global-auto" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf(`by may only be "global-auto", or left out for the operator`))
		return
	}
	// The rule is written before the decision so a crash in between leaves the
	// request pending rather than leaving a rule nobody agreed to.
	if body.Forever {
		if err := s.forever(r.PathValue("id"), body.Decision, body.Reason,
			body.Prefix, body.Kind); err != nil {
			// A rejected pattern is the caller's problem, not a server fault,
			// so it must not be reported as one. Only a halted store gets to
			// take the 5xx path here.
			if halted, _ := s.st.Halted(); halted {
				s.fail(w, err)
				return
			}
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if s.Decide == nil {
		writeErr(w, http.StatusNotImplemented, fmt.Errorf("no agent transport wired"))
		return
	}
	// Answering something already answered silently returns the original
	// decision, which from a notification button looks like nothing happened.
	// Say so instead, and say what the answer was.
	if existing, err := s.st.GetPermission(r.PathValue("id")); err == nil && existing.DecidedAt != nil {
		by := existing.DecidedBy
		if by == "" || by == store.DecidedBySelf {
			by = "you"
		} else {
			by = "the rule " + by
		}
		// "approve" plus "ed" is "approveed". Past tense is a lookup, not a
		// suffix.
		past := map[string]string{"approve": "approved", "block": "blocked"}[existing.Decision]
		if past == "" {
			past = existing.Decision
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": fmt.Sprintf("already %s by %s at %s",
				past, by, existing.DecidedAt.Format("15:04:05")),
			"already":  true,
			"decision": existing.Decision,
		})
		return
	}
	decide := s.Decide
	if body.By != "" && s.DecideBy != nil {
		by := body.By
		decide = func(id, decision, reason, command string) (*store.Permission, error) {
			return s.DecideBy(id, decision, reason, command, by)
		}
	}
	p, err := decide(r.PathValue("id"), body.Decision, body.Reason, body.Command)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) permissionHistory(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	perms, err := s.st.History(limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permissions": s.namePermissions(perms)})
}

// addRule writes a standing answer by hand.
//
// A rule could previously only be born from a request just read, through always
// or never. That misses the case where the answer is already known: "this tool
// may work under this folder". Waiting to be asked once per command shape so
// you can press always is not a workflow.
func (s *Server) addRule(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tool     string `json:"tool"`
		Prefix   string `json:"prefix"`
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
		// Scope narrows a rule to one worktree. Empty means every session.
		//
		// It changes which requests a rule is even considered for, so a caller
		// that omits it gets a rule that applies everywhere. That is the right
		// default for a hand-written rule, and it is stated here because
		// getting it wrong silently produces a rule that never fires.
		Scope string `json:"scope"`
		// Kind is "command" (a prefix or glob) or "path" (a directory).
		Kind string `json:"kind"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(body.Tool) == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("a rule needs a tool"))
		return
	}
	if body.Decision != "approve" && body.Decision != "block" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("decision must be approve or block"))
		return
	}

	var (
		rule *store.Rule
		err  error
	)
	switch {
	case mcprule.Is(strings.TrimSpace(body.Tool)):
		// A rule about an MCP tool matches the tool and takes any input. Refusing
		// anything narrower here keeps the fragile rule, a prefix cut from
		// compacted JSON, from being created by hand.
		if body.Kind == store.KindPath {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("an MCP rule names a tool, not a folder"))
			return
		}
		if p := strings.TrimSpace(body.Prefix); p != "" && p != mcprule.AnyInput {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("%s", mcprule.ReasonArguments))
			return
		}
		rule, err = s.st.AddMCPRule(body.Tool, body.Decision, body.Reason, body.Scope)
	case body.Kind == store.KindPath:
		rule, err = s.st.AddPathRule(body.Tool, body.Prefix, body.Decision, body.Reason, body.Scope)
	default:
		rule, err = s.st.AddRule(body.Tool, body.Prefix, body.Decision, body.Reason, body.Scope)
	}
	if err != nil {
		// A refused pattern is the caller's to fix, not a server fault.
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.Broadcast("rule", rule)
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.st.Rules()
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteRule(r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.Broadcast("rules", map[string]string{"removed": r.PathValue("id")})
	w.WriteHeader(http.StatusNoContent)
}

// exportRules writes every standing rule as JSON that importRules accepts, so
// a rule set can be moved between machines or kept in a file.
func (s *Server) exportRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.st.Rules()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]claudeconf.Entry, 0, len(rules))
	for _, rule := range rules {
		out = append(out, claudeconf.Entry{
			Tool: rule.Tool, Pattern: rule.Prefix, Decision: rule.Decision, Source: "atrium",
		})
	}
	w.Header().Set("Content-Disposition", `attachment; filename="atrium-rules.json"`)
	writeJSON(w, http.StatusOK, map[string]any{"rules": out})
}

// previewClaudeRules shows what importing from Claude Code's settings would
// do, without doing it. Import is not something to run blind.
func (s *Server) previewClaudeRules(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")
	entries, skipped, err := claudeconf.Load(dir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rules":   entries,
		"skipped": skipped,
		"sources": claudeconf.SettingsPaths(dir),
	})
}

// importRules adds rules from Claude Code's settings, or from a JSON body that
// exportRules produced.
func (s *Server) importRules(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source     string             `json:"source"` // "claude" or "json"
		Dir        string             `json:"dir"`
		Rules      []claudeconf.Entry `json:"rules"`
		IncludeAll bool               `json:"include_broad"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	entries := body.Rules
	var skipped []claudeconf.Skipped
	if body.Source == "claude" {
		var err error
		entries, skipped, err = claudeconf.Load(body.Dir)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}

	added, updated := 0, 0
	var failed []map[string]string
	for _, e := range entries {
		if e.Broad && !body.IncludeAll {
			skipped = append(skipped, claudeconf.Skipped{
				Raw:    e.Tool + " " + e.Pattern,
				Source: e.Source,
				Reason: "matches every request for this tool, not imported unless you ask for it",
			})
			continue
		}
		existing, err := s.st.Rules()
		if err != nil {
			s.fail(w, err)
			return
		}
		had := false
		for _, r := range existing {
			if r.Tool == e.Tool && r.Prefix == e.Pattern {
				had = true
				break
			}
		}
		add := s.st.AddRule
		if e.Broad {
			add = s.st.AddBroadRule
		}
		if mcprule.Is(e.Tool) && !e.Broad {
			// Entries may also arrive from a caller rather than from settings.json.
			// An MCP rule takes any input, so a narrower pattern is refused here as
			// it is on the add route.
			if e.Pattern != mcprule.AnyInput {
				err = fmt.Errorf("%s", mcprule.ReasonArguments)
			} else {
				_, err = s.st.AddMCPRule(e.Tool, e.Decision, "imported from "+e.Source, "")
			}
		} else {
			_, err = add(e.Tool, e.Pattern, e.Decision, "imported from "+e.Source, "")
		}
		if err != nil {
			failed = append(failed, map[string]string{
				"tool": e.Tool, "pattern": e.Pattern, "error": err.Error(),
			})
			continue
		}
		if had {
			updated++
		} else {
			added++
		}
	}
	s.Broadcast("rules", map[string]int{"added": added})
	writeJSON(w, http.StatusOK, map[string]any{
		"added": added, "updated": updated, "skipped": skipped, "failed": failed,
	})
}

func (s *Server) saveHarness(w http.ResponseWriter, r *http.Request) {
	var h store.Harness
	if err := json.NewDecoder(r.Body).Decode(&h); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	h.ID = r.PathValue("id")
	saved, err := s.st.SaveHarness(h)
	if err != nil {
		if halted, _ := s.st.Halted(); halted {
			s.fail(w, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.Broadcast("harnesses", saved)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteHarness(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteHarness(r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.Broadcast("harnesses", map[string]string{"removed": r.PathValue("id")})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) launch(w http.ResponseWriter, r *http.Request) {
	s.launchWith(w, r, s.Launch)
}

func (s *Server) launchTask(w http.ResponseWriter, r *http.Request) {
	s.launchWith(w, r, s.TaskLaunch)
}

func (s *Server) launchWith(w http.ResponseWriter, r *http.Request, launch func(body []byte) (*store.Task, error)) {
	if launch == nil {
		writeErr(w, http.StatusNotImplemented, fmt.Errorf("no launcher wired"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	task, err := launch(body)
	if err != nil {
		// A refused resume is the one launch failure with somewhere to go. It
		// carries the card already holding the conversation, so the board can
		// offer to attach to it or to start without resuming, rather than
		// describing both in prose under an `ok` button. 409 because the
		// request was well formed and something else has the thing.
		if busy, ok := err.(interface{ ResumeConflict() map[string]any }); ok {
			body := busy.ResumeConflict()
			body["error"] = err.Error()
			writeJSON(w, http.StatusConflict, body)
			return
		}
		// A bad harness, a missing directory or a mode that is not built are
		// all the caller's problem, not a server fault.
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.PublishTask(task)
	writeJSON(w, http.StatusOK, s.toView(task))
}

// queueDispatch files a launch for another machine.
//
// A bad room name, a missing runner id or a queue that is already full are all
// the caller's problem, so they come back as 400 the way `launch` does. Nothing
// here is checked against THIS machine's harnesses: see
// `daemon.QueueDispatch`.
func (s *Server) queueDispatch(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	item, err := s.QueueDispatch(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// cancelDispatch withdraws an item, and refuses once a room has taken it.
func (s *Server) cancelDispatch(w http.ResponseWriter, r *http.Request) {
	if err := s.CancelDispatch(r.PathValue("id")); err != nil {
		// 409 rather than 400: the request was fine and the world moved. The
		// board draws the message, which says to stop it on that machine.
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) kill(w http.ResponseWriter, r *http.Request) {
	if s.Kill == nil {
		writeErr(w, http.StatusNotImplemented, fmt.Errorf("no launcher wired"))
		return
	}
	if err := s.Kill(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// exitRunner asks a runner to quit the way its own harness says to, rather
// than killing it. `kill` remains for when asking does not work.
func (s *Server) exitRunner(w http.ResponseWriter, r *http.Request) {
	// An agent's ask names itself in `from`. See guardExit.
	var in exitAsk
	// NO BODY is the operator's (what the board and the older callers send). A body
	// that does not parse is a 400, never the operator: a truncated one would
	// otherwise lose its `from` and run unguarded.
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("the exit request is not valid JSON: %w", err))
		return
	}
	if strings.TrimSpace(in.From) != "" {
		t, err := s.st.Get(r.PathValue("id"))
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		forced, err := s.guardExit(t, in)
		if err != nil {
			writeErr(w, http.StatusForbidden, err)
			return
		}
		if forced {
			_ = s.st.AppendEvent(t.ID, store.EventNotified, map[string]any{
				"by": strings.TrimSpace(in.From), "forced_exit": true})
		}
	}
	stop := func() error { return s.StopRunner(r.PathValue("id")) }
	if s.StopRunnerBy != nil {
		stop = func() error { return s.StopRunnerBy(r.PathValue("id"), strings.TrimSpace(in.From)) }
	}
	if err := stop(); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// cullRunner is atrium_close merged=true on the room. A refusal is a 409 carrying the
// sentence, because each one is a check that held and says which.
func (s *Server) cullRunner(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Into string `json:"into"`
		// Tip is a merge proof made where the area branch lives. See Server.Cull.
		Tip string `json:"tip"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	res, err := s.Cull(r.PathValue("id"), body.Into, body.Tip)
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	if t, err := s.st.Get(r.PathValue("id")); err == nil {
		s.reclaimInventory(r.Context(), t)
		s.PublishTask(t)
	}
	writeJSON(w, http.StatusOK, res)
}

// hubRemote answers where this room's hub forwarder is. It is an address on the room's own loopback, not a secret, and
// a card's token is what the forwarder asks for.
func (s *Server) hubRemote(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"base": s.HubRemote()})
}

// gitPush is POST /v1/tasks/{id}/git-push. A refusal is a 409 carrying the sentence, git's own words included.
func (s *Server) gitPush(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Branch string `json:"branch"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<12))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("a push is {\"branch\": \"fix/x\"} and nothing else: %v", err))
		return
	}
	res, err := s.GitPush(r.Context(), r.PathValue("id"), body.Branch)
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// holdCull is atrium_close hold=true and the chip's keep. A refusal is a 409
// carrying the sentence.
func (s *Server) holdCull(w http.ResponseWriter, r *http.Request) {
	var body struct {
		By string `json:"by"`
		// Hold is true to keep the card. Absent means true: the route is named for it.
		Hold *bool `json:"hold"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&body)
	if body.Hold != nil && !*body.Hold {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("hold=false is not a thing: cull it, or leave it held"))
		return
	}
	if err := s.HoldCull(r.PathValue("id"), body.By); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// merged is `atrium merged`: a merge into a branch happened. 400 only for a
// body that names no branch. Anything else the room could not do is a 409, and
// the CLI logs it and exits 0 either way.
func (s *Server) merged(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Into     string   `json:"into"`
		Branches []string `json:"branches"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body)
	if strings.TrimSpace(body.Into) == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("no branch named"))
		return
	}
	res, err := s.Merged(body.Into, body.Branches)
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// mergeProof answers `{into, ref, tip, merged}` for `{dir, ref, into}`. A refusal
// is a 409 carrying the reason, since the caller is another part of atrium.
func (s *Server) mergeProof(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Dir  string `json:"dir"`
		Ref  string `json:"ref"`
		Into string `json:"into"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&body)
	res, err := s.MergeProof(body.Dir, body.Ref, body.Into)
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// archiveWorkers is `atrium archive-workers`. Body `{dry_run}`.
func (s *Server) archiveWorkers(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DryRun bool `json:"dry_run"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&body)
	res, err := s.ArchiveWorkers(body.DryRun)
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// restartRunner stops a card's runner and starts the same conversation again on
// the same card. The refreshed card is broadcast so the board follows the new
// runner rather than the one that just left.
func (s *Server) restartRunner(w http.ResponseWriter, r *http.Request) {
	task, err := s.RestartRunner(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.PublishTask(task)
	writeJSON(w, http.StatusOK, s.toView(task))
}

// events is the SSE stream every live client subscribes to.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("streaming unsupported"))
		return
	}
	// Subscribe before the headers go out, so a client that has its response
	// can never miss an event published after it.
	sub := s.bus.subscribe()
	defer s.bus.unsubscribe(sub)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, ok := <-sub:
			// A closed channel means the daemon is shutting down. Returning
			// releases the request, which is what lets the listener close
			// instead of waiting out an open stream.
			if !ok {
				return
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", msg.kind, msg.data)
			flusher.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// Close releases every SSE subscriber. An event stream is an open request, and
// http.Server.Shutdown waits for those, so without this a single browser tab
// holds the board listener open until the shutdown grace period expires.
func (s *Server) Close() {
	s.pend.close()
	s.bus.close()
}

type message struct {
	kind string
	data []byte
}

// bus is a tiny fan-out for SSE subscribers. Slow subscribers are dropped
// rather than allowed to block a publisher.
type bus struct {
	mu     sync.Mutex
	subs   map[chan message]struct{}
	closed bool
}

func newBus() *bus { return &bus{subs: map[chan message]struct{}{}} }

func (b *bus) subscribe() chan message {
	ch := make(chan message, 32)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		// Already shutting down. Hand back a closed channel so the caller
		// returns immediately rather than parking on a stream nobody feeds.
		close(ch)
		return ch
	}
	b.subs[ch] = struct{}{}
	return ch
}

func (b *bus) unsubscribe(ch chan message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[ch]; ok {
		delete(b.subs, ch)
	}
}

// close releases every subscriber exactly once.
func (b *bus) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for ch := range b.subs {
		close(ch)
		delete(b.subs, ch)
	}
}

func (b *bus) publish(kind string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		log.Printf("[atrium api] publish %s: %v", kind, err)
		return
	}
	msg := message{kind: kind, data: data}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- msg:
		default:
		}
	}
}

// pendingMessages lists what has been said to a card and has not arrived yet.
//
// A queued message waits for the session's next tool call or its Stop hook,
// which can be minutes. Without this the board has nothing to show between
// sending and delivery, and the send looks like it did nothing.
func (s *Server) pendingMessages(w http.ResponseWriter, r *http.Request) {
	msgs, err := s.st.PendingMessages(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

// roomKill ends one orphan the room alert named. The daemon refuses anything
// that is not under a closed card's home when it looks again.
func (s *Server) roomKill(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PID int `json:"pid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.PID <= 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("a pid is required"))
		return
	}
	if s.KillOrphan == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("this room cannot kill processes"))
		return
	}
	if err := s.KillOrphan(body.PID); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"killed": body.PID})
}

// humanBase is the host the human's browser last reached this board on, "" when none has.
func (s *Server) humanBase(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"base": seenhost.Base("")})
}
