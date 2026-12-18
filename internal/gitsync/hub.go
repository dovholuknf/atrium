package gitsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

// RoomInfo is an attached room, as the hub's git side needs to know it.
type RoomInfo struct {
	Name string
	// Host is what the room called its machine in its hello.
	Host string
	// Git is whether the room said, in its hello, that it takes git syncs. A room that did
	// not is never asked, and is never probed by being refused.
	Git bool
}

// Rooms is what the hub's git side needs of the link.
type Rooms interface {
	Attached() []RoomInfo
	// Transport reaches an attached room's handler over the data pool the room dialled.
	Transport(room string) http.RoundTripper
}

// Hub mirrors each configured repository into a bare repository, tells rooms to sync from
// it, collects each room's claude/* branches back, and delivers them into the checkout.
// Every room-hub transfer is a fetch. Only the hub store (receive.go) takes pushes.
type Hub struct {
	// hk is the seams a test sets on one hub. See hooks.go.
	hk hubHooks
	// Dir is the hub's atrium directory. A bare repository lives at `<Dir>/git/<name>.git`.
	Dir string
	// Repos is the current `git_repos` setting, read on every pass so a change takes effect
	// without a restart.
	Repos func() ([]Repo, error)
	Rooms Rooms
	// Runner runs every git command. Nil takes Default.
	Runner *Runner
	// Audit records an operational line. Nil records nothing.
	Audit func(room, kind, detail string)
	// MirrorEvery and CollectEvery default to 30 seconds and 5 minutes.
	MirrorEvery, CollectEvery time.Duration
	// SelfHost is this hub machine's hostname. The room whose hello Host equals it is skipped.
	SelfHost string
	// StoreRoot is where the hub's own store is: the `git.store` setting. Nil, or empty, is
	// `<Dir>/git`. Read on every use. See store.go.
	StoreRoot func() string
	// PushLog is the record of what was pushed to the store, and who owns each branch. Nil, and the store
	// takes no pushes. See pushlog.go.
	PushLog PushLog
	// Cards asks a room about one card, for letting go of a branch whose owner is finished. Nil, and an owner is
	// never let go by a push, only by the operator.
	Cards CardLookup
	// IsOrchestrator says whether a card holds the orchestrator role, which may delete a branch already merged into
	// main or claude/main whoever pushed it. Nil is nobody.
	IsOrchestrator func(room, card string) bool
	// OperatorPush says whether a token is the operator's, with a sentence when it is not. Nil refuses every token.
	OperatorPush func(token string) (bool, string)
	// CreateOnPush says whether a card's first push of a repository the hub lacks may make it: the
	// `git.create_on_push` setting. Nil is off. Read on every push.
	CreateOnPush func() bool
	// ForgeHelper is the git credential helper line of the forge CLI for a forge host (`github.com`), or "" for none.
	// A forge branch fetch sets it for that one command, as a PR head fetch does. Nil is none, and then only public
	// repositories can be read. See storeforge.go.
	ForgeHelper func(host string) string
	// Observed is called after a mirror pass that moved a repository and after every collect, in the caller's goroutine,
	// so whoever reads what git says (the item lifecycle's landed and pushed) learns within one pass. It must return
	// quickly and never fail the pass. Nil is nobody.
	Observed func()
	// StashRetentionDays is the `git.stash_retention_days` setting: how old a close's stash is let get before the
	// collect timer removes it. Nil is DefaultStashRetentionDays, 0 is never. See stashexpiry.go.
	StashRetentionDays func() int
	// BundleRetentionDays is the `git.bundle_retention_days` setting: how long the bundle of a deleted landed branch
	// is kept. Nil is DefaultBundleRetentionDays, 0 is never. See branchhygiene.go.
	BundleRetentionDays func() int
	unlanded            atomic.Int64
	// LookupTTL and LookupWait override how long a room's answer to the lookup is held, and how long a room has
	// to give it, when above zero. A test sets them. See lookup.go.
	LookupTTL, LookupWait time.Duration

	look  lookupState
	mu    sync.Mutex
	store *Store
	pass  *Pass
	locks map[string]*sync.Mutex
	// holders is who holds each lock that recorded itself, for a refused push to name.
	holders map[*sync.Mutex]lockHolder
	mirror  map[string]MirrorState
	// printed is each repository's ref files as of its last mirror pass. See mirrorIdle.
	printed map[string]printed
	rooms   map[string]*RoomState
	// failing is the last words of each failure already audited. See auditFailure.
	failing map[string]string
	// pushing is the pushes in flight from each room, and owed the rooms whose collect was skipped for one. See pushBegan.
	pushing map[string]int
	owed    map[string]bool
}

// pushBegan marks a push from a room as in flight, and the returned func marks it ended. A collect fetches from the
// same room over the same link, and the two transfers halve each other, so a collect that finds a push in flight is
// skipped and made up when the last push ends.
func (h *Hub) pushBegan(room string) func() {
	key := strings.ToLower(room)
	h.mu.Lock()
	if h.pushing == nil {
		h.pushing, h.owed = map[string]int{}, map[string]bool{}
	}
	h.pushing[key]++
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.pushing[key]--
		owe := h.pushing[key] == 0 && h.owed[key]
		if h.pushing[key] == 0 {
			delete(h.pushing, key)
			delete(h.owed, key)
		}
		h.mu.Unlock()
		if owe {
			go func() {
				log.Printf("[git] collect from %s runs now: the push that deferred it ended", room)
				h.audit(room, "git-collect-deferred", "the push that deferred it ended")
				_, _ = h.Collect(context.Background(), room)
			}()
		}
	}
}

// pushInFlight says a push from the room is in flight, and owes the room a collect when it ends.
func (h *Hub) pushInFlight(room string) bool {
	key := strings.ToLower(room)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pushing[key] == 0 {
		return false
	}
	h.owed[key] = true
	return true
}

// MirrorState is the last look at one repository's mirror.
type MirrorState struct {
	Name   string    `json:"name"`
	Branch string    `json:"branch"`
	SHA    string    `json:"sha,omitempty"`
	At     time.Time `json:"at"`
	Error  string    `json:"error,omitempty"`
}

// RoomState is what the hub last did with one room.
type RoomState struct {
	Sync map[string]SyncResult `json:"-"`
	// State and Repos are the shape a room's own GET /v1/git/status answers: `state` is the
	// worst of the per-repo results (failed, behind, absent, unsupported, then ok), and
	// `none` before any sync.
	State   string         `json:"state"`
	Repos   []SyncResult   `json:"repos"`
	Collect *CollectResult `json:"collect,omitempty"`
}

var severity = map[string]int{"ok": 1, "skipped": 1, "unsupported": 2, "absent": 3, "behind": 4, "failed": 5}

func (rs *RoomState) shape() {
	rs.State, rs.Repos = "none", []SyncResult{}
	for _, s := range rs.Sync {
		rs.Repos = append(rs.Repos, s)
		if rs.State == "none" || severity[s.State] > severity[rs.State] {
			rs.State = s.State
		}
	}
	sort.Slice(rs.Repos, func(i, j int) bool { return rs.Repos[i].Name < rs.Repos[j].Name })
}

// SyncResult is one room's answer about one repository. States are the room's own: ok,
// absent, behind or failed. `unsupported` is the hub's, for a room that never said Git.
type SyncResult struct {
	Room   string `json:"room"`
	Name   string `json:"name"`
	State  string `json:"state"`
	SHA    string `json:"sha,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// PRSyncResult is a PR card's branch brought to its pull request's head (`atrium pr-sync`). State is
// `current`, `fast-forward` or `reset` (the PR was force-pushed). Commits are the ones new to the branch, newest
// first, and Dropped how many the branch had that the new head does not.
type PRSyncResult struct {
	Card    string   `json:"card"`
	PR      string   `json:"pr"`
	Branch  string   `json:"branch"`
	State   string   `json:"state"`
	Old     string   `json:"old"`
	New     string   `json:"new"`
	Commits []string `json:"commits,omitempty"`
	Dropped int      `json:"dropped,omitempty"`
	Text    string   `json:"text"`
}

// CollectResult is one collect of one room, across the configured repositories.
type CollectResult struct {
	Room  string        `json:"room"`
	At    time.Time     `json:"at"`
	Repos []CollectRepo `json:"repos"`
}

// CollectRepo is one repository in a collect.
type CollectRepo struct {
	Name string `json:"name"`
	// Moved is whether refs/rooms/<room> changed in the bare repository.
	Moved bool `json:"moved"`
	// Delivered is whether the checkout was fetched into.
	Delivered bool   `json:"delivered"`
	Refs      int    `json:"refs"`
	Error     string `json:"error,omitempty"`
}

func (h *Hub) runner() *Runner {
	if h.Runner != nil {
		return h.Runner
	}
	return Default
}

func (h *Hub) audit(room, kind, detail string) {
	if h.Audit != nil {
		h.Audit(room, kind, detail)
	}
}

func (h *Hub) lock(key string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.locks == nil {
		h.locks = map[string]*sync.Mutex{}
	}
	if h.locks[key] == nil {
		h.locks[key] = &sync.Mutex{}
	}
	return h.locks[key]
}

// Bare is where a repository's bare copy lives.
func (h *Hub) Bare(name string) string {
	return filepath.Join(h.Dir, "git", filepath.FromSlash(name)+".git")
}

// Backend is the handler the hub serves on the `git` link kind, and nowhere else. Only
// names on the list resolve.
func (h *Hub) Backend() *Backend {
	return &Backend{
		// HEAD IS NOT UNDER refs/, so hiding refs/rooms leaves it advertised, and it could
		// point at a hidden ref. Hidden by name.
		Hide: []string{"HEAD", "refs/rooms"},
		Resolve: func(name string) (string, bool) {
			repos, err := h.Repos()
			if err != nil {
				return "", false
			}
			for _, r := range repos {
				if r.Name == name {
					return h.Bare(name), true
				}
			}
			return "", false
		},
	}
}

// RoomKey is a room's name as it appears in a ref: lowercased, and refused when git would
// refuse it.
func (h *Hub) RoomKey(ctx context.Context, room string) (string, error) {
	key := strings.ToLower(room)
	if key == "" || strings.ContainsAny(key, " \t\\:~^?*[") || strings.Contains(key, "..") {
		return "", fmt.Errorf("the room name %q cannot be part of a git ref", room)
	}
	if _, err := h.runner().Git(ctx, "", gitexec.CheckRefFormat{Name: "refs/rooms/" + key + "/claude/x"}); err != nil {
		return "", fmt.Errorf("the room name %q cannot be part of a git ref", room)
	}
	return key, nil
}

func (h *Hub) repoNamed(name string) (Repo, error) {
	repos, err := h.Repos()
	if err != nil {
		return Repo{}, err
	}
	for _, r := range repos {
		if r.Name == name {
			return r, nil
		}
	}
	return Repo{}, fmt.Errorf("%q is not in git_repos", name)
}

func (h *Hub) roomInfo(room string) (RoomInfo, bool) {
	for _, r := range h.Rooms.Attached() {
		if strings.EqualFold(r.Name, room) {
			return r, true
		}
	}
	return RoomInfo{}, false
}

// ── mirror in ───────────────────────────────────────────

func slash(p string) string { return filepath.ToSlash(p) }

// Mirror brings each bare repository up to its checkout's branch, and answers the names
// that moved. A local fetch, run by the hub process and not by an agent.
func (h *Hub) Mirror(ctx context.Context) (moved []string, err error) {
	return h.mirrorPass(ctx, false)
}

// mirrorPass is Mirror. With idle, a repository none of whose ref files changed since its last pass is skipped.
func (h *Hub) mirrorPass(ctx context.Context, idle bool) (moved []string, err error) {
	repos, err := h.Repos()
	if err != nil {
		return nil, err
	}
	var errs []string
	for _, r := range repos {
		fp := h.mirrorPrint(r)
		if idle && h.mirrorIdle(r.Name, fp) {
			continue
		}
		m, err := h.mirrorOne(ctx, r)
		h.mirrorDone(r.Name, fp, err)
		h.mu.Lock()
		if h.mirror == nil {
			h.mirror = map[string]MirrorState{}
		}
		st := MirrorState{Name: r.Name, Branch: r.Branch, At: time.Now()}
		if err != nil {
			st.Error = err.Error()
		}
		st.SHA = m.sha
		h.mirror[r.Name] = st
		h.mu.Unlock()
		if err != nil {
			errs = append(errs, r.Name+": "+err.Error())
			continue
		}
		if m.moved {
			moved = append(moved, r.Name)
		}
	}
	if len(errs) > 0 {
		return moved, errors.New(strings.Join(errs, "; "))
	}
	return moved, nil
}

type mirrored struct {
	sha   string
	moved bool
}

func (h *Hub) mirrorOne(ctx context.Context, r Repo) (mirrored, error) {
	l := h.lock("mirror:" + r.Name)
	l.Lock()
	defer h.holding(l, "the mirror pass")()
	run := h.runner()
	bare := h.Bare(r.Name)
	if _, err := os.Stat(filepath.Join(bare, "HEAD")); err != nil {
		if err := os.MkdirAll(bare, 0o755); err != nil {
			return mirrored{}, err
		}
		if _, err := run.Git(ctx, "", gitexec.Init{Quiet: true, Bare: true, Dir: bare}); err != nil {
			return mirrored{}, err
		}
		if _, err := run.Git(ctx, bare, gitexec.SymbolicRefSet{Name: "HEAD", Target: "refs/heads/" + r.Branch}); err != nil {
			return mirrored{}, err
		}
	}
	h.cleanLocks(bare, "refs", "packed-refs")
	// HEAD ALWAYS NAMES THE INTEGRATION BRANCH. Upload-pack advertises `symref=HEAD:<target>`
	// even when HEAD is hidden, so a HEAD that pointed at a room's branch would say its name.
	if cur, _ := run.Git(ctx, bare, gitexec.SymbolicRef{Name: "HEAD"}); strings.TrimSpace(cur) != "refs/heads/"+r.Branch {
		if _, err := run.Git(ctx, bare, gitexec.SymbolicRefSet{Name: "HEAD", Target: "refs/heads/" + r.Branch}); err != nil {
			return mirrored{}, err
		}
	}
	h.carryForgeMain(ctx, r, bare)

	ck := slash(r.Checkout)
	want, err := run.GitCall(ctx, ck, Call{Config: []string{"safe.directory=" + ck}}, gitexec.RevParseVerify{Rev: "refs/heads/" + r.Branch + "^{commit}", Quiet: true})
	want = strings.TrimSpace(want)
	if err != nil || want == "" {
		return mirrored{}, fmt.Errorf("the checkout %s has no branch %s", r.Checkout, r.Branch)
	}
	have, _ := run.Git(ctx, bare, gitexec.RevParseVerify{Rev: "refs/heads/" + r.Branch + "^{commit}", Quiet: true})
	have = strings.TrimSpace(have)
	mark := func(sha string) {
		_, _ = run.Git(ctx, bare, gitexec.UpdateRef{Ref: mirroredRef, New: sha})
	}
	stuck := func(err error) (mirrored, error) {
		h.auditFailure("", "git-mirror-stuck", "mirror-stuck:"+r.Name, err)
		return mirrored{sha: have}, err
	}
	if have == want {
		mark(want)
		h.auditFailure("", "git-mirror-stuck", "mirror-stuck:"+r.Name, nil)
		return mirrored{sha: want}, nil
	}
	// A TIP THE HUB TOOK BY A PUSH IS NEVER MOVED BACKWARDS. It is the tip that is not the one this pass last mirrored.
	// The checkout follows it, and until it has, or when it has diverged, nothing is mirrored from it and nothing in it
	// is touched. A tip this pass set itself is the checkout's to rewrite, as a re-signed claude/main is.
	force := "+"
	if last, _ := run.Git(ctx, bare, gitexec.RevParseVerify{Rev: mirroredRef + "^{commit}", Quiet: true}); have != "" && strings.TrimSpace(last) != "" && strings.TrimSpace(last) != have {
		force = ""
		if _, err := run.Git(ctx, bare, gitexec.CatFileExists{Object: want + "^{commit}"}); err == nil {
			if _, err := run.Git(ctx, bare, gitexec.IsAncestor{Commit: want, Of: have}); err == nil {
				if err := h.followCheckout(ctx, r, bare, have, want); err != nil {
					return stuck(err)
				}
				mark(have)
				h.auditFailure("", "git-mirror-stuck", "mirror-stuck:"+r.Name, nil)
				return mirrored{sha: have}, nil
			}
		}
	}
	if _, err := run.GitCall(ctx, bare, Call{Config: []string{"safe.directory=" + ck}}, gitexec.Fetch{Quiet: true,
		NoTags: true, NoWriteFetchHead: true, Remote: ck, Refspecs: []string{force + "refs/heads/" + r.Branch + ":refs/heads/" + r.Branch}}); err != nil {
		if force == "" {
			return stuck(fmt.Errorf("the checkout %s and the hub have each moved %s, so nothing is mirrored from it until they are in step: %w", r.Checkout, r.Branch, err))
		}
		return mirrored{sha: have}, err
	}
	mark(want)
	h.auditFailure("", "git-mirror-stuck", "mirror-stuck:"+r.Name, nil)
	h.audit("", "git-mirrored", r.Name+" "+r.Branch+" is now "+short(want))
	return mirrored{sha: want, moved: true}, nil
}

// carryForgeMain copies the checkout's origin/main into refs/forge/main, for the merged check to read what a squash
// PR landed. The hub never fetches the forge for a mirror the operator's clone feeds.
func (h *Hub) carryForgeMain(ctx context.Context, r Repo, bare string) {
	if r.Checkout == "" {
		return
	}
	ck := slash(r.Checkout)
	_, _ = h.runner().GitCall(ctx, bare, Call{Config: []string{"safe.directory=" + ck}}, gitexec.Fetch{Quiet: true,
		NoTags: true, NoWriteFetchHead: true, Remote: ck, Refspecs: []string{"+refs/remotes/origin/main:" + ForgeRefPrefix + "main"}})
}

// followStuck is why a checkout did not follow the hub's tip, and why a land that needed it was refused.
type followStuck struct {
	r         Repo
	have, why string
}

func (e *followStuck) Error() string {
	return fmt.Sprintf("the hub holds %s at %s, which the checkout %s has not followed, and %s. nothing is mirrored from it until it is in step",
		e.r.Branch, short(e.have), e.r.Checkout, e.why)
}

// followCheckout brings the checkout's branch up to `have`, a tip the hub took by a push, and only by fast-forward. A
// branch checked out in a worktree that is clean is merged with --ff-only. A branch that is checked out nowhere has its
// ref moved. A dirty worktree, or a branch that is not behind `have`, is not touched, and the answer says why.
func (h *Hub) followCheckout(ctx context.Context, r Repo, bare, have, want string) error {
	run := h.runner()
	ck := slash(r.Checkout)
	safe := Call{Config: []string{"safe.directory=" + ck}}
	git := func(dir string, op gitexec.Op) (string, error) {
		return run.GitCall(ctx, dir, safe, op)
	}
	stuck := func(why string) error { return &followStuck{r: r, have: have, why: why} }
	ref := "refs/heads/" + r.Branch
	if _, err := git(ck, gitexec.Fetch{Quiet: true, NoTags: true, Remote: slash(bare), Refspecs: []string{ref}}); err != nil {
		return stuck("the hub's commits could not be fetched into it: " + err.Error())
	}
	if got, _ := git(ck, gitexec.RevParseVerify{Rev: "FETCH_HEAD^{commit}", Quiet: true}); strings.TrimSpace(got) != have {
		return stuck("the hub's tip moved while it was fetched")
	}
	if _, err := git(ck, gitexec.IsAncestor{Commit: want, Of: have}); err != nil {
		return stuck("it is not behind the hub's tip")
	}
	if cur, _ := git(ck, gitexec.RevParseVerify{Rev: ref + "^{commit}", Quiet: true}); strings.TrimSpace(cur) != want {
		return stuck("it moved while the hub looked")
	}
	dir := ""
	if out, err := git(ck, gitexec.WorktreeList{}); err == nil {
		path := ""
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "worktree "):
				path = strings.TrimPrefix(line, "worktree ")
			case line == "branch "+ref:
				dir = path
			}
		}
	}
	if dir == "" {
		if _, err := git(ck, gitexec.UpdateRef{Message: "atrium: follow the hub", Ref: ref, New: have, Old: want}); err != nil {
			return stuck("its branch could not be moved: " + err.Error())
		}
		h.audit("", "git-checkout-followed", r.Name+" "+r.Branch+" ref moved to "+short(have))
		return nil
	}
	if st, err := git(dir, gitexec.Status{Untracked: "no"}); err != nil || strings.TrimSpace(st) != "" {
		return stuck("it has changes that are not committed")
	}
	if _, err := git(dir, gitexec.MergeFFOnly{Quiet: true, Commit: have}); err != nil {
		return stuck("it could not be fast-forwarded: " + err.Error())
	}
	h.audit("", "git-checkout-followed", r.Name+" "+r.Branch+" fast-forwarded to "+short(have))
	return nil
}

// mirroredRef holds the tip the mirror pass last set, in the bare repository. A hub tip that is not it came from a push.
const mirroredRef = "refs/atrium/mirrored"

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// cleanLocks removes stale locks under the refs this side owns in gitDir, and says so. A
// stale lock anywhere else is left, and git reports it in its own words when it trips on it.
func (h *Hub) cleanLocks(gitDir string, owned ...string) {
	removed, _ := CleanLocks(gitDir, owned, h.runner().Bound)
	for _, p := range removed {
		h.audit("", "git-lock-removed", p)
	}
}

// ── sync out ────────────────────────────────────────────

// Sync asks a room to sync one repository (or every one, when name is empty). `init` is only
// ever true when a person or a director asked for it.
func (h *Hub) Sync(ctx context.Context, room, name string, init bool) ([]SyncResult, error) {
	repos, err := h.Repos()
	if err != nil {
		return nil, err
	}
	if name != "" {
		r, err := h.repoNamed(name)
		if err != nil {
			return nil, err
		}
		repos = []Repo{r}
	}
	info, ok := h.roomInfo(room)
	if !ok {
		return nil, fmt.Errorf("the room %q is not attached", room)
	}
	var out []SyncResult
	for _, r := range repos {
		if h.sameMachine(info) {
			out = append(out, h.remember(SyncResult{Room: info.Name, Name: r.Name, State: "skipped", Detail: SameMachine}))
			continue
		}
		if !info.Git {
			out = append(out, h.remember(SyncResult{Room: info.Name, Name: r.Name, State: "unsupported",
				Detail: "the room's build predates git sync, so it never said Git in its hello"}))
			continue
		}
		// The mirror first, so a sync asked for now is a sync of what the checkout has now.
		if _, err := h.mirrorOne(ctx, r); err != nil {
			out = append(out, h.remember(SyncResult{Room: info.Name, Name: r.Name, State: "failed",
				Detail: "the hub could not mirror it: " + err.Error()}))
			continue
		}
		out = append(out, h.remember(h.askRoom(ctx, info.Name, r.Name, init)))
	}
	return out, nil
}

func (h *Hub) remember(s SyncResult) SyncResult {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms == nil {
		h.rooms = map[string]*RoomState{}
	}
	k := strings.ToLower(s.Room)
	if h.rooms[k] == nil {
		h.rooms[k] = &RoomState{Sync: map[string]SyncResult{}}
	}
	if h.rooms[k].Sync == nil {
		h.rooms[k].Sync = map[string]SyncResult{}
	}
	h.rooms[k].Sync[s.Name] = s
	return s
}

func (h *Hub) askRoom(ctx context.Context, room, name string, init bool) SyncResult {
	l := h.lock("sync:" + strings.ToLower(room) + ":" + name)
	l.Lock()
	defer l.Unlock()
	res := SyncResult{Room: room, Name: name, State: "failed"}
	tr := h.Rooms.Transport(room)
	defer closeIdle(tr)
	body, _ := json.Marshal(map[string]any{"name": name, "init": init})
	ctx, cancel := context.WithTimeout(ctx, CommandBound+time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+strings.ToLower(room)+".room.atrium.internal/v1/git/sync", bytes.NewReader(body))
	if err != nil {
		res.Detail = err.Error()
		return res
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		res.Detail = "the room did not answer: " + err.Error()
		return res
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		res.Detail = fmt.Sprintf("the room answered %d: %s", resp.StatusCode, lineOf(string(raw)))
		return res
	}
	var ans struct{ State, SHA, Detail string }
	if err := json.Unmarshal(raw, &ans); err != nil {
		res.Detail = "the room's answer could not be read: " + err.Error()
		return res
	}
	res.State, res.SHA, res.Detail = ans.State, ans.SHA, ans.Detail
	h.audit(room, "git-sync", name+" "+res.State+" "+short(res.SHA))
	return res
}

func lineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

// whyRoomRefused is what the room itself says when a collect fetch failed on a 500, as ": <its sentence>". git shows
// only `HTTP 500`, which hides a room whose git has no http-backend. It asks the same route once and reads the body.
func whyRoomRefused(ctx context.Context, rt http.RoundTripper, room, repo string, ferr error) string {
	if !strings.Contains(ferr.Error(), "500") {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+strings.ToLower(room)+".room.atrium.internal/v1/git/"+repo+".git/info/refs?service=git-upload-pack", nil)
	if err != nil {
		return ""
	}
	resp, err := (&http.Client{Transport: rt}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusInternalServerError {
		return ""
	}
	if l := lineOf(string(raw)); l != "" {
		return ": the room says: " + l
	}
	return ""
}

func closeIdle(rt http.RoundTripper) {
	if c, ok := rt.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// ── collect and deliver ─────────────────────────────────

// Collect fetches a room's claude/* branches, except claude/main, into
// refs/rooms/<room>/claude/* of each bare repository, pruning what the room deleted. When
// that moved a ref, and only then, the branches are delivered into the checkout as
// refs/remotes/<room>/claude/*. Nothing under refs/heads is ever written there.
func (h *Hub) Collect(ctx context.Context, room string) (CollectResult, error) {
	res := CollectResult{Room: room, At: time.Now()}
	info, ok := h.roomInfo(room)
	if !ok {
		return res, fmt.Errorf("the room %q is not attached", room)
	}
	res.Room = info.Name
	if h.sameMachine(info) {
		return res, errors.New(SameMachine)
	}
	if h.pushInFlight(info.Name) {
		log.Printf("[git] collect from %s skipped: a push is in flight", info.Name)
		h.audit(info.Name, "git-collect-skipped", "a push is in flight")
		return res, nil
	}
	if !info.Git {
		return res, errors.New("the room's build predates git sync, so it never said Git in its hello")
	}
	key, err := h.RoomKey(ctx, info.Name)
	if err != nil {
		return res, err
	}
	repos, err := h.Repos()
	if err != nil {
		return res, err
	}
	for _, r := range repos {
		cr := h.collectOne(ctx, info.Name, key, r)
		res.Repos = append(res.Repos, cr)
	}
	h.mu.Lock()
	if h.rooms == nil {
		h.rooms = map[string]*RoomState{}
	}
	if h.rooms[key] == nil {
		h.rooms[key] = &RoomState{}
	}
	h.rooms[key].Collect = &res
	h.mu.Unlock()
	return res, nil
}

func (h *Hub) collectOne(ctx context.Context, room, key string, r Repo) CollectRepo {
	cr := CollectRepo{Name: r.Name}
	l := h.lock("collect:" + r.Name)
	l.Lock()
	defer l.Unlock()
	run := h.runner()
	bare := h.Bare(r.Name)
	if _, err := os.Stat(filepath.Join(bare, "HEAD")); err != nil {
		cr.Error = "the hub has not mirrored this repository yet"
		return cr
	}
	h.cleanLocks(bare, "refs/rooms/"+key, "packed-refs")

	before, _ := listRefs(ctx, run, bare, "refs/rooms/"+key+"/")

	fwd, err := NewForwarder(h.Rooms.Transport(room), strings.ToLower(room)+".room.atrium.internal", "/v1/git")
	if err != nil {
		cr.Error = err.Error()
		return cr
	}
	defer fwd.Close()
	fetch := gitexec.Fetch{Quiet: true, NoTags: true, NoWriteFetchHead: true, Prune: true,
		Remote:   fwd.URL + "/" + r.Name + ".git",
		Refspecs: []string{"+refs/heads/claude/*:refs/rooms/" + key + "/claude/*", "^refs/heads/claude/main"}}
	_, err = run.Git(ctx, bare, fetch)
	if err != nil && strings.Contains(err.Error(), "404") {
		// A room serves only a repository it has synced since it started, so a 404 is a room that forgot, or a
		// clone it never had. One sync tells which, and says why when it is the second.
		if sr := h.askRoom(ctx, room, r.Name, false); sr.State == "ok" || sr.State == "behind" {
			_, err = run.Git(ctx, bare, fetch)
		} else {
			err = fmt.Errorf("%w; the room does not serve %s, its sync says %s: %s", err, r.Name, sr.State, sr.Detail)
		}
	}
	if err != nil {
		cr.Error = err.Error()
		return cr
	}
	after, err := listRefs(ctx, run, bare, "refs/rooms/"+key+"/")
	if err != nil {
		cr.Error = err.Error()
		return cr
	}
	cr.Refs = len(after)
	cr.Moved = !sameRefs(before, after)

	// Delivered when the collect moved a ref, or when the checkout does not already hold what
	// the bare repository does, which is what a hub killed between the two leaves behind.
	ck := slash(r.Checkout)
	have, _ := listRefs(ctx, run, ck, "refs/remotes/"+key+"/", "safe.directory="+ck)
	if !cr.Moved && sameRefs(rename(after, "refs/rooms/"+key+"/", ""), rename(have, "refs/remotes/"+key+"/", "")) {
		return cr
	}
	if err := h.deliver(ctx, r, key); err != nil {
		cr.Error = "collected, but could not deliver into the checkout: " + err.Error()
		return cr
	}
	cr.Delivered = true
	h.audit(room, "git-collected", fmt.Sprintf("%s: %d branches", r.Name, cr.Refs))
	return cr
}

func (h *Hub) deliver(ctx context.Context, r Repo, key string) error {
	run := h.runner()
	ck := slash(r.Checkout)
	if common, err := run.GitCall(ctx, ck, Call{Config: []string{"safe.directory=" + ck}}, gitexec.RevParseGitDirs{Absolute: true, Common: true}); err == nil {
		h.cleanLocks(strings.TrimSpace(common), "refs/remotes/"+key)
	}
	safe := Call{Config: []string{"safe.directory=" + ck}}
	fetch := gitexec.Fetch{Quiet: true, NoTags: true, NoWriteFetchHead: true, Prune: true, Remote: slash(h.Bare(r.Name)),
		Refspecs: []string{"+refs/rooms/" + key + "/claude/*:refs/remotes/" + key + "/claude/*"}}
	// The checkout is a working clone somebody else is using, so a ref lock held for a moment
	// is not a failure.
	var err error
	for i, wait := 0, 200*time.Millisecond; i < 5; i, wait = i+1, wait*2 {
		if _, err = run.GitCall(ctx, ck, safe, fetch); err == nil {
			return nil
		}
		if !strings.Contains(err.Error(), "lock") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return err
}

// listRefs answers refname to sha for everything under a prefix. `config` is each "key=value" set for the command.
func listRefs(ctx context.Context, run *Runner, dir, prefix string, config ...string) (map[string]string, error) {
	out, err := run.GitCall(ctx, dir, Call{Config: config},
		gitexec.ForEachRef{Format: "%(objectname) %(refname)", Patterns: []string{prefix}})
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if sha, ref, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			m[ref] = sha
		}
	}
	return m, nil
}

func sameRefs(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func rename(m map[string]string, from, to string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[to+strings.TrimPrefix(k, from)] = v
	}
	return out
}

// ── when things happen ──────────────────────────────────

// Attached is called once when a room attaches: sync every repository with init false, then
// collect. Off the attach path.
func (h *Hub) Attached(ctx context.Context, room string) {
	go func() {
		info, ok := h.roomInfo(room)
		if !ok || !info.Git {
			return
		}
		_, err := h.Sync(ctx, room, "", false)
		h.auditFailure(room, "git-sync", "attach:"+room, err)
		if h.sameMachine(info) {
			// Recorded as skipped by the sync, and nothing else is done for it.
			return
		}
		_, err = h.Collect(ctx, room)
		h.auditFailure(room, "git-collected", "collect:"+room, err)
	}()
}

// Start runs the timers until ctx ends, and stops every git child within `wait` after.
func (h *Hub) Start(ctx context.Context, wait time.Duration) {
	mirrorEvery, collectEvery := h.MirrorEvery, h.CollectEvery
	if mirrorEvery <= 0 {
		mirrorEvery = 30 * time.Second
	}
	if collectEvery <= 0 {
		collectEvery = 5 * time.Minute
	}
	go func() {
		<-ctx.Done()
		h.runner().Stop(wait)
	}()
	go func() {
		t := time.NewTicker(mirrorEvery)
		defer t.Stop()
		for {
			moved, err := h.mirrorPass(ctx, true)
			if ctx.Err() == nil {
				h.auditFailure("", "git-mirror", "mirror", err)
			}
			for _, name := range moved {
				go h.tellRooms(ctx, name)
			}
			if len(moved) > 0 {
				h.observed()
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	go func() {
		t := time.NewTicker(PackEvery)
		defer t.Stop()
		for {
			h.PackAll(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	go func() {
		t := time.NewTicker(collectEvery)
		defer t.Stop()
		var swept time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			for _, r := range h.Rooms.Attached() {
				if r.Git && !h.sameMachine(r) {
					_, err := h.Collect(ctx, r.Name)
					if ctx.Err() == nil {
						h.auditFailure(r.Name, "git-collected", "collect:"+r.Name, err)
					}
				}
			}
			h.observed()
			_, err := h.ExpireStashes(ctx)
			if ctx.Err() == nil {
				h.auditFailure("", "git-stash-expiry", "stash-expiry", err)
			}
			if time.Since(swept) >= SweepEvery {
				swept = time.Now()
				err := h.SweepAll(ctx)
				if ctx.Err() == nil {
					h.auditFailure("", "git-branch-sweep", "branch-sweep", err)
				}
			}
		}
	}()
}

func (h *Hub) observed() {
	if h.Observed != nil {
		h.Observed()
	}
}

// tellRooms asks every attached room that takes git to sync a repository whose mirror moved.
func (h *Hub) tellRooms(ctx context.Context, name string) {
	for _, r := range h.Rooms.Attached() {
		if !r.Git || h.sameMachine(r) {
			continue
		}
		res := h.remember(h.askRoom(ctx, r.Name, name, false))
		var err error
		if res.State == "failed" {
			err = errors.New(name + ": " + res.Detail)
		}
		h.auditFailure(r.Name, "git-sync", "tell:"+r.Name+":"+name, err)
	}
}

// SameMachine is what the status says of the room that shares the hub's own disk.
const SameMachine = "same machine as the hub, skipped"

// sameMachine is the room whose hello Host is this hub's own hostname. It shares the checkout's
// disk, so syncing it is pointless, and on a hub whose checkout is under the room's git root it
// would sync into the checkout @merge writes.
func (h *Hub) sameMachine(r RoomInfo) bool {
	return h.SelfHost != "" && r.Host != "" && strings.EqualFold(h.SelfHost, r.Host)
}

// auditFailure records a failure only when it CHANGES. A room whose collect keeps failing would
// otherwise write a row every five minutes against a capped log. The first failure is written,
// and so is the recovery. Repeats of the same words are held in memory. A nil err is a success.
func (h *Hub) auditFailure(room, kind, key string, err error) {
	h.mu.Lock()
	if h.failing == nil {
		h.failing = map[string]string{}
	}
	prev, was := h.failing[key]
	switch {
	case err == nil && was:
		delete(h.failing, key)
		h.mu.Unlock()
		h.audit(room, kind, "recovered")
	case err == nil:
		h.mu.Unlock()
	case was && prev == err.Error():
		h.mu.Unlock()
	default:
		h.failing[key] = err.Error()
		h.mu.Unlock()
		h.audit(room, kind, "failed: "+err.Error())
	}
}

// HubStatus is what the hub knows, for the board and the CLI.
type HubStatus struct {
	Repos  []Repo                `json:"repos"`
	Mirror []MirrorState         `json:"mirror"`
	Rooms  map[string]*RoomState `json:"rooms"`
}

func (h *Hub) Status() HubStatus {
	repos, _ := h.Repos()
	h.mu.Lock()
	defer h.mu.Unlock()
	st := HubStatus{Repos: repos, Rooms: map[string]*RoomState{}}
	for _, m := range h.mirror {
		st.Mirror = append(st.Mirror, m)
	}
	sort.Slice(st.Mirror, func(i, j int) bool { return st.Mirror[i].Name < st.Mirror[j].Name })
	for k, v := range h.rooms {
		cp := *v
		cp.shape()
		st.Rooms[k] = &cp
	}
	return st
}
