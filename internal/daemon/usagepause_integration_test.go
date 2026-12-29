//go:build integration

package daemon

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// usageRig is a room at a 90% weekly and 80% five-hour limit, on a clock the test moves.
type usageRig struct {
	*Daemon
	clock time.Time
}

func newUsageRig(t *testing.T) *usageRig {
	t.Helper()
	u := &usageRig{Daemon: testDaemon(t), clock: time.Now()}
	quickPark(t, u.Daemon)
	u.act.now = func() time.Time { return u.clock }
	setUsageLimits(t, u.Daemon, "on", "90", "80")
	return u
}

func setUsageLimits(t *testing.T, d *Daemon, on, weekly, five string) {
	t.Helper()
	for k, v := range map[string]string{api.SettingUsagePause: on, store.SettingUsageLimitWeekly: weekly,
		store.SettingUsageLimitFiveHour: five} {
		if err := d.st.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
}

// post is a statusline's figures for a card, a minute after the last.
func (u *usageRig) post(card *store.Task, weekly, five int, weeklyReset, fiveReset time.Time) {
	u.clock = u.clock.Add(time.Minute)
	u.onTelemetry(TelemetryEvent{TaskID: card.ID,
		Weekly:   &LimitEvent{Pct: weekly, ResetsAt: weeklyReset.Format(time.RFC3339)},
		FiveHour: &LimitEvent{Pct: five, ResetsAt: fiveReset.Format(time.RFC3339)}})
}

// working is an agent card in the middle of a turn.
func (u *usageRig) working(t *testing.T, name string) *store.Task {
	t.Helper()
	return idleAgent(t, u.Daemon, name, store.StatusRunning)
}

func (u *usageRig) endTurn(t *testing.T, id string) {
	t.Helper()
	u.turnEndedBecause(id, store.WaitingStarted)
}

func TestUsageHoldFollowsTheLimits(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	five, week := now.Add(2*time.Hour), now.Add(72*time.Hour)
	on := usageLimits{On: true, Weekly: 90, FiveHour: 80}
	type post struct {
		kind    string
		pct     int
		resets  time.Time
		changed bool
	}
	cases := []struct {
		name   string
		limits usageLimits
		posts  []post
		at     time.Time
		want   string
	}{
		{"under both", on, []post{{store.LimitWeekly, 89, week, true}, {store.LimitFiveHour, 79, five, true}}, now, ""},
		{"at the weekly limit", on, []post{{store.LimitWeekly, 90, week, true}}, now, store.LimitWeekly},
		{"at the five-hour limit", on, []post{{store.LimitFiveHour, 80, five, true}}, now, store.LimitFiveHour},
		{"at both, the later reset", on, []post{{store.LimitFiveHour, 95, five, true}, {store.LimitWeekly, 95, week, true}}, now, store.LimitWeekly},
		{"the window reset", on, []post{{store.LimitFiveHour, 95, five, true}}, five, ""},
		{"the switch is off", usageLimits{Weekly: 90}, []post{{store.LimitWeekly, 99, week, true}}, now, ""},
		{"no limit set", usageLimits{On: true}, []post{{store.LimitWeekly, 100, week, true}}, now, ""},
		{"a lower figure for one window", on, []post{{store.LimitWeekly, 92, week, true}, {store.LimitWeekly, 40, week, true}}, now, store.LimitWeekly},
		{"an idle card repeats another window", on, []post{{store.LimitWeekly, 92, week, true}, {store.LimitWeekly, 10, week.Add(time.Hour), false}}, now, store.LimitWeekly},
		{"a new figure from another window", on, []post{{store.LimitWeekly, 92, week, true}, {store.LimitWeekly, 10, week.Add(time.Hour), true}}, now, ""},
		{"no reset time, lapsed", on, []post{{store.LimitWeekly, 92, time.Time{}, true}}, now.Add(telemetryStaleAfter), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := newUsagePause()
			for _, p := range c.posts {
				u.note("claude|", p.kind, p.pct, p.resets, now, p.changed)
			}
			u.decide(c.limits, c.at)
			got := ""
			if h := u.hold("claude|"); h != nil {
				got = h.Kind
			}
			if got != c.want {
				t.Fatalf("held on %q, want %q", got, c.want)
			}
		})
	}
}

func TestUsageLimitRefusesAgentLaunches(t *testing.T) {
	t.Parallel()
	u := newUsageRig(t)
	card := u.working(t, "w")
	u.post(card, 92, 10, u.clock.Add(72*time.Hour), u.clock.Add(2*time.Hour))

	_, err := u.launchFromJSON([]byte(`{"harness":"claude","cwd":"/nowhere","spawned_by":"boss"}`))
	if err == nil || !strings.Contains(err.Error(), "weekly usage 92% >= limit 90%, resets ") {
		t.Fatalf("an agent's launch answered %v", err)
	}
	if later, ok := err.(interface{ LaunchWaits() bool }); !ok || !later.LaunchWaits() {
		t.Fatal("the refusal does not say it is for now")
	}
	if _, err := u.launchFromJSON([]byte(`{"harness":"claude","cwd":"/nowhere"}`)); err != nil && strings.Contains(err.Error(), "paused") {
		t.Fatalf("a person's launch was refused by the pause: %v", err)
	}
	if err := u.usageLaunchHeld(shared.LaunchRequest{Harness: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/other"}}); err != nil {
		t.Fatalf("another account's launch was refused: %v", err)
	}
}

func TestUsagePauseParksAtTheTurnEndAndResumesAtTheReset(t *testing.T) {
	t.Parallel()
	u := newUsageRig(t)
	worker, idle := u.working(t, "worker"), idleAgent(t, u.Daemon, "idle", store.StatusNeedsInput)
	person := peerCard(t, u.Daemon, "person")
	if err := u.st.SetStatus(person.ID, store.StatusRunning); err != nil {
		t.Fatal(err)
	}
	liveRunner(u.Daemon, person.ID)
	reset := u.clock.Add(2 * time.Hour)
	u.post(worker, 20, 85, u.clock.Add(72*time.Hour), reset)

	u.usageTick(u.clock)
	if u.sup.Get(worker.ID) == nil || parkedNow(t, u.Daemon, worker.ID) {
		t.Fatal("the worker was stopped in the middle of its turn")
	}
	u.endTurn(t, worker.ID)
	u.endTurn(t, person.ID)
	u.usageTick(u.clock)
	if !settles(t, u.Daemon, worker.ID) {
		t.Fatal("the worker was not parked at the end of its turn")
	}
	for _, c := range []*store.Task{idle, person} {
		if u.sup.Get(c.ID) == nil || parkedNow(t, u.Daemon, c.ID) {
			t.Fatalf("%s was touched", c.WireName)
		}
	}

	// A restart in the middle keeps the hold and the card.
	u.pause = newUsagePause()
	u.loadUsage()
	if !u.pause.any() || len(u.pause.Cards) != 1 {
		t.Fatalf("after a restart the state is %+v", u.pause.Cards)
	}

	launched := make(chan string, 4)
	u.wakeLaunch = func(req shared.LaunchRequest) (*store.Task, error) {
		launched <- req.TaskID
		return u.st.Get(req.TaskID)
	}
	u.usageTick(u.clock)
	if len(launched) != 0 || len(u.pause.due()) != 0 {
		t.Fatal("a card was resumed before the reset")
	}
	u.clock = reset.Add(time.Minute)
	u.usageTick(u.clock)
	testwait.Eventually(t, 5*time.Second, "the worker to be told to carry on", func() bool {
		msgs, _ := u.st.PendingMessages(worker.ID)
		return len(msgs) == 1 && strings.Contains(msgs[0].Text, "Carry on")
	})
	testwait.Eventually(t, 5*time.Second, "the list to empty", func() bool {
		v, _ := u.st.Setting(store.SettingUsagePaused)
		return v == ""
	})
	if id := <-launched; id != worker.ID || len(launched) != 0 {
		t.Fatalf("resumed %s and %d more, want only the worker", id, len(launched))
	}
}

func TestUsagePauseLeavesAPersonsCardAlone(t *testing.T) {
	t.Parallel()
	u := newUsageRig(t)
	card := u.working(t, "w")
	u.post(card, 95, 10, u.clock.Add(72*time.Hour), u.clock.Add(2*time.Hour))
	if !u.usageHeldID(card.ID) {
		t.Fatal("the card is not held")
	}
	if err := u.st.TouchHuman(card.ID, ViaPermission, u.clock); err != nil {
		t.Fatal(err)
	}
	if !u.usageHeldID(card.ID) {
		t.Fatal("an answered permission took the card out of the hold")
	}
	if err := u.st.TouchHuman(card.ID, ViaTyped, u.clock.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if u.usageHeldID(card.ID) {
		t.Fatal("a card a person is typing in is held")
	}
}

// Words for a parked card wait for the reset, which then wakes it, and are not lost.
func TestUsagePauseKeepsASayForAParkedCard(t *testing.T) {
	t.Parallel()
	u := newUsageRig(t)
	launcher, worker := launchedPair(t, u.Daemon)
	if err := u.st.SetTags(worker.ID, []string{OriginAgentTag}); err != nil {
		t.Fatal(err)
	}
	if err := u.parkCard(worker.ID, store.StatusNeedsInput, nil); err != nil {
		t.Fatal(err)
	}
	u.post(launcher, 95, 10, u.clock.Add(72*time.Hour), u.clock.Add(2*time.Hour))
	launched := make(chan string, 4)
	u.wakeLaunch = func(req shared.LaunchRequest) (*store.Task, error) {
		launched <- req.TaskID
		return u.st.Get(req.TaskID)
	}
	out, code := tell(t, u.Daemon, launcher.WireName, worker.WireName, "WORDS")
	if note, _ := out["note"].(string); code != http.StatusOK || !strings.Contains(note, "weekly usage 95%") {
		t.Fatalf("answered %d %v", code, out)
	}
	if len(launched) != 0 || len(pendingFrom(t, u.Daemon, worker.ID)) != 1 {
		t.Fatal("the card was woken, or the words were not kept")
	}
	setUsageLimits(t, u.Daemon, "off", "90", "80")
	u.usageTick(u.clock)
	testwait.Eventually(t, 5*time.Second, "the card to be resumed", func() bool {
		got, err := u.st.Get(worker.ID)
		return err == nil && !small.IsParked(got) && len(launched) == 1
	})
}
