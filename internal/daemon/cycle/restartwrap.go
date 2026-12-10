package cycle

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

// The restart wrap-up: before a room restart, each working card whose runner the restart ends is given time to reach
// a quiet point. NOTHING IS TYPED: the room reopens the session with its conversation, so a handoff turn buys
// nothing and on a cold cache re-reads the whole context. See docs/changes/r-graceful-room-restart.md.
//
// ONLY A WORKING CARD IS WAITED ON, and only one whose runner dies in the restart. A card at its prompt, waiting on
// a dialog or a human, or finished, is already in the one state that survives a restart. A card whose terminal the
// pty host keeps alive does not stop at all, so it is never waited on.
//
// The wait is bounded, and a card still working when it ends is named in the log and on its history.

// wrapBy is the `by` on the events and wakes the wrap-up writes.
const WrapBy = "restart-wrap"

// wrapLabel goes ahead of what the room types into a card.
var WrapLabel = shared.AtriumLabel("restart:")

// wrapTimings is how often a card is looked at.
type WrapTimings struct{ Poll time.Duration }

// The outcomes of one card.
const (
	WrapReady      = "ready"
	WrapUnanswered = "unanswered"
	// wrapSkipped is a card that was not waited on: it settled first, or its runner went.
	WrapSkipped = "skipped"
)

// restartWrap is the wrap-up under way: one at a time, with the cards waiting for their ack.
type RestartWrap struct {
	Mu      sync.Mutex
	Running bool
	Cancel  context.CancelFunc
	Cur     *WrapRun
	Acks    map[string]chan struct{}
}

// wrapRun is the wrap-up under way, for a second stop to join. rep is written before done is closed.
type WrapRun struct {
	Done     chan struct{}
	Deadline time.Time
	Rep      WrapReport
}

// wrapJoinMargin is how long past the running wrap-up's own deadline a joiner waits before it gives up on it. A
// variable for a test.
var WrapJoinMargin = 5 * time.Second

func NewRestartWrap() *RestartWrap { return &RestartWrap{Acks: map[string]chan struct{}{}} }

// waiting is whether a wrap-up waits on this card's ack.
func (w *RestartWrap) Waiting(taskID string) bool {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	_, ok := w.Acks[taskID]
	return ok
}

// ack records `atrium ready` from a card and says whether one was waited for.
func (w *RestartWrap) Ack(taskID string) bool {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	ch, ok := w.Acks[taskID]
	if !ok {
		return false
	}
	delete(w.Acks, taskID)
	close(ch)
	return true
}

func (w *RestartWrap) Expect(taskID string) chan struct{} {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	ch := make(chan struct{})
	w.Acks[taskID] = ch
	return ch
}

func (w *RestartWrap) Forget(taskID string) {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	delete(w.Acks, taskID)
}

// begin claims the wrap-up, due by deadline. When one is already running it returns that one to join and false.
func (w *RestartWrap) Begin(cancel context.CancelFunc, deadline time.Time) (*WrapRun, bool) {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	if w.Running {
		return w.Cur, false
	}
	w.Running, w.Cancel = true, cancel
	w.Cur = &WrapRun{Done: make(chan struct{}), Deadline: deadline}
	return w.Cur, true
}

// end releases the wrap-up with what it did, and wakes whoever joined it.
func (w *RestartWrap) End(rep WrapReport) {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	run := w.Cur
	w.Running, w.Cancel, w.Cur = false, nil, nil
	if run != nil {
		run.Rep = rep
		close(run.Done)
	}
}

// cancelRunning ends the wrap-up under way, if any: the restart is no longer waiting.
func (w *RestartWrap) CancelRunning() {
	w.Mu.Lock()
	cancel := w.Cancel
	w.Mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// WrapReport is what a wrap-up did, cards named by title.
type WrapReport struct {
	Asked      []string `json:"asked,omitempty"`
	Ready      []string `json:"ready,omitempty"`
	Idle       []string `json:"idle,omitempty"`
	Unanswered []string `json:"unanswered,omitempty"`
	Woken      []string `json:"woken,omitempty"`
	WaitedMS   int64    `json:"waited_ms"`
	Cancelled  bool     `json:"cancelled,omitempty"`
	Already    bool     `json:"already,omitempty"`
}

type wrapEnds struct{}

// WrapEndsRunners marks a wrap-up whose restart ends every runner, host-held or not.
func WrapEndsRunners(ctx context.Context) context.Context {
	return context.WithValue(ctx, wrapEnds{}, true)
}

// wrapCandidate is a card that is working and whose runner the restart ends.
func (d *Service) WrapCandidate(ctx context.Context, t *store.Task) bool {
	if !d.CycleSubject(t) || t.Status != store.StatusRunning || d.Nctx.Get(t.ID) != nil {
		return false
	}
	if ends, _ := ctx.Value(wrapEnds{}).(bool); !ends && d.Hk.RunnerSurvives != nil && d.Hk.RunnerSurvives(t.ID) {
		return false
	}
	return !d.Act.DialogOpen(t.ID) && d.NcBusy(t.ID)
}

// wrapUpForRestart waits for every working card the restart ends to reach a quiet point (at most wait) and returns
// what happened. It types nothing and queues nothing. The caller then restarts.
func (d *Service) WrapUpForRestart(ctx context.Context, wait time.Duration, why string) (rep WrapReport) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	run, mine := d.Wrap.Begin(cancel, time.Now().Add(wait))
	if !mine {
		return d.JoinWrapUp(ctx, run)
	}
	defer func() { d.Wrap.End(rep) }()

	start := time.Now()
	var cards []*store.Task
	for _, r := range d.Sup.All() {
		t, err := d.St.Get(r.TaskID())
		if err != nil || t == nil {
			continue
		}
		if d.WrapCandidate(ctx, t) {
			cards = append(cards, t)
		}
	}
	if len(cards) == 0 {
		log.Printf("[atrium] restart wrap-up: no card is working, nothing to wait for")
		return rep
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].ID < cards[j].ID })
	log.Printf("[atrium] restart wrap-up (%s): waiting up to %s for %d working card(s) to reach a quiet point",
		logLine(shared.OrWord(why, "no reason given")), wait, len(cards))

	tctx, tcancel := context.WithTimeout(ctx, wait)
	defer tcancel()
	type result struct {
		T       *store.Task
		Outcome string
	}
	out := make(chan result, len(cards))
	for _, t := range cards {
		go func(t *store.Task) { out <- result{T: t, Outcome: d.WrapCard(tctx, t)} }(t)
	}
	results := make([]result, 0, len(cards))
	for range cards {
		results = append(results, <-out)
	}
	rep.Cancelled = ctx.Err() != nil
	sort.Slice(results, func(i, j int) bool { return results[i].T.ID < results[j].T.ID })

	for _, r := range results {
		title := r.T.DisplayTitle()
		switch r.Outcome {
		case WrapSkipped:
			log.Printf("[atrium] restart wrap-up: %s is gone, left alone", title)
			continue
		case WrapReady:
			rep.Ready = append(rep.Ready, title)
		default:
			rep.Unanswered = append(rep.Unanswered, title)
			if rep.Cancelled {
				log.Printf("[atrium] restart wrap-up: %s was cut off, the wait was ended", title)
			} else {
				log.Printf("[atrium] restart wrap-up: %s was still working after %s", title, wait)
			}
			d.NoteWrapGaveUp(r.T, "was still working after "+wait.String())
		}
		rep.Asked = append(rep.Asked, title)
		if r.Outcome != WrapUnanswered {
			log.Printf("[atrium] restart wrap-up: %s is quiet", title)
		}
	}
	rep.WaitedMS = time.Since(start).Milliseconds()
	if len(rep.Unanswered) > 0 {
		log.Printf("[atrium] restart wrap-up: restarting with %d card(s) still working: %s",
			len(rep.Unanswered), strings.Join(rep.Unanswered, ", "))
	}
	log.Printf("[atrium] restart wrap-up done in %s: %d waited on, %d quiet, %d still working",
		time.Since(start).Round(time.Millisecond), len(rep.Asked), len(rep.Ready), len(rep.Unanswered))
	return rep
}

// NoteWrapGaveUp says on the card's history that the restart did not wait any longer.
func (d *Service) NoteWrapGaveUp(t *store.Task, what string) {
	if err := d.St.AppendEvent(t.ID, store.EventNotified, map[string]any{
		"by": WrapBy, "unanswered": true, "text": "restart: " + what,
	}); err != nil {
		log.Printf("[atrium] could not record the unanswered wrap-up on %s: %v", t.ID, err)
	}
}

// joinWrapUp waits for the wrap-up already running instead of starting another, so a second stop does not skip the
// wait. It is bounded by that wrap-up's own deadline plus a margin, and by ctx. It answers with the same outcome.
func (d *Service) JoinWrapUp(ctx context.Context, run *WrapRun) WrapReport {
	limit := time.Until(run.Deadline) + d.Hk.WrapJoinMargin
	log.Printf("[atrium] restart wrap-up: one is already waiting, joining it for up to %s", limit.Round(time.Millisecond))
	timer := time.NewTimer(limit)
	defer timer.Stop()
	start := time.Now()
	select {
	case <-run.Done:
		rep := run.Rep
		rep.Already = true
		log.Printf("[atrium] restart wrap-up: the one already waiting is over after %s, same outcome",
			time.Since(start).Round(time.Millisecond))
		return rep
	case <-timer.C:
		log.Printf("[atrium] restart wrap-up: the one already waiting did not end within %s, going on", limit)
	case <-ctx.Done():
		log.Printf("[atrium] restart wrap-up: no longer joining the one already waiting: %v", ctx.Err())
	}
	return WrapReport{Already: true, WaitedMS: time.Since(start).Milliseconds()}
}

// wrapCard waits for one card to reach a quiet point: its turn over and stayed over. It types nothing.
func (d *Service) WrapCard(ctx context.Context, t *store.Task) string {
	id := t.ID
	tick := time.NewTicker(d.Hk.WrapTiming.Poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return WrapUnanswered
		case <-tick.C:
		}
		if d.Sup.Get(id) == nil {
			return WrapSkipped
		}
		if !d.NcBusy(id) && d.Act.SinceBusy(id) >= d.Hk.NcTiming.TurnSettle {
			return WrapReady
		}
	}
}

// handleRestartWrap is POST /v1/restart-wrap: the wrap-up alone, answered when it is over. The hub-asked restart
// calls it before it schedules the restarter. `?wait=` is seconds, else the room's setting.
func (d *Service) HandleRestartWrap(w http.ResponseWriter, r *http.Request) {
	if !d.ShutdownAllowed(w, r) {
		return
	}
	wait := d.St.RestartWrapWait()
	if n := ParseSeconds(r.URL.Query().Get("wait")); n > 0 {
		wait = CapWrapWait(n)
	}
	rep := d.WrapUpForRestart(r.Context(), wait, r.URL.Query().Get("why"))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rep)
}

func ParseSeconds(v string) time.Duration {
	var n int
	if _, err := fmt.Sscanf(v, "%d", &n); err != nil || n <= 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}

// capWrapWait holds a typed wait to the setting's own maximum, so a caller cannot ask for longer than the room allows.
func CapWrapWait(n time.Duration) time.Duration {
	if max := store.MaxRestartWrapWaitS * time.Second; n > max {
		log.Printf("[atrium] restart wrap-up: a wait of %s is over the limit, using %s", n, max)
		return max
	}
	return n
}
