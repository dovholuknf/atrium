package daemon

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// The usage pause.
//
// While an account is at its weekly or five-hour limit (the hub's settings, sent to every room), this room starts no agent on it,
// parks each agent card at the end of the turn that was running, and resumes those cards when the window resets. No
// agent takes a turn for any of it. Cards a person started, or is using, are never touched.
//
// Atrium is not told which account a runner is logged in to, so an account here is a runner kind and its config folder.

const (
	// usageHumanGrace is how long after a person's touch a card is theirs and not held.
	usageHumanGrace = 30 * time.Minute
	// usageSameWindow is how far apart two reset times may be and still name one window.
	usageSameWindow = 2 * time.Minute
)

// usageLimits is what the hub set: the switch, and the two percents. Zero is no limit.
type usageLimits struct {
	On               bool
	Weekly, FiveHour int
}

func (d *Daemon) usageLimits() usageLimits {
	pct := func(key string) int {
		v, err := d.st.Setting(key)
		n, nerr := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || nerr != nil || n < 1 || n > 100 {
			return 0
		}
		return n
	}
	on, err := d.st.Setting(api.SettingUsagePause)
	return usageLimits{On: err == nil && strings.TrimSpace(on) == "on",
		Weekly: pct(store.SettingUsageLimitWeekly), FiveHour: pct(store.SettingUsageLimitFiveHour)}
}

// usageReading is the last figure for one account and window.
type usageReading struct {
	Pct      int
	ResetsAt time.Time
	Seen     time.Time
}

// live is whether the figure still says anything: its window has not reset, or, with no reset time, it is recent.
func (r usageReading) live(now time.Time) bool {
	if r.ResetsAt.IsZero() {
		return now.Sub(r.Seen) < telemetryStaleAfter
	}
	return now.Before(r.ResetsAt)
}

// usageHold is one account at its limit.
type usageHold struct {
	Kind     string    `json:"kind"`
	Runner   string    `json:"runner"`
	Pct      int       `json:"pct"`
	Limit    int       `json:"limit"`
	ResetsAt time.Time `json:"resets_at,omitzero"`
	Since    time.Time `json:"since"`
}

func (h usageHold) text() string {
	kind := "weekly"
	if h.Kind == store.LimitFiveHour {
		kind = "5-hour"
	}
	s := fmt.Sprintf("%s %s usage %d%% >= limit %d%%", h.Runner, kind, h.Pct, h.Limit)
	if !h.ResetsAt.IsZero() {
		s += ", resets " + h.ResetsAt.Local().Format("Mon 15:04")
	}
	return s
}

// usageCard is a card to resume at the lift. Wake is one that was parked already and was sent something meanwhile.
type usageCard struct {
	Account string `json:"account"`
	Wake    bool   `json:"wake,omitempty"`
}

// usagePause is the room's state. Holds and Cards are kept in a setting, so a restart in the middle resumes them.
type usagePause struct {
	mu       sync.Mutex
	readings map[string]map[string]usageReading
	worked   map[string]bool
	lifting  atomic.Bool

	Holds map[string]usageHold `json:"holds"`
	Cards map[string]usageCard `json:"cards"`
}

func newUsagePause() *usagePause {
	return &usagePause{readings: map[string]map[string]usageReading{}, worked: map[string]bool{},
		Holds: map[string]usageHold{}, Cards: map[string]usageCard{}}
}

// note takes one figure. changed is whether the card's own figure moved: an idle card repeats the last one it got, and
// a repeat must not replace what another window says.
func (u *usagePause) note(account, kind string, pct int, resets, now time.Time, changed bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.readings[account] == nil {
		u.readings[account] = map[string]usageReading{}
	}
	next := usageReading{Pct: pct, ResetsAt: resets, Seen: now}
	if !next.live(now) {
		return
	}
	cur, ok := u.readings[account][kind]
	switch {
	case !ok || !cur.live(now):
	case !resets.IsZero() && !cur.ResetsAt.IsZero() && resets.Sub(cur.ResetsAt).Abs() < usageSameWindow:
		next.Pct = max(next.Pct, cur.Pct)
	case !changed:
		return
	}
	u.readings[account][kind] = next
}

// decide sets the holds from the readings and the limits, and answers whether any account went on or off hold.
func (u *usagePause) decide(p usageLimits, now time.Time) (moved bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	next := map[string]usageHold{}
	if p.On {
		for account, kinds := range u.readings {
			for kind, limit := range map[string]int{store.LimitWeekly: p.Weekly, store.LimitFiveHour: p.FiveHour} {
				r, ok := kinds[kind]
				if !ok || limit <= 0 || r.Pct < limit || !r.live(now) {
					continue
				}
				// Both limits reached: the later reset is when work can go on.
				if h, two := next[account]; two && h.ResetsAt.After(r.ResetsAt) {
					continue
				}
				h := usageHold{Kind: kind, Runner: usageRunner(account), Pct: r.Pct, Limit: limit, ResetsAt: r.ResetsAt, Since: now}
				if was, held := u.Holds[account]; held {
					h.Since = was.Since
				}
				next[account] = h
			}
		}
	}
	for account := range next {
		if _, was := u.Holds[account]; !was {
			moved = true
		}
	}
	for account := range u.Holds {
		if _, still := next[account]; !still {
			moved = true
		}
	}
	u.Holds = next
	if len(next) == 0 {
		clear(u.worked)
	}
	return moved
}

func (u *usagePause) any() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.Holds) > 0
}

func (u *usagePause) hold(account string) *usageHold {
	u.mu.Lock()
	defer u.mu.Unlock()
	h, ok := u.Holds[account]
	if !ok {
		return nil
	}
	return &h
}

func (u *usagePause) mark(id string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.worked[id] = true
}

func (u *usagePause) didWork(id string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.worked[id]
}

// due is the cards whose account is off hold.
func (u *usagePause) due() map[string]usageCard {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := map[string]usageCard{}
	for id, c := range u.Cards {
		if _, held := u.Holds[c.Account]; !held {
			out[id] = c
		}
	}
	return out
}

// saveUsage writes the holds and the cards. put and drop change the cards first.
func (d *Daemon) saveUsage(put map[string]usageCard, drop string) {
	u := d.pause
	u.mu.Lock()
	defer u.mu.Unlock()
	for id, c := range put {
		if _, there := u.Cards[id]; !there {
			u.Cards[id] = c
		}
	}
	delete(u.Cards, drop)
	v := ""
	if len(u.Holds) > 0 || len(u.Cards) > 0 {
		b, err := json.Marshal(u)
		if err != nil {
			log.Printf("[atrium] could not write the usage pause: %v", err)
			return
		}
		v = string(b)
	}
	if err := d.st.SetSetting(store.SettingUsagePaused, v); err != nil {
		log.Printf("[atrium] could not keep the usage pause: %v", err)
	}
}

// loadUsage puts back what a restart interrupted.
func (d *Daemon) loadUsage() {
	v, err := d.st.Setting(store.SettingUsagePaused)
	if err != nil || v == "" {
		return
	}
	u := newUsagePause()
	if err := json.Unmarshal([]byte(v), u); err != nil {
		log.Printf("[atrium] could not read the usage pause, treating it as none: %v", err)
		return
	}
	for account, h := range u.Holds {
		u.readings[account] = map[string]usageReading{h.Kind: {Pct: h.Pct, ResetsAt: h.ResetsAt, Seen: h.Since}}
	}
	d.pause = u
}

// usageAccount is the account a runner row spends from, or "" for a runner that reports no limits.
func usageAccount(h *store.Harness, env map[string]string) string {
	switch {
	case h == nil:
		return ""
	case isCodex(h):
		return "codex|" + overEnv(h.Env, env)["CODEX_HOME"]
	case shared.IsClaude(h):
		return "claude|" + overEnv(h.Env, env)["CLAUDE_CONFIG_DIR"]
	}
	return ""
}

func usageRunner(account string) string {
	for i := range account {
		if account[i] == '|' {
			return account[:i]
		}
	}
	return account
}

func (d *Daemon) usageAccountOf(t *store.Task) string {
	h, err := d.st.Harness(t.Runner)
	if err != nil {
		return ""
	}
	return usageAccount(h, t.LaunchEnv)
}

// noteUsage takes a card's figure as it arrives, so a launch is refused from the post that crossed the limit.
func (d *Daemon) noteUsage(taskID, kind string, l *Limit, changed bool) {
	if !d.usageLimits().On {
		return
	}
	t, err := d.st.Get(taskID)
	if err != nil {
		return
	}
	account := d.usageAccountOf(t)
	if account == "" {
		return
	}
	now := d.act.now()
	d.pause.note(account, kind, l.Pct, l.ResetsAt, now, changed)
	d.usageDecide(now)
}

// usageDecide sets the holds, and tells the board and the held messages when one began or ended.
func (d *Daemon) usageDecide(now time.Time) {
	if !d.pause.decide(d.usageLimits(), now) {
		return
	}
	d.saveUsage(nil, "")
	d.pause.mu.Lock()
	for _, h := range d.pause.Holds {
		log.Printf("[atrium] usage pause: %s", h.text())
	}
	if len(d.pause.Holds) == 0 {
		log.Printf("[atrium] usage pause: lifted")
	}
	d.pause.mu.Unlock()
	cards, err := d.st.List()
	if err != nil {
		log.Printf("[atrium] could not tell the board about the usage pause: %v", err)
		return
	}
	for _, t := range cards {
		if d.usageAccountOf(t) == "" {
			continue
		}
		if agentLaunched(t) && d.sup.Get(t.ID) != nil && !d.usageHeld(t) {
			d.ReleaseHeld(t.ID)
			continue
		}
		d.Publish(t.ID)
	}
}

// usageHeld is whether this card waits for the reset: an agent's card, on an account at its limit, that no person is
// using. Answering a permission is not using it. Any other touch since the hold began keeps the card out of it.
func (d *Daemon) usageHeld(t *store.Task) bool {
	if t == nil || !d.pause.any() || !agentLaunched(t) || t.SpawnedBy == store.HumanLauncher || !t.PeerTyping {
		return false
	}
	h := d.pause.hold(d.usageAccountOf(t))
	if h == nil {
		return false
	}
	return t.HumanAt == nil || t.HumanVia == ViaPermission ||
		(t.HumanAt.Before(h.Since) && d.act.now().Sub(*t.HumanAt) >= usageHumanGrace)
}

func (d *Daemon) usageHeldID(id string) bool {
	if !d.pause.any() {
		return false
	}
	t, err := d.st.Get(id)
	return err == nil && d.usageHeld(t)
}

// HoldingFrom is the cycle's question with the usage pause added: another agent's words would start a turn.
func (d *Daemon) HoldingFrom(taskID, from string) bool {
	return d.cycleService.HoldingFrom(taskID, from) || (from != "" && d.usageHeldID(taskID))
}

// usageHeldWhy is what the sender of a say to a held card with no session is told, or "".
func (d *Daemon) usageHeldWhy(t *store.Task) string {
	if !d.usageHeld(t) {
		return ""
	}
	return "agents are paused, " + d.pause.hold(d.usageAccountOf(t)).text()
}

// usageWakeLater has the lift resume a parked card that something here would have woken.
func (d *Daemon) usageWakeLater(t *store.Task) {
	d.saveUsage(map[string]usageCard{t.ID: {Account: d.usageAccountOf(t), Wake: true}}, "")
}

// usageRefusal turns away a launch while its account is at a limit. The hub reads LaunchWaits as "try again later".
type usageRefusal struct{ why string }

func (e usageRefusal) Error() string     { return e.why }
func (e usageRefusal) LaunchWaits() bool { return true }

// usageLaunchHeld refuses an agent's launch while its account is at a limit. A person's own launch goes ahead.
func (d *Daemon) usageLaunchHeld(req shared.LaunchRequest) error {
	if !d.pause.any() {
		return nil
	}
	name := req.Harness
	if name == "" {
		name = "claude"
	}
	h, err := d.st.Harness(name)
	if err != nil {
		return nil
	}
	if hold := d.pause.hold(usageAccount(h, req.Env)); hold != nil {
		return usageRefusal{"not launched, agents are paused: " + hold.text()}
	}
	return nil
}

// usageHoldFor is the hold a card's account is under, for the board.
func (d *Daemon) usageHoldFor(taskID string) any {
	if !d.pause.any() {
		return nil
	}
	t, err := d.st.Get(taskID)
	if err != nil {
		return nil
	}
	h := d.pause.hold(d.usageAccountOf(t))
	if h == nil {
		return nil
	}
	return struct {
		usageHold
		Text string `json:"text"`
	}{*h, h.text()}
}

// usageTurnEnded marks a card whose turn ended under a hold, so the next tick parks it.
func (d *Daemon) usageTurnEnded(t *store.Task) {
	if d.usageHeld(t) {
		d.pause.mark(t.ID)
	}
}

// usageMidWork is a card that stopped with its job unfinished. Done, blocked on an answer and reported are not.
func usageMidWork(t *store.Task) bool {
	return t.Status == store.StatusNeedsInput && (t.OwesReport() || (t.OwedAt == nil && t.ReportedAt == nil))
}

// usageTick runs beside parkIdle: it parks what reached the end of a turn, and resumes what a reset let go.
func (d *Daemon) usageTick(now time.Time) {
	d.usageDecide(now)
	if d.pause.any() {
		cards, err := d.st.List(store.StatusRunning, store.StatusNeedsInput, store.StatusNeedsPermission)
		if err != nil {
			log.Printf("[atrium] could not read the cards to pause: %v", err)
		}
		for _, t := range cards {
			if d.sup.Get(t.ID) == nil || !d.usageHeld(t) {
				continue
			}
			if t.Status == store.StatusRunning || t.Status == store.StatusNeedsPermission || d.act.midTurn(t.ID) || d.act.onSubagents(t.ID) {
				d.pause.mark(t.ID)
				continue
			}
			if !d.pause.didWork(t.ID) || !usageMidWork(t) || d.parkRefusal(t) != "" {
				continue
			}
			// Kept before the wind-down, so a restart in the middle still resumes it.
			d.saveUsage(map[string]usageCard{t.ID: {Account: d.usageAccountOf(t)}}, "")
			if d.windDownPark(t, map[string]any{"by": "usage"}, nil, store.CauseUsage) {
				log.Printf("[atrium] %s is parked until its account's usage resets", t.DisplayTitle())
			}
		}
	}
	due := d.pause.due()
	if len(due) == 0 || !d.pause.lifting.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer d.pause.lifting.Store(false)
		for id, c := range due {
			d.usageLift(id, c)
		}
	}()
}

// usageLift resumes one card. One that is no longer parked was resumed by a person, and is only forgotten.
func (d *Daemon) usageLift(id string, c usageCard) {
	if _, going := d.idle.parking.Load(id); going || d.pause.hold(c.Account) != nil {
		return
	}
	defer d.saveUsage(nil, id)
	t, err := d.st.Get(id)
	if err != nil || !small.IsParked(t) || t.Status == store.StatusPaused || (t.Status == store.StatusDone && !c.Wake) {
		return
	}
	if err := d.unpark(id, "usage"); err != nil {
		log.Printf("[atrium] could not resume %s after the usage pause: %v", t.DisplayTitle(), err)
		_ = d.st.SetWhy(id, "the usage pause ended and this card did not resume: "+err.Error())
		d.Publish(id)
		return
	}
	if c.Wake {
		return
	}
	m, err := d.st.QueueMessage(id, "[atrium] You were paused at the end of your last turn because the account reached "+
		"its usage limit. The limit has cleared. Carry on where you stopped.")
	if err != nil {
		log.Printf("[atrium] could not tell %s to carry on: %v", t.DisplayTitle(), err)
		return
	}
	_ = d.st.SetMessageCause(m.ID, store.DeliveryNotice)
}
