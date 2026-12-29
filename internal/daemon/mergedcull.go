package daemon

import (
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/text"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// A merged worker is culled without anybody remembering to.
//
// The one trigger is a git `post-merge` hook running `atrium merged --into X`.
// This file answers it: find the workers the merge covered, MARK the ones that
// are finished, and tell their launcher once. The sweep then culls a marked
// worker when its time comes, with every check re-run, so a merge is still not
// an acceptance: the grace period is the window in which to send the work back.
//
// NOTHING HERE LOOKS FOR MERGES ON A TIMER. The hook is the only trigger, and
// the only timer is the per-card `cull_at`.
//
// EVERY REFUSAL HERE IS SILENT TO THE CALLER. `atrium merged` runs inside a git
// hook and must never fail a merge, so an error is logged and the answer is
// still 200.

// WORK CARDS ARE EXITED ON MERGE, WHATEVER THE GRACE. A card launched with close_when_done has lifetime `work`:
// once its branch is merged atrium exits its runner, and leaves the card and the worktree. merged_cull_grace is
// only for those cards too, to mark and reclaim them. A card from atrium_launch has no lifetime, and atrium never
// exits or marks it because of a merge.

// MergedGraceDefault is how long a merged worker stays before it is culled when the operator turns the automatic
// cull on by setting a grace. Unset, the setting is a day (store.DefaultMergedCullGrace), and `off` disables it.
const MergedGraceDefault = 30 * time.Minute

// SettingMergedCullGrace is the daemon setting. Seconds, or `off`.
const SettingMergedCullGrace = store.SettingMergedCullGrace

// mergedGrace reads the grace period, and whether the feature is on. A read
// failure answers off: this ends up removing directories.
func (d *Daemon) mergedGrace() (time.Duration, bool) {
	v, err := d.st.Setting(SettingMergedCullGrace)
	if err != nil {
		return 0, false
	}
	return secondsSetting(strings.TrimSpace(v), store.DefaultMergedCullGrace)
}

// secondsSetting reads seconds, `off` or unset (def). A unit letter rides on the seconds, so "5m" is 5ms, not off:
// text.ParseSeconds reads that as off, and these settings kept the old reading.
func secondsSetting(v, def string) (time.Duration, bool) {
	if v == "" {
		v = def
	}
	if v == "" || v == "off" {
		return 0, false
	}
	secs, err := time.ParseDuration(v + "s")
	if err != nil || secs <= 0 {
		return 0, false
	}
	return secs, true
}

// isWorker says whether a card is one atrium may cull: tagged `atrium:subagent`,
// or launched by an agent with a recorded launcher and not asked to be a
// director. A director is never a worker, tag or no tag.
func (d *Daemon) isWorker(t *store.Task) bool {
	if t == nil || small.HasTag(t.Tags, DirectorTag) {
		return false
	}
	if small.HasTag(t.Tags, SubagentTag) || t.Lifetime == store.LifetimeWork || isItem(t) {
		return true
	}
	if !small.HasTag(t.Tags, OriginAgentTag) {
		return false
	}
	w, err := d.st.WorkItem(t.ID)
	return err == nil && strings.TrimSpace(w.LauncherID) != ""
}

// MarkedCard is one card a merge marked, and when it will be culled.
type MarkedCard struct {
	Card   string    `json:"card"`
	CullAt time.Time `json:"cull_at"`
}

// MergedResult is what one `merged --into` did: `POST /v1/merged` answers it.
type MergedResult struct {
	Into    string       `json:"into"`
	Marked  []MarkedCard `json:"marked"`
	Skipped []string     `json:"skipped,omitempty"`
	Off     bool         `json:"off,omitempty"`
	// Exited is the work cards whose runner this merge asked to leave.
	Exited []string `json:"exited,omitempty"`
}

// Merged marks the finished workers a merge into `into` covered. The candidates
// are workers whose launcher's worktree is on `into`, or every worker when
// `into` is claude/main. Each is checked with the same read Cull makes.
// `branches`, when given, limits it to workers whose branch is one of those.
func (d *Daemon) Merged(into string, branches []string) (*MergedResult, error) {
	into = strings.TrimSpace(into)
	if into == "" {
		return nil, fmt.Errorf("no branch named")
	}
	res := &MergedResult{Into: into, Marked: []MarkedCard{}}
	grace, on := d.mergedGrace()
	items, err := d.st.MergeCandidates()
	if err != nil {
		return nil, err
	}
	res.Exited = d.exitMergedWork(items, into, branches)
	if !on {
		res.Off = true
		return res, nil
	}
	for _, w := range items {
		at, reason := d.markIfMerged(w, into, branches, grace)
		if reason != "" {
			res.Skipped = append(res.Skipped, w.TaskID+": "+reason)
		} else {
			res.Marked = append(res.Marked, MarkedCard{Card: w.TaskID, CullAt: at})
		}
	}
	if len(res.Marked) > 0 {
		ids := make([]string, 0, len(res.Marked))
		for _, m := range res.Marked {
			ids = append(ids, m.Card)
		}
		log.Printf("[atrium] merged into %s: marked %s, to be culled in %s",
			into, strings.Join(ids, ", "), grace)
	}
	return res, nil
}

// exitMergedWork exits the runner of each live work card the merge into `into` covered, and returns their ids. The
// card and its worktree stay. The same checks as a mark, less the ones about a mark: a card that is not finished, is
// held or whose branch is not merged is left running. Exits run off the hook, which must not wait on a runner.
func (d *Daemon) exitMergedWork(items []*store.WorkItem, into string, branches []string) []string {
	var exited []string
	for _, w := range items {
		t, err := d.st.Get(w.TaskID)
		if err != nil || t.Lifetime != store.LifetimeWork || staysOpen(t) || !d.isWorker(t) || w.HeldBy != "" {
			continue
		}
		if d.sup.Get(t.ID) == nil || strings.TrimSpace(t.Worktree) == "" {
			continue
		}
		if into != DefaultCullInto && !d.launcherOn(w, into) {
			continue
		}
		if d.notFinished(t, w) != "" {
			continue
		}
		plan, err := inspectCull(t.Worktree, into)
		if err != nil || !plan.merged {
			continue
		}
		if len(branches) > 0 && !containsFold(branches, plan.branch) {
			continue
		}
		exited = append(exited, t.ID)
		go func(id, title, branch string) {
			if err := d.StopRunnerBy(id, "atrium (merged)"); err != nil {
				log.Printf("[atrium] could not exit %s after %s merged into %s: %v", title, branch, into, err)
				return
			}
			log.Printf("[atrium] exited %s: %s merged into %s", title, branch, into)
		}(t.ID, t.DisplayTitle(), plan.branch)
	}
	return exited
}

// markIfMerged marks one worker and returns its cull time, or why it did not.
func (d *Daemon) markIfMerged(w *store.WorkItem, into string, branches []string, grace time.Duration) (time.Time, string) {
	fail := func(s string) (time.Time, string) { return time.Time{}, s }
	t, err := d.st.Get(w.TaskID)
	if err != nil {
		return fail("no card")
	}
	if !d.isWorker(t) {
		return fail("not a worker")
	}
	if t.Lifetime != store.LifetimeWork || staysOpen(t) {
		return fail("not a work card")
	}
	if w.HeldBy != "" {
		return fail("held")
	}
	if w.CullAt != nil {
		return fail("already marked")
	}
	if strings.TrimSpace(t.Worktree) == "" {
		return fail("no directory")
	}
	if into != DefaultCullInto && !d.launcherOn(w, into) {
		return fail("its launcher is not on " + into)
	}
	if reason := d.notFinished(t, w); reason != "" {
		return fail(reason)
	}
	plan, err := inspectCull(t.Worktree, into)
	if err != nil {
		return fail(err.Error())
	}
	if len(branches) > 0 && !containsFold(branches, plan.branch) {
		return fail("its branch " + plan.branch + " was not among those merged")
	}
	if !plan.merged {
		return fail("branch " + plan.branch + " is not merged into " + into)
	}
	sha := plan.head
	if sha == "" {
		return fail("could not read branch " + plan.branch)
	}
	at := time.Now().Add(grace)
	marked, err := d.st.MarkMerged(w.TaskID, into, sha, plan.branch, at)
	if err != nil {
		return fail(err.Error())
	}
	if !marked {
		return fail("not markable")
	}
	d.Publish(w.TaskID)
	d.tellLauncherMerged(t, w, into, sha, at)
	return at, ""
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), s) {
			return true
		}
	}
	return false
}

// notFinished is why a worker is not ready to be marked, or "": finished status,
// its last report `done`, no turn in progress and no open question.
func (d *Daemon) notFinished(t *store.Task, w *store.WorkItem) string {
	if !finishedStatus(t.Status) {
		return "still " + t.Status
	}
	full, err := d.st.WorkItem(t.ID)
	if err != nil {
		return "no work item"
	}
	if full.LastReport == nil || full.LastReport.Status != "done" {
		return "its last report was not done"
	}
	seen, err := d.st.GetSeen(t.ID)
	if err != nil {
		return "could not read its questions"
	}
	if seen.View().OpenCount() != 0 {
		return "it has an open question"
	}
	return d.homeKeeps(t)
}

// launcherOn says whether a worker's launcher is working on branch `into`.
func (d *Daemon) launcherOn(w *store.WorkItem, into string) bool {
	if w.LauncherID == "" {
		return false
	}
	l, err := d.st.Get(w.LauncherID)
	if err != nil || strings.TrimSpace(l.Worktree) == "" {
		return false
	}
	branch, err := gitIn(filepath.FromSlash(l.Worktree), gitexec.SymbolicRef{Name: "HEAD", Short: true})
	return err == nil && strings.EqualFold(branch, into)
}

// tellLauncherMerged is the one message the launcher gets, delivered at its turn
// end and not mid-turn: it is news, not an interruption.
func (d *Daemon) tellLauncherMerged(t *store.Task, w *store.WorkItem, into, sha string, at time.Time) {
	if w.LauncherID == "" {
		return
	}
	l, err := d.st.Get(w.LauncherID)
	if err != nil {
		return
	}
	who := orDefault(t.WireName, t.ID)
	text := fmt.Sprintf("%s's branch merged into %s at %s. It will be culled at %s. "+
		"To keep it, atrium_close card=%s hold=true.",
		who, into, text.Shorten(sha, 10), at.Local().Format("15:04"), t.ID)
	if _, _, err := d.deliverPeerWhenID(l, "atrium", text, "", true); err != nil {
		log.Printf("[atrium] could not tell %s that %s merged: %v", l.DisplayTitle(), who, err)
	}
}

// HoldCull is the hold: `atrium_close hold=true` and the chip's keep. The mark
// goes and nothing marks the card again.
func (d *Daemon) HoldCull(taskID, by string) error {
	t, err := d.st.Get(taskID)
	if err != nil {
		return err
	}
	if err := d.st.HoldCull(taskID, by); err != nil {
		return fmt.Errorf("%s has no work item to hold: %w", t.DisplayTitle(), err)
	}
	d.Publish(taskID)
	return nil
}

// sweepMergedCulls culls each marked worker whose time has come. Run from the
// reap tick, and off the tick itself because a cull waits out a worker's exit.
func (d *Daemon) sweepMergedCulls() {
	if _, on := d.mergedGrace(); !on {
		return
	}
	due, err := d.st.DueCulls(time.Now())
	if err != nil || len(due) == 0 {
		return
	}
	if !d.mergedCulling.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer d.mergedCulling.Store(false)
		for _, w := range due {
			// A deploy is not what culls a worker. Its mark stays for after the wake.
			if d.DeployHeld(w.TaskID) {
				continue
			}
			d.cullDue(w)
		}
	}()
}

// cullDue culls one due worker with every check re-run. A check that no longer
// holds drops the mark rather than leaving it to fire again every tick.
func (d *Daemon) cullDue(w *store.WorkItem) {
	t, err := d.st.Get(w.TaskID)
	if err != nil {
		_, _ = d.st.ClearCullMark(w.TaskID)
		return
	}
	drop := func(why string) {
		log.Printf("[atrium] not culling %s at its time: %s", t.DisplayTitle(), why)
		_, _ = d.st.ClearCullMark(w.TaskID)
		d.Publish(w.TaskID)
	}
	if !d.isWorker(t) {
		drop("it is not a worker")
		return
	}
	if why := d.notFinished(t, w); why != "" {
		drop(why)
		return
	}
	if _, err := d.Cull(w.TaskID, w.MergedInto); err != nil {
		// The mark stays: the sweep is periodic and the next pass gets it.
		if errors.Is(err, errCullNewContext) {
			log.Printf("[atrium] not culling %s yet: %v", t.DisplayTitle(), err)
			return
		}
		drop(err.Error())
		return
	}
	d.Publish(w.TaskID)
	d.ap.Broadcast("task-removed", nil)
}
