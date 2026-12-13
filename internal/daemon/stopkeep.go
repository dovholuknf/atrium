package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"time"
)

// THE STOP THAT LEAVES RUNNERS UP.
//
// With `pty_host` on, a runner lives in the host and not in this process, so `atrium stop` stops the daemon and
// leaves every host runner running for the next daemon to reattach. `atrium stop --runners` is today's stop: every
// runner is wound down with its exit keys first. What a stop that leaves runners up must still wait for is the
// work that lives only in this process and lasts seconds, which is the short gate below.

const (
	// reattachLineKey is what a reattached runner's typed line is marked unsure with. The line was in memory, the
	// operator may have half a command on it, and only Enter or control-c proves it empty.
	reattachLineKey = "a daemon restart, which loses what was typed"
)

// gatePoll is how often the short gate looks again, and gateGiveUp how long it waits before it says who holds it
// and stops anyway. The Daemon's own fields of the same names shorten them for a test.
const (
	defaultGatePoll   = 250 * time.Millisecond
	defaultGateGiveUp = 20 * time.Second
	// launchGateGiveUp is the longer bound for a held launch or a new-context cycle, which a cold resume or a
	// worktree clone can keep past 20s.
	launchGateGiveUp = 90 * time.Second
	// StopGateGiveUp is exported so a restarter waiting on this stop can outlast it.
	StopGateGiveUp = launchGateGiveUp
)

// leavesRunnersUp reports whether this stop ends fewer runners than the room holds, which is when the gate and the
// in-job refusal apply.
func (d *Daemon) leavesRunnersUp(runners bool) bool {
	if runners {
		return false
	}
	for _, r := range d.sup.all() {
		if hostOf(r) != nil {
			return true
		}
	}
	for _, r := range d.sup.allShells() {
		if hostOf(r) != nil {
			return true
		}
	}
	return false
}

// shortGate waits while work that exists only in this process is under way, so a stop that leaves runners up does
// not cut it. Bounded: after gateGiveUp it logs which card holds what and stops anyway, which costs what that work
// costs when a restart cuts it, and never a runner.
func (d *Daemon) shortGate() {
	if d.stopRunners.Load() || !d.leavesRunnersUp(false) {
		return
	}
	poll, giveUp := d.gatePoll, d.gateGiveUp
	if poll <= 0 {
		poll = defaultGatePoll
	}
	override := giveUp > 0
	start := time.Now()
	var last string
	for {
		why := d.gateBusy()
		if why == "" {
			return
		}
		if !override {
			giveUp = gateBound(why)
		}
		deadline := start.Add(giveUp)
		if why != last {
			log.Printf("[atrium] the stop is waiting for %s", why)
			d.ap.Broadcast("stop-hold", map[string]any{"why": why, "until": deadline.UTC().Format(time.RFC3339),
				"wait_seconds": int(giveUp / time.Second)})
			last = why
		}
		if time.Now().After(deadline) {
			log.Printf("[atrium] gave up waiting after %s for %s, stopping anyway. no runner is ended by this",
				giveUp, why)
			return
		}
		time.Sleep(poll)
	}
}

// gateBound is how long the gate waits on what gateBusy named.
func gateBound(why string) time.Duration {
	if strings.HasPrefix(why, "a launch in progress") || strings.HasPrefix(why, "a new-context cycle") {
		return launchGateGiveUp
	}
	return defaultGateGiveUp
}

// gateBusy names what holds the gate, or is empty when nothing does.
func (d *Daemon) gateBusy() string {
	if id := d.Nctx.BusyCard(); id != "" {
		return "a new-context cycle on " + id
	}
	if key := d.launching.HeldKey(); key != "" {
		return "a launch in progress (" + key + ")"
	}
	if d.Wake != nil && !d.Wake.Deliver.TryLock() {
		return "a restart wake being delivered"
	} else if d.Wake != nil {
		d.Wake.Deliver.Unlock()
	}
	for _, rs := range [][]*runner{d.sup.all(), d.sup.allShells()} {
		for _, r := range rs {
			if !r.injectMu.TryLock() {
				return "an injection into " + r.taskID
			}
			r.injectMu.Unlock()
			if !r.pasteMu.TryLock() {
				return "a paste into " + r.taskID
			}
			r.pasteMu.Unlock()
		}
	}
	if n := d.hooksIn.Load(); n > 0 {
		return fmt.Sprintf("%d hook call(s) in flight", n)
	}
	if id := d.pending.waitingCard(); id != "" {
		return "a queued say to be typed into " + id
	}
	return ""
}

// countHook counts a hook call while it is answered, so a stop does not close the listener under one.
func (d *Daemon) countHook(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d.hooksIn.Add(1)
		defer d.hooksIn.Add(-1)
		h(w, r)
	}
}

// shutdownBody is what `atrium stop` may send: whether to end the runners the pty host holds too.
type shutdownBody struct {
	Runners bool `json:"runners"`
}

// hostInJobCause says why a pty host in a job would die with it. The job is inherited down the chain of whatever
// started this room, so the parent is the nearest name there is for it.
func hostInJobCause(ppid int) string {
	return fmt.Sprintf("the pty host is inside a job object that refused breakaway, inherited from the process that "+
		"started this room (its parent was pid %d, usually a terminal tab or a scheduled task)", ppid)
}

// hostInJobRefusal is what a stop answers when the host would die with the job it sits in.
func hostInJobRefusal(ppid int) string {
	return hostInJobCause(ppid) + ", so this restart would end every runner. restart this room once from a jobless " +
		"start (scripts/live start-atrium.ps1, or `atrium run` started by a service), which ends runners once and " +
		"keeps the next restart from ending them. or stop with --runners to end them now"
}

// wantsRunners reads the request's ask to end runners, from the body or `?runners=1`.
func wantsRunners(r *http.Request) bool {
	if truthy(r.URL.Query().Get("runners")) {
		return true
	}
	if r.Body == nil {
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	var b shutdownBody
	_ = json.Unmarshal(raw, &b)
	return b.Runners
}

// handleHostState is `GET /v1/preflight`: what a deploy needs to know before it decides to hold the agents.
func (d *Daemon) handleHostState(w http.ResponseWriter, _ *http.Request) {
	build, _ := d.hostBuild.Load().(string)
	// A runner started before the setting went on lives in this process and ends with it, so a deploy that skips the
	// hold needs to know there are none.
	var held, local int
	stops := []string{}
	for _, r := range append(d.sup.all(), d.sup.allShells()...) {
		if hostOf(r) != nil {
			held++
		} else {
			local++
			if t, err := d.st.Get(r.taskID); err == nil && !slices.Contains(stops, t.DisplayTitle()) {
				stops = append(stops, t.DisplayTitle())
			}
		}
	}
	sort.Strings(stops)
	host := map[string]any{"on": d.st.PtyHostOn(), "in_job": d.hostInJob.Load(), "build": build}
	if d.hostInJob.Load() {
		host["in_job_cause"] = hostInJobCause(os.Getppid())
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"pty_host": host,
		"runners":  map[string]any{"host": held, "in_process": local, "in_process_cards": stops},
	})
}

// allRunnersSurvive is true when there are runners and every runner and shell is held by the pty host, so a stop that was not asked to
// end runners ends none of them.
func (d *Daemon) allRunnersSurvive() bool {
	if d.stopRunners.Load() || !d.leavesRunnersUp(false) {
		return false
	}
	for _, r := range append(d.sup.all(), d.sup.allShells()...) {
		if hostOf(r) == nil {
			return false
		}
	}
	return true
}
