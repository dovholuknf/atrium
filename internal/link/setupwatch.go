package link

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

// Whether the rooms are set up alike, which the rooms pill says.
//
// Two rooms had atrium's claude hooks missing from settings.json for hours and
// nothing on the board said so: activity, subagent counts and the message
// channel were quietly inert on them. The hub now asks each attached room for
// its setup facts and puts them on the room's row of `rooms`, so the pill, its
// tooltip and the rooms page all draw from one answer.
//
// ── nothing new on the room ──────────────────────────────
//
// The facts are read from endpoints a room already has: `GET /v1/hooks` (the
// report the board's hooks dialog draws), `GET /v1/health` (the build id, and
// the go version it was built with) and `GET /v1/harnesses` (its runners). A
// second way to fetch the same facts would be a second answer to drift.
//
// ── when ─────────────────────────────────────────────────
//
// Off the hot path: a ticker looks at who is attached, checks a room it has no
// facts for or that re-attached since, and re-checks the rest every
// setupEvery. Nothing a request waits on ever asks a room.
//
// A room that does not answer is "not answering", which is a different thing
// from a setup problem and is never reported as one.

const (
	// setupEvery is how stale a room's facts may get before they are read again.
	setupEvery = 5 * time.Minute
	// setupTick is how often attachment is looked at, so a room that just attached is read in seconds, not minutes.
	setupTick = 15 * time.Second
	// setupBound is how long one room has to answer all three reads.
	setupBound = 10 * time.Second
)

type setupWatch struct {
	mu    sync.Mutex
	facts map[string]*wire.RoomSetup
	// tip is the hub's agent pack and the mirror's tip of it at the last look, so a move is told to the rooms.
	tip string
}

// setupFor is the facts to put on a room's row, or nil when none were read yet.
func (p *Proxy) setupFor(room string) *wire.RoomSetup {
	p.setup.mu.Lock()
	defer p.setup.mu.Unlock()
	f := p.setup.facts[wire.KeyOf(room)]
	if f == nil {
		return nil
	}
	c := *f
	return &c
}

// RunSetupWatch reads attached rooms' setup until ctx ends.
func (p *Proxy) RunSetupWatch(ctx context.Context) {
	t := time.NewTicker(setupTick)
	defer t.Stop()
	for {
		p.setupSweep(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// setupSweep checks every attached room that is due, and says `rooms` if anything a board draws changed.
func (p *Proxy) setupSweep(ctx context.Context, now time.Time) {
	p.watchPackTip(ctx)
	var due []wire.Attached
	live := map[string]bool{}
	p.setup.mu.Lock()
	for _, a := range p.hub.Rooms() {
		k := wire.KeyOf(a.Name)
		live[k] = true
		f := p.setup.facts[k]
		if f == nil || !f.Since.Equal(a.Since) || now.Sub(f.Checked) >= setupEvery {
			due = append(due, a)
		}
	}
	// A room that left takes its facts with it, so it is read fresh when it returns.
	for k := range p.setup.facts {
		if !live[k] {
			delete(p.setup.facts, k)
		}
	}
	p.setup.mu.Unlock()

	var wg sync.WaitGroup
	changed := make(chan bool, len(due))
	for _, a := range due {
		wg.Add(1)
		go func(a wire.Attached) {
			defer wg.Done()
			changed <- p.checkSetup(ctx, a)
		}(a)
	}
	wg.Wait()
	close(changed)
	for c := range changed {
		if c {
			p.feeds.roomsChanged()
			return
		}
	}
}

// checkSetup reads one room and stores what it said. True when what a board draws changed.
func (p *Proxy) checkSetup(ctx context.Context, a wire.Attached) bool {
	ctx, cancel := context.WithTimeout(ctx, setupBound)
	defer cancel()
	f := p.readSetup(ctx, a.Name)
	f.Since = a.Since
	f.Issues = p.setupIssues(ctx, f)
	k := wire.KeyOf(a.Name)
	p.setup.mu.Lock()
	defer p.setup.mu.Unlock()
	if p.setup.facts == nil {
		p.setup.facts = map[string]*wire.RoomSetup{}
	}
	old := p.setup.facts[k]
	// One failed read must not drop what the last good one said: the row vanished and came back on the next read.
	if old != nil && old.Answering && !f.Answering && f.Checked.Sub(old.Checked) < 3*setupEvery {
		return false
	}
	p.setup.facts[k] = f
	return old == nil || steadySetup(*old) != steadySetup(*f)
}

// steadySetup is the facts without the moment they were read, to compare by.
func steadySetup(s wire.RoomSetup) string {
	s.Checked = time.Time{}
	b, _ := json.Marshal(s)
	return string(b)
}

// readSetup asks the room. A room that fails any of the three reads is not answering.
func (p *Proxy) readSetup(ctx context.Context, room string) *wire.RoomSetup {
	f := &wire.RoomSetup{Checked: time.Now().UTC()}
	var hooks struct {
		Missing    int      `json:"missing"`
		Unreadable string   `json:"unreadable"`
		TwoGates   bool     `json:"two_gates"`
		CardGuard  bool     `json:"card_guard"`
		FoldRows   []string `json:"fold_rows"`
		FoldInto   string   `json:"fold_into"`
		Hooks      []struct {
			Stale     bool `json:"stale"`
			Installed bool `json:"installed"`
			Optional  bool `json:"optional"`
			Fold      bool `json:"fold"`
		} `json:"hooks"`
	}
	var health struct {
		Build  string `json:"build"`
		Code   string `json:"code"`
		Commit string `json:"commit"`
		Go     string `json:"go"`
	}
	var harnesses struct {
		Harnesses []struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
			Found   string `json:"found"`
		} `json:"harnesses"`
	}
	if p.setupGet(ctx, room, "/v1/hooks", &hooks) != nil ||
		p.setupGet(ctx, room, "/v1/health", &health) != nil {
		return f
	}
	// A room too old to list its runners still has a setup worth checking.
	_ = p.setupGet(ctx, room, "/v1/harnesses", &harnesses)
	var check struct {
		Issues []wire.SetupIssue   `json:"issues"`
		Packs  *[]wire.PackVersion `json:"packs"`
	}
	_ = p.setupGet(ctx, room, "/v1/setup-check", &check)
	f.Checklist = check.Issues
	if check.Packs != nil {
		f.Packs, f.PacksKnown = *check.Packs, true
	}
	f.Answering = true
	f.HooksMissing, f.HooksUnreadable = hooks.Missing, hooks.Unreadable
	f.HooksTwoGates = hooks.TwoGates
	if len(hooks.FoldRows) > 0 {
		f.HooksFoldRows, f.HooksFoldInto = hooks.FoldRows, hooks.FoldInto
	}
	f.NoCardGuard = !hooks.CardGuard
	for _, h := range hooks.Hooks {
		if h.Stale {
			f.HooksStale++
		}
		if h.Stale && h.Fold && len(hooks.FoldRows) > 0 {
			f.HooksFolded++
		}
		if !h.Installed && !h.Optional {
			f.HooksAbsent++
		}
	}
	f.Build, f.Go = health.Build, health.Go
	f.Code, f.Commit = health.Code, health.Commit
	for _, h := range harnesses.Harnesses {
		if h.Enabled && h.Found != "" {
			f.Runners = append(f.Runners, h.ID)
		}
	}
	sort.Strings(f.Runners)
	return f
}

func (p *Proxy) setupGet(ctx context.Context, room, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+hostFor(room)+path, nil)
	if err != nil {
		return err
	}
	res, err := p.roomClient(room).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		return wire.ErrStatus(res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}

// setupIssues names what is wrong with an answering room.
func (p *Proxy) setupIssues(ctx context.Context, f *wire.RoomSetup) []wire.SetupIssue {
	issues := []wire.SetupIssue{}
	if !f.Answering {
		return issues
	}
	switch {
	case f.HooksUnreadable != "":
		issues = append(issues, wire.SetupIssue{Kind: "hooks",
			Text: "claude settings.json cannot be read, so atrium cannot check its hooks"})
	default:
		// The two-gates row is counted once in Missing. It gets its own text, and the count of the rest excludes it.
		missing := f.HooksMissing
		if f.HooksTwoGates {
			issues = append(issues, wire.SetupIssue{Kind: "hooks",
				Text: "two permission gates: atrium-perm-hook.ps1 and atrium hook. every tool call asks twice"})
			missing--
		}
		if f.HooksFolded > 0 {
			issues = append(issues, wire.SetupIssue{Kind: "hooks",
				Text: fmt.Sprintf("PreToolUse is in %d rows, fix folds them into 1", len(f.HooksFoldRows)),
				Tip:  "fix takes out\n- " + strings.Join(f.HooksFoldRows, "\n- ") + "\nand writes\n+ " + f.HooksFoldInto})
			missing -= f.HooksFolded
		}
		stale := f.HooksStale - f.HooksFolded
		if missing > 0 {
			// Missing counts every row to fix, so a stale row is in it once already and is said only as stale.
			var parts []string
			if f.HooksAbsent > 0 {
				parts = append(parts, fmt.Sprintf("%d missing", f.HooksAbsent))
			}
			if stale > 0 {
				parts = append(parts, fmt.Sprintf("%d stale", stale))
			}
			if rest := missing - f.HooksAbsent - stale; rest > 0 {
				parts = append(parts, fmt.Sprintf("%d to fix", rest))
			}
			issues = append(issues, wire.SetupIssue{Kind: "hooks", Text: "atrium claude hooks: " + strings.Join(parts, ", ")})
		}
	}
	if f.NoCardGuard {
		issues = append(issues, wire.SetupIssue{Kind: "hooks",
			Text: "cards here run without atrium's guard, so plain Claude subagents are not refused. update this room's atrium"})
	}
	for _, c := range f.Checklist {
		c.Kind = "checklist"
		issues = append(issues, c)
	}
	return append(issues, packIssues(ctx, f, p.packTip, p.hubNamesPack())...)
}

// packTip is the hub mirror's tip of a pack's branch, "" when the mirror cannot say.
func (p *Proxy) packTip(ctx context.Context, repo, branch string) string {
	g := p.git()
	if g == nil || repo == "" {
		return ""
	}
	sha, _, _ := g.Store().BranchSHA(ctx, repo, branch)
	return sha
}

// hubNamesPack is whether this hub has a default agent pack, so a room without one is told so only where one is meant.
func (p *Proxy) hubNamesPack() bool {
	st := p.roomSpecs()
	if st == nil {
		return false
	}
	repo, _, err := st.AgentPack()
	return err == nil && repo != ""
}

// packIssues compares a room's installed packs with the hub mirror's tips. The commit is the version, so there is nothing to
// bump. It is plain information and is never a build difference.
func packIssues(ctx context.Context, f *wire.RoomSetup, tip func(ctx context.Context, repo, branch string) string, hubNames bool) []wire.SetupIssue {
	if !f.PacksKnown {
		return nil
	}
	short := func(c string) string {
		if len(c) > 7 {
			return c[:7]
		}
		return c
	}
	if len(f.Packs) == 0 {
		if hubNames && slices.Contains(f.Runners, "claude") {
			return []wire.SetupIssue{{Kind: "pack", Text: "no agent pack installed. run atrium room setup --apply"}}
		}
		return nil
	}
	var out []wire.SetupIssue
	for _, pk := range f.Packs {
		want := tip(ctx, pk.Repo, pk.Branch)
		if want == "" || want == pk.Commit {
			continue
		}
		out = append(out, wire.SetupIssue{Kind: "pack",
			Text: fmt.Sprintf("agent pack %s, hub has %s", short(pk.Commit), short(want))})
	}
	return out
}

// serveSetupCheck is `POST /_hub/setup-check?room=<name>`: read one room now. The board calls it after a fix, so the pill
// clears when the hooks are written and not five minutes later.
func (p *Proxy) serveSetupCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "that has to be a POST"})
		return
	}
	name := r.URL.Query().Get("room")
	for _, a := range p.hub.Rooms() {
		if wire.KeyOf(a.Name) != wire.KeyOf(name) {
			continue
		}
		if p.checkSetup(r.Context(), a) {
			p.feeds.roomsChanged()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"room": a.Name, "setup": p.setupFor(a.Name)})
		return
	}
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": "no room called " + url.QueryEscape(name) + " is attached"})
}
