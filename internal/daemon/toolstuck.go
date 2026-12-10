package daemon

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/store"
)

// NoticeToolStuck is one tool call running past the setting while its card's processes use no CPU: a wait on
// something that never ends, such as a daemon's pid.
const NoticeToolStuck = "stuck-in-tool"

const (
	toolStuckDefault = 15 * time.Minute
	// toolQuietWindow is how far back the card's CPU is read.
	toolQuietWindow = 5 * time.Minute
	// toolQuietShare is the most of one core the tree may use over the window and still be called quiet.
	toolQuietShare = 0.01
)

type cpuSample struct {
	at time.Time
	ns int64
}

// cardCPU is each card's cumulative tree CPU time, sampled with the memory by cardMemLoop, the one poller of the
// pty host's list. It reads nothing with pty_host off, and an unknown CPU is never quiet.
type cardCPU struct {
	mu sync.Mutex
	by map[string][]cpuSample
}

func (c *cardCPU) record(now time.Time, cur map[string]int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil {
		c.by = map[string][]cpuSample{}
	}
	for id, ns := range cur {
		s := c.by[id]
		for len(s) > 0 && now.Sub(s[0].at) > 2*toolQuietWindow {
			s = s[1:]
		}
		c.by[id] = append(s, cpuSample{now, ns})
	}
	for id := range c.by {
		if _, ok := cur[id]; !ok {
			delete(c.by, id)
		}
	}
}

// quiet reports whether the card's tree used almost no CPU over the last window. False when the samples do not
// reach back that far or the CPU is not known.
func (c *cardCPU) quiet(id string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.by[id]
	if len(s) < 2 || s[len(s)-1].ns == 0 {
		return false
	}
	var from *cpuSample
	for i := range s {
		if now.Sub(s[i].at) >= toolQuietWindow {
			from = &s[i]
		}
	}
	if from == nil {
		return false
	}
	used := s[len(s)-1].ns - from.ns
	return float64(used) < toolQuietShare*float64(toolQuietWindow)
}

func (d *Daemon) toolStuckOn() bool {
	v, err := d.st.Setting(api.SettingStuckInTool)
	return err == nil && strings.TrimSpace(v) == "on"
}

func (d *Daemon) toolStuckAfter() time.Duration {
	v, err := d.st.Setting(store.SettingEscalateIdleToolAfter)
	if err != nil {
		return toolStuckDefault
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return toolStuckDefault
	}
	return time.Duration(n) * time.Minute
}

// toolStuck is a running card whose current tool call has run past the setting while its process tree used almost
// no CPU. It is derived each tick, so the call ending clears it. Nil with the feature off.
func (d *Daemon) toolStuck(t *store.Task, now time.Time) *Escalation {
	if t.Status != store.StatusRunning || !d.toolStuckOn() {
		return nil
	}
	tool, started, ok := d.act.toolSince(t.ID)
	after := d.toolStuckAfter()
	if !ok || now.Sub(started) < after || !d.cpu.quiet(t.ID, now) {
		return nil
	}
	stuck := started.Add(after)
	mins := int(now.Sub(started) / time.Minute)
	return &Escalation{
		Source: NoticeToolStuck, Since: stuck, Count: escalationStep(now.Sub(stuck)), Minutes: mins,
		Text: fmt.Sprintf("%s is STUCK in %s, %d minutes with its processes idle. It is probably waiting on a process that never exits", t.DisplayTitle(), tool, mins),
	}
}
