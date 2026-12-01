package daemon

import (
	"fmt"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/rules"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/store"
)

// A card's context size, read from its transcript on the reaper's tick.
//
// Every turn re-reads the whole context, so a worker at 300k pays for 300k on
// every turn, and neither the model nor the board says so. The size is the
// keep-alive's own figure, the last main reply's input plus cache writes plus
// cache reads, read by the same `lastReplies.readLastReply`.
//
// NEVER STORED, like activity (docs/runtime/activity-design.md). It lives in a map
// here and dies with the process; the next tick reads it again.
//
// NOBODY IS TOLD. The size marks the card, and past its limit the context cycle
// starts (autocontext.go). There is no notice to a launcher and no line on tool calls.

// ContextSize is a card's context as the board reads it.
type ContextSize struct {
	Tokens int64 `json:"tokens"`
	// Warn is whether it is at or past the card's limit, worked out here so the
	// board and the trigger cannot disagree about the line.
	Warn bool `json:"warn"`
	// ThresholdK is the card's limit in thousands, 0 for none.
	ThresholdK int `json:"threshold_k"`
	// Source is the layer ThresholdK came from: "card", "hub" or "default".
	Source string `json:"source"`
	// Cycle is whether atrium cycles this card's context at the limit.
	Cycle bool `json:"cycle"`
	// OwnK is the card's own limit as stored, 0 when it has none, so the board can show and clear it.
	OwnK int `json:"own_k,omitempty"`
	// CeilingK is the most the card's runner leaves room for, 0 when atrium cannot tell.
	CeilingK int `json:"ceiling_k,omitempty"`
	// WantedK and WantedFrom are the limit the card would have had without the ceiling, set only when the
	// ceiling cut it (Source is then "runner").
	WantedK    int    `json:"wanted_k,omitempty"`
	WantedFrom string `json:"wanted_from,omitempty"`
	// Low says so when the limit is more than a quarter under the built-in default, and from where, so a card
	// held to a small limit shows it from its first read and not only when the cycle fires. Empty otherwise.
	Low string `json:"low,omitempty"`
}

// lowLimitNote is "limit 100k from card" when limitK is more than 25 percent under the built-in claude limit.
func lowLimitNote(limitK int, from string) string {
	if limitK <= 0 || limitK*4 >= rules.DefaultContextLimits()["claude"]*3 {
		return ""
	}
	return fmt.Sprintf("limit %dk from %s", limitK, from)
}

// contextSeen is one card's last read, and what the file looked like then, so
// a transcript that has not changed is not read again.
type contextSeen struct {
	path string
	mod  time.Time
	size int64
	// file is what the transcript said, tokens what read answered with it.
	file   int64
	tokens int64
}

type contextSizes struct {
	// replies is the transcript read cache. The daemon points it at its own.
	replies *cycle.LastReplies
	mu      sync.Mutex
	m       map[string]contextSeen
	// judged is the threshold each card was last held against. A changed
	// threshold is a new look at an unchanged size: a card now under a raised
	// line is re-armed before it grows past it.
	judged map[string]int64
	// session is the session each card's runner last said it started, which
	// is newer than its resume id after a `/clear`. See started.
	session map[string]string
	// startedAt is when each entry in session was heard.
	startedAt map[string]time.Time
	// transcript finds a card's transcript. api.TranscriptPath, swapped in tests.
	transcript func(cwd, sessionID string) string
	// latest finds the newest session in a directory. api.LatestSession, swapped in tests.
	latest func(cwd string) string
	// heard is the card's last statusline figure and when it came, zero when none. Nil hears nothing.
	heard func(taskID string) (int64, time.Time)
}

func newContextSizes() *contextSizes {
	return &contextSizes{replies: &cycle.LastReplies{}, m: map[string]contextSeen{}, judged: map[string]int64{},
		session: map[string]string{}, startedAt: map[string]time.Time{}, transcript: api.TranscriptPath, latest: api.LatestSession}
}

// started records the session a card's runner says it has just started.
//
// A `/clear` starts a new session on the same card, with a new transcript, and
// the resume id does not follow it until the new one has something written:
// the session hook keeps the old id, rightly, and only the next Stop moves it.
// Read by the resume id, the card sat on its old transcript's last size for
// that whole first turn (item 62, sa58: 151k, cleared, 336k with no word).
func (c *contextSizes) started(id, sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session[id] = sessionID
	c.startedAt[id] = time.Now()
}

// sessionOf is the session to read a card's context from: the one its runner
// last started, or its resume id when none has been heard since this process
// began. NOT STORED: a restart resumes the card by its resume id, and the
// session hook says the id again when it comes up.
func (c *contextSizes) sessionOf(t *store.Task) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.session[t.ID]; s != "" {
		return s
	}
	return strings.TrimSpace(t.ResumeID)
}

// judge records the threshold a card is held against, and reports whether it
// differs from the last one.
func (c *contextSizes) judge(id string, limit int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	was, ok := c.judged[id]
	c.judged[id] = limit
	return !ok || was != limit
}

// contextSizeFor is the board's view of a card's context, or an untyped nil.
func (d *Daemon) contextSizeFor(taskID string) any {
	d.ctx.mu.Lock()
	s, ok := d.ctx.m[taskID]
	d.ctx.mu.Unlock()
	if !ok {
		return nil
	}
	t, terr := d.st.Get(taskID)
	if terr != nil {
		t = nil
	}
	l := api.ContextLimitOf(d.st, t)
	limit := int64(l.K) * 1000
	return &ContextSize{Tokens: s.tokens, Warn: limit > 0 && s.tokens >= limit, ThresholdK: l.K, Source: l.From,
		Cycle: limit > 0 && d.cycleSubject(t), OwnK: l.OwnK, CeilingK: l.CeilingK, WantedK: l.WantedK,
		WantedFrom: l.WantedFrom, Low: lowLimitNote(l.K, l.From)}
}

// transcriptOf finds the transcript to read a card's context from, however the card started.
//
// The session its runner last said it started comes first, then its resume id. A resumed card or a fixture
// can have neither on disk yet (the runner's hook has not said, or the id is the one the resume replaced),
// so the newest transcript in its directory is the last resort, which is the one the runner is writing.
//
// A FALLBACK MUST BE WRITTEN SINCE THE SESSION STARTED. Between a `/clear` and the new session's first write the
// resume id and the newest file are both the old conversation, and its last size cycled a card at 58.7k as
// "155k of 151k" (sg4-control, 2026-11-30). A card just cleared reads as nothing until its new file is written.
func (c *contextSizes) transcriptOf(t *store.Task) string {
	cwd := t.Worktree
	if p := c.transcript(cwd, c.sessionOf(t)); p != "" {
		return p
	}
	c.mu.Lock()
	since := c.startedAt[t.ID]
	c.mu.Unlock()
	if p := c.transcript(cwd, t.ResumeID); p != "" && writtenSince(p, since) {
		return p
	}
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	if p := c.transcript(cwd, c.latest(cwd)); p != "" && writtenSince(p, since) {
		return p
	}
	return ""
}

// writtenSince is whether the file at path was written after at, true for a zero at.
func writtenSince(path string, at time.Time) bool {
	if at.IsZero() {
		return true
	}
	info, err := os.Stat(path)
	return err == nil && info.ModTime().After(at)
}

// read is a card's context now, and whether it changed since the last read. A
// card with no transcript reads as zero.
func (c *contextSizes) read(t *store.Task) (int64, bool) {
	path := c.transcriptOf(t)
	if path == "" {
		return 0, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	c.mu.Lock()
	last, ok := c.m[t.ID]
	c.mu.Unlock()
	file := last.file
	if !ok || last.path != path || !last.mod.Equal(info.ModTime()) || last.size != info.Size() {
		r, err := c.replies.ReadLastReply(path)
		if err != nil {
			return 0, false
		}
		file = r.Context
	}
	tokens := file
	// The status line written after the transcript last moved is the newer figure: it has the size after a
	// compaction before any reply says it, and it is the number the operator reads in the terminal.
	if c.heard != nil {
		if used, at := c.heard(t.ID); used > 0 && at.After(info.ModTime()) {
			tokens = used
		}
	}
	c.mu.Lock()
	c.m[t.ID] = contextSeen{path: path, mod: info.ModTime(), size: info.Size(), file: file, tokens: tokens}
	c.mu.Unlock()
	return tokens, !ok || last.tokens != tokens
}

// seen is a card's context as the board last drew it, and whether there is one.
func (c *contextSizes) seen(id string) (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.m[id]
	return s.tokens, ok
}

// forgetSessions drops the started session of every card not in open.
func (c *contextSizes) forgetSessions(open map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.session {
		if !open[id] {
			delete(c.session, id)
			delete(c.startedAt, id)
		}
	}
}

// forgetExcept drops every card not in live, and returns the ones it dropped.
func (c *contextSizes) forgetExcept(live map[string]bool) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var gone []string
	for id := range c.m {
		if !live[id] {
			delete(c.m, id)
			delete(c.judged, id)
			gone = append(gone, id)
		}
	}
	return gone
}

// watchContext reads every live Claude card's context size, marks the card, and
// holds it to its limit: past it, the context cycle starts, and a cycle already on
// the card is poked so a prompt that is due goes now. See autocontext.go.
func (d *Daemon) watchContext() error {
	tasks, err := d.st.List(store.StatusRunning, store.StatusNeedsInput, store.StatusNeedsPermission, store.StatusDone)
	if err != nil {
		return err
	}
	live, open := map[string]bool{}, map[string]bool{}
	for _, t := range tasks {
		// A done card the human still works in keeps its live session, and its size and cycle with it.
		if t.Status == store.StatusDone && d.sup.Get(t.ID) == nil {
			continue
		}
		open[t.ID] = true
		if strings.TrimSpace(t.Worktree) == "" {
			continue
		}
		if h, err := d.st.Harness(t.Runner); err != nil || !shared.IsClaude(h) {
			continue
		}
		// For a runner whose hooks are not wired. See outputat.go.
		if d.outputMoved(t) {
			d.Publish(t.ID)
		}
		tokens, changed := d.ctx.read(t)
		if tokens == 0 {
			// A card just cleared reads as nothing until its new conversation has a reply.
			continue
		}
		live[t.ID] = true
		// Every tick and not only when the size changed: a cycle in flight waits on
		// turns, which move by themselves.
		d.cycleCheck(t, tokens)
		limitK, _ := api.ContextLimitFor(d.st, t)
		if moved := d.ctx.judge(t.ID, int64(limitK)*1000); changed || moved {
			d.Publish(t.ID)
		}
	}
	for _, id := range d.ctx.forgetExcept(live) {
		d.Publish(id)
	}
	d.ctx.forgetSessions(open)
	d.forgetOutput(open)
	return nil
}
