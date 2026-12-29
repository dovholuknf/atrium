package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/text"
	"github.com/dovholuknf/atrium/internal/daemon/home"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// An agent saying it finished.
//
// The largest hole in what atrium does, and it is a hole in the shape of a
// missing verb. Everything an agent reported landed in `needs-input`, so the
// board could not tell "finished, go and look at the result" from "stuck,
// answer me", and only a human moving a card by hand ever produced `done`.
//
// A command rather than a tool, because a command is the one channel every
// runner already has. An agent that can run `ls` can run `atrium finish`, with
// no MCP server, no tool description and no cooperation from the harness. That
// matters more here than anywhere else in atrium: this has to work for codex
// and for a bare shell, not only for the runner that happens to have a tool
// surface.
//
// THE SAME VERB IS THE WORKER'S REPORT. A card launched by another session
// owes that session a report, and `atrium_done` on the control MCP is the
// door a launched claude session is told to use. It lands in `finish` below,
// the same function this endpoint does, so the two cannot drift. A report is
// validated, recorded, and queued to the launcher. See
// docs/runtime/a2a-reliability-design.md.
//
// Same posture as every other agent-facing endpoint. It answers, it never
// fails a session, and an unknown agent is not an error.

// Report statuses. `done` and `needs-input` are what `atrium finish` has
// always taken. The other three are the worker contract.
const (
	ReportDone     = "done"
	ReportBlocked  = "blocked"
	ReportQuestion = "question"
	ReportProgress = "progress"
)

// FinishRequest is a session declaring its work over, or reporting on it.
type FinishRequest struct {
	// Contract is the runner contract version the sender speaks. Absent means 1.
	Contract int `json:"contract,omitempty"`
	// Agent is the wire name, the same one every hook uses.
	Agent string `json:"agent"`
	// TaskID is used when the session was launched by atrium and told which
	// card it belongs to, which is more reliable than a name.
	TaskID string `json:"task_id,omitempty"`
	// Recap is what it did, in its own words. Optional for a human's session,
	// and the card says so when it is missing rather than inventing one.
	Recap string `json:"recap,omitempty"`
	// Status is where to put the card. `done` unless something says
	// otherwise. `needs-input` hands the work back without claiming it is
	// finished. `blocked`, `question` and `progress` are a worker reporting.
	Status string `json:"status,omitempty"`
	// SHA is the commit a `done` names. Required for an agent-launched card
	// unless NoCommit says why there is none.
	SHA      string `json:"sha,omitempty"`
	NoCommit string `json:"no_commit,omitempty"`
	// Artifact is what an atrium_done with no commit names instead: a path on this room or a URL.
	Artifact string `json:"artifact,omitempty"`
	// Ask is what a `blocked` or `question` needs. Required for both.
	Ask string `json:"ask,omitempty"`
	// Human is a blocked or question report that waits on the human: it opens the same ask `atrium ask` does.
	Human bool `json:"human,omitempty"`
	// Kind is `fyi` or `needs`. See fyi.go. Anything but fyi is needs.
	Kind string `json:"kind,omitempty"`
	// Ended is a worker ending with atrium_done or atrium_blocked: one line, and the work is over either way, so a
	// blocked report moves its item to reported as a done one does. See ledgerReport.
	Ended bool `json:"ended,omitempty"`
	// Learned is one paragraph a pool card leaves for its pool with a done, appended to LEARNINGS.md. Ignored for any
	// card that is not in a pool. See learnings.go.
	Learned string `json:"learned,omitempty"`
	// Why is why a task of an item did it the way it did, carried to the task's result. Ignored for any other card.
	Why string `json:"why,omitempty"`
	// Skipped and Unverified are what a done left out and what it did not exercise, kept on the card and told to the launcher.
	Skipped    string `json:"skipped,omitempty"`
	Unverified string `json:"unverified,omitempty"`
	// FollowUps is the backlog ids a spike's done filed, or none.
	FollowUps string `json:"followups,omitempty"`
	// onHub is the line the launcher reads that says where on the hub the done's commit is. Set by validEnd.
	onHub string
	// viaSay is a done that was read out of a worker's own atrium_say to its launcher. The launcher has the words
	// already, so no second notice is queued to it. Never on the wire. See doneBySay.
	viaSay bool
}

// handleFinish answers a session declaring its work over.
func (d *Daemon) handleFinish(w http.ResponseWriter, r *http.Request) {
	var in FinishRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		small.WriteJSONErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.Agent) == "" && in.TaskID == "" {
		small.WriteJSONErr(w, http.StatusBadRequest,
			small.ErrString("say which session this is, with agent or task_id"))
		return
	}

	task, err := d.taskFor(in.Agent, in.TaskID)
	if err != nil {
		// An agent atrium has never heard of is not an error. A session that
		// was never gated is entitled to say it finished and atrium is
		// entitled to have nowhere to put that, and failing here would mean a
		// session could fail at the moment it tried to end tidily.
		log.Printf("[atrium] %s said it finished and has no card here", logLine(in.Agent))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"recorded":false}`))
		return
	}
	d.answerFinish(w, task, in)
}

// handleReport is the same thing addressed by card, for the hub's
// `atrium_done`, which knows the caller's card and not its wire name.
func (d *Daemon) handleReport(w http.ResponseWriter, r *http.Request) {
	var in FinishRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		small.WriteJSONErr(w, http.StatusBadRequest, err)
		return
	}
	task, err := d.st.Get(r.PathValue("id"))
	if err != nil {
		small.WriteJSONErr(w, http.StatusNotFound, err)
		return
	}
	d.answerFinish(w, task, in)
}

func (d *Daemon) answerFinish(w http.ResponseWriter, task *store.Task, in FinishRequest) {
	out, code, err := d.finish(task, in)
	if err != nil {
		small.WriteJSONErr(w, code, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// shaShape is what a commit id looks like: seven to forty hex characters.
var shaShape = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

// validReport refuses a report that leaves its reader guessing. The text is
// handed back to the model in the same turn, so it says exactly what to add.
//
// A human's `atrium finish` keeps working as it always has: the sha rule is
// for a card another session launched, because that session has to be able
// to find the work without asking.
func validReport(task *store.Task, in FinishRequest) error {
	switch in.Status {
	case "", ReportDone, store.StatusNeedsInput, ReportProgress:
	case ReportBlocked, ReportQuestion:
		if strings.TrimSpace(in.Ask) == "" {
			return fmt.Errorf("a %s report needs ask: what you need, and from whom", in.Status)
		}
	default:
		return fmt.Errorf("status %q is not one of done, blocked, question or progress", in.Status)
	}
	// A human's recap may be a paragraph. A launched worker's is one line, the detail goes in REPORT.md.
	if agentLaunched(task) {
		if why := store.CheckReportSummary(in.Recap); why != "" {
			return small.ErrString(why)
		}
	}
	if sha := strings.TrimSpace(in.SHA); sha != "" && !shaShape.MatchString(sha) {
		return fmt.Errorf("sha %q is not a commit id", sha)
	}
	isDone := in.Status == "" || in.Status == ReportDone
	if isDone && agentLaunched(task) && strings.TrimSpace(in.SHA) == "" && strings.TrimSpace(in.NoCommit) == "" &&
		strings.TrimSpace(in.Artifact) == "" {
		return small.ErrString("a done report needs sha, the commit the work landed as, or no_commit saying " +
			"why there is none")
	}
	return nil
}

// commitExists reports whether a commit is in a worktree. A variable so a
// test does not need a repository. Bounded, because it runs inside a request.
var commitExists = func(dir, sha string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(dir)}, gitexec.CatFileExists{Object: sha + "^{commit}"})
	return err == nil
}

// worktreeDirty lists what `git status` shows in a worktree besides atrium's own files, untracked ones included. A
// variable so a test does not need a repository. Bounded, because it runs inside a request.
var worktreeDirty = func(dir string) []string {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(dir)}, gitexec.Status{Untracked: "all"})
	if err != nil {
		return nil
	}
	return dirtyPaths(string(out))
}

// commitInDir says whether `git rev-parse --verify <sha>^{commit}` resolves in a directory. A variable so a test does
// not need a repository.
var commitInDir = func(dir, sha string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(dir)}, gitexec.RevParseVerify{Rev: sha + "^{commit}", Quiet: true})
	return err == nil
}

// commitOnHub says whether the hub has a commit, asked as atrium_git_url asks: for every branch of the card's
// repository, whose tips are listed with their shas. A variable so a test does not need a hub.
var commitOnHub = func(d hubAsker, task *store.Task, sha string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), gitsync.LookupRoomWait)
	defer cancel()
	// ANY BRANCH OF ANY REPOSITORY THE HUB HAS, whatever the worker's directory is. Naming the repository from the
	// directory missed every worker whose directory is not a clone the room can name. See gitsync/lookup_commit.go.
	if rt, err := d.HubTransport(); err == nil {
		if ans, err := gitsync.AskHubLookup(ctx, rt, gitsync.URLQuery{Commit: sha}); err == nil {
			if ans.State == gitsync.URLFound {
				return true
			}
		}
	}
	dir := filepath.FromSlash(task.Worktree)
	repo := gitsync.HubNameOf(ctx, gitsync.Default, dir, d.CloneRoots()...)
	if repo == "" {
		return false
	}
	rt, err := d.HubTransport()
	if err != nil {
		return false
	}
	ans, err := gitsync.AskHubLookup(ctx, rt, gitsync.URLQuery{Repo: repo})
	if err != nil {
		return false
	}
	sha = strings.ToLower(sha)
	for _, b := range ans.Branches {
		for _, s := range b.Sources {
			if strings.HasPrefix(strings.ToLower(s.SHA), sha) {
				return true
			}
		}
	}
	return false
}

// validEnd refuses atrium_done and atrium_blocked that the tool let through: a commit nobody has, a reason that is not
// one short line. The card's own directory first, then the hub. Nothing is recorded when it refuses.
func (d *Daemon) validEnd(task *store.Task, in *FinishRequest) error {
	switch in.Status {
	case ReportDone:
		sha, artifact := strings.TrimSpace(in.SHA), strings.TrimSpace(in.Artifact)
		if sha != "" && artifact != "" {
			return small.ErrString("give sha or artifact, not both")
		}
		spike := strings.HasPrefix(workOfTags(task.Tags), SpikePrefix)
		if spike {
			if why := checkFollowUps(in.FollowUps); why != "" {
				return small.ErrString(why)
			}
		}
		if artifact != "" {
			if spike && !strings.Contains(artifact, "://") {
				return small.ErrString("a spike's writeup has to be on the hub: commit it on your branch and give its sha")
			}
			return checkArtifact(d.ap, task, artifact)
		}
		if !shaShape.MatchString(sha) {
			return fmt.Errorf("sha %q is not a commit id: 7 to 40 hex characters", sha)
		}
		inDir, onHub := d.hk.commitInDir(task.Worktree, sha), d.hk.commitOnHub(d, task, sha)
		if !inDir && !onHub {
			return fmt.Errorf("neither your directory nor the hub has commit %s. commit the work first, then call again", sha)
		}
		if onHub {
			in.onHub = "on the hub: " + sha
		} else {
			// A COMMIT ONLY ON THIS ROOM is lost when the card closes, so done pushes it first or refuses.
			branch, err := d.hk.pushBranch(d, task)
			if err != nil {
				return fmt.Errorf("commit %s is not on the hub and pushing your branch to it failed, so done is refused. "+
					"fix the push, then call again: %v", sha, err)
			}
			if branch != "" {
				in.onHub = "on the hub: " + branch + " at " + sha
			}
		}
		if spike && in.onHub == "" {
			return small.ErrString("a spike's writeup has to be on the hub, and this room has no hub to push it to")
		}
	case ReportBlocked:
		if why := CheckBlockedReason(in.Ask); why != "" {
			return small.ErrString(why)
		}
	default:
		return fmt.Errorf("an ending is done or blocked, not %q", in.Status)
	}
	return nil
}

// SpikePrefix starts a spike item's id. A spike's done names the follow-ups it filed and puts its writeup on the hub.
const SpikePrefix = "s-"

// checkFollowUps is why a spike's followups is refused, or "": backlog ids, or none.
func checkFollowUps(s string) string {
	ids := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(ids) == 1 && strings.EqualFold(ids[0], "none") {
		return ""
	}
	if len(ids) == 0 {
		return "a spike's done names the follow-up items it filed, by id in followups, or says none. " +
			"file each one with atrium_backlog first, then call again"
	}
	for _, id := range ids {
		if !workIDRe.MatchString(id) {
			return fmt.Sprintf("followups %q is not a backlog id. give the ids of the items you filed, or none", id)
		}
	}
	return ""
}

// pushBranch pushes the branch a card's directory is on to the hub, as `git push hub` does, and names it. "" and no
// error when the room has no hub, keeps its cards' work local, or the card runs outside code. A variable so a test
// does not need a hub.
var pushBranch = func(d *Daemon, task *store.Task) (string, error) {
	if _, err := d.HubTransport(); errors.Is(err, home.ErrNoHub) || d.st.GitPush() != store.GitPushHub ||
		home.IsOutsideCode(shared.LaunchRequest{}, task) {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(task.Worktree)}, gitexec.RevParseAbbrevRef{Rev: "HEAD"})
	branch := strings.TrimSpace(string(out))
	if err != nil || branch == "" || branch == "HEAD" {
		return "", small.ErrString("your directory is on no branch. commit on your own branch")
	}
	if _, err := d.GitPush(task.ID, branch); err != nil {
		return "", err
	}
	return branch, nil
}

// artifactPath is where an artifact path is on this room: a relative one is the card's directory's. "" for a URL.
func artifactPath(task *store.Task, artifact string) string {
	if strings.Contains(artifact, "://") {
		return ""
	}
	p := filepath.FromSlash(artifact)
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.FromSlash(task.Worktree), p)
	}
	return p
}

// checkArtifact refuses an artifact that is not there. A path is looked for on this room only, which is the worker's
// own, and a URL is taken as given: nothing here can say what a remote address holds.
func checkArtifact(ap *api.Server, task *store.Task, artifact string) error {
	if strings.Contains(artifact, "://") {
		if u, err := url.Parse(artifact); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("artifact %q is not a path or an http(s) URL", artifact)
		}
		return nil
	}
	real, err := ap.ContainedOrOpen(filepath.FromSlash(task.Worktree), artifactPath(task, artifact))
	if err != nil {
		return fmt.Errorf("artifact %s is outside your directory and the paths atrium opens", artifact)
	}
	if _, err := os.Stat(real); err != nil {
		return fmt.Errorf("artifact %s does not exist on this room. write it first, then call again", artifact)
	}
	return nil
}

// CheckBlockedReason is why a reason for atrium_blocked is refused, or "": 1 to 50 words, split on whitespace.
func CheckBlockedReason(reason string) string {
	n := len(strings.Fields(reason))
	switch {
	case n == 0:
		return "say why you are blocked, in up to 50 words"
	case n > EndReasonMax:
		return fmt.Sprintf("the reason is %d words, over %d. shorten it, details go in REPORT.md", n, EndReasonMax)
	}
	return ""
}

// askHuman puts a report that says it waits on the human on the board as a real ask, so the card shows a question.
func (d *Daemon) askHuman(task *store.Task, in FinishRequest) {
	ask := strings.TrimSpace(in.Ask)
	if !in.Human || ask == "" || (in.Status != ReportBlocked && in.Status != ReportQuestion) {
		return
	}
	open, _ := d.st.OpenAsks(task.ID)
	for _, a := range open {
		if a.Peer == "" && a.Text == ask {
			return
		}
	}
	if _, err := d.st.AddAsk(task.ID, ask, ""); err != nil {
		log.Printf("[atrium] could not record %s's ask: %v", task.DisplayTitle(), err)
	}
}

// EndReasonMax is the longest reason atrium_blocked takes, in words.
const EndReasonMax = 50

// finish records a report and says what it did. The error carries the HTTP
// status to answer with.
func (d *Daemon) finish(task *store.Task, in FinishRequest) (map[string]any, int, error) {
	in.Status = strings.ToLower(strings.TrimSpace(in.Status))
	if err := validReport(task, in); err != nil {
		return nil, http.StatusBadRequest, err
	}
	if in.Ended {
		if err := d.validEnd(task, &in); err != nil {
			return nil, http.StatusBadRequest, err
		}
		// A say of the same meaning already told the launcher this turn: record the end, send no second notice.
		if d.endEchoesSay(task, in.Status) {
			in.viaSay = true
		}
		// A stop answered with the same done again: the launcher already has that sha. See repeatsLastDone.
		if in.Status == ReportDone && repeatsLastDone(task, in) {
			in.viaSay = true
		}
		d.markEnded(task.ID, in.Status)
	}
	// AN ITEM WITH A MIRROR ROW IS MOVED BY ITS ENDING, before the report is recorded, and its owner is told by the
	// item's own notice and nobody else. See item_hub.go.
	itemEnd := d.itemEnded(task, in)

	status := store.StatusDone
	reason := ""
	switch in.Status {
	case store.StatusNeedsInput:
		// Handing the work back without claiming it is over. A different thing
		// and worth being able to say.
		status = store.StatusNeedsInput
	case ReportBlocked, ReportQuestion:
		status, reason = store.StatusNeedsInput, in.Status
	case ReportProgress:
		// Still working. The card stays where it is, and a done card is working again.
		status = task.Status
		if status == store.StatusDone {
			status = store.StatusRunning
		}
	}

	recap := strings.TrimSpace(in.Recap)
	if ask := strings.TrimSpace(in.Ask); ask != "" {
		if recap != "" {
			recap += "\n\n"
		}
		recap += "needs: " + ask
	}

	// The commit, checked against the worktree. Accepted either way: a worker
	// that committed somewhere else is doing its job, and the card flags what
	// could not be found so a human can look. Checked BEFORE the transaction
	// below, never inside it: a git call holding the store's only connection
	// would hold up every other write for as long as git takes.
	sha := strings.TrimSpace(in.SHA)
	unverified := false
	if status == store.StatusDone && sha != "" {
		unverified = !d.hk.commitExists(task.Worktree, sha)
	}
	var dirty []string
	if status == store.StatusDone {
		dirty = d.hk.worktreeDirty(task.Worktree)
	}

	if status == store.StatusDone || in.Status == store.StatusNeedsInput {
		// A session whose work is over is not waiting on an answer any more,
		// so the question comes off the card. Without this, a session that
		// asked something, got unstuck on its own and then finished leaves a
		// card in `done` still asking, and the one field that means "somebody
		// owes this session something" starts collecting cards where nobody
		// does.
		d.askAnswered(task.ID, "the work finished")
	}
	// Recorded as coming from the session, so `done` that an agent declared
	// and `done` that a human dragged are distinguishable afterwards. They are
	// the same column and they are not the same claim.
	ev := map[string]any{
		"by": "agent", "kind": "finished", "status": status, "recap": recap != "",
	}
	if in.Status != "" && in.Status != ReportDone && in.Status != store.StatusNeedsInput {
		ev["kind"], ev["report"] = "report", in.Status
	}
	if sha != "" {
		ev["sha"], ev["unverified"] = sha, unverified
	}
	if status == store.StatusDone {
		ev["dirty"], ev["dirty_files"] = len(dirty) > 0, len(dirty)
	}

	// ONE TRANSACTION for everything a report records: the recap, the commit,
	// the event, the column, `reported_at`, the work item and the notice to the
	// launcher. These were separate writes, and a failure between two of them
	// left a card half reported. See store.RecordReport.
	//
	// A card put down by hand stays put. Shelving is an answer, and a session
	// inside a paused worktree announcing it is done does not overrule it.
	//
	// A worker's `done` still moves its card to `done`: the column is what the
	// session is doing. Its work item goes to `reported`, which is NOT finished.
	// Only the launcher's verdict closes work.
	write := store.ReportWrite{
		TaskID: task.ID, Recap: recap, Event: ev,
		SetSHA: status == store.StatusDone, SHA: sha, Unverified: unverified, Dirty: len(dirty),
		SkippedNote: in.Skipped, UnverifiedNote: in.Unverified,
		MoveStatus: task.Status != store.StatusPaused && status != task.Status,
		Status:     status, Reason: reason,
		ReportStatus: in.Status, UnheardIsUnsent: agentLaunched(task) && itemEnd == nil,
		SayReport: in.Ended && (in.Status == ReportDone || in.Status == ReportBlocked),
	}
	if status == store.StatusDone {
		out := &store.WorkOutputs{NoCommit: strings.TrimSpace(in.NoCommit)}
		if sha != "" {
			out.Commits = []string{sha}
			if unverified {
				out.Unverified = []string{sha}
			}
		}
		if a := strings.TrimSpace(in.Artifact); a != "" {
			out.Paths = []string{a}
		}
		write.Outputs = out
	}
	// The launcher hears it, verbatim, queued in the same transaction so a
	// crash cannot record the report and lose the notice. Keyed on the moment,
	// so every report is sent once. A card nobody launched has nobody to tell.
	launcher := d.launcherOf(task)
	if in.viaSay || itemEnd != nil {
		launcher = nil
	}
	// A REPORT TO A LAUNCHER THAT HOLDS ITS NOTICES IS STILL TYPED, at the end of its turn. A done or a blocked
	// report is never parked: the launcher is the one who has to act on it. See fyi.go.
	if launcher != nil {
		key := time.Now().UTC().Format(time.RFC3339Nano)
		if isItem(task) {
			// AN ITEM'S RESULT IS ONE NOTICE PER GENERATION: a re-delivery of it is the same key. See itemResultKey.
			gen := 1
			if w, err := d.st.WorkItem(task.ID); err == nil {
				gen = w.Generation
			}
			key = itemResultKey(task.ID, gen, in.Status)
		}
		write.Notice = &store.NoticeSpec{
			ToID: launcher.ID, From: task.WireName, Source: NoticeReport,
			Key:  key,
			Text: shared.TruncatePeer(reportBody(task, in.Status, sha, unverified, dirty, recap) + leftoverTail(in) + doneTail(in)),
		}
	} else if !in.viaSay && itemEnd == nil {
		// A launcher on another room hears it the same way, held in the relay
		// outbox inside the same transaction. See relay.go.
		write.Relay = d.LauncherRelay(task, reportBody(task, in.Status, sha, unverified, dirty, recap)+leftoverTail(in)+doneTail(in))
	}
	// A REPORT TO A PARKED LAUNCHER RESUMES IT, as if wake=true: the launcher is
	// the one who has to act on it, and a report nobody reads is the failure
	// parking must not cause. The notice itself is queued by the ledger and typed
	// or carried by a hook like any other, so it is never typed here. See park.go.
	if write.Notice != nil {
		if launcher, err := d.st.Get(write.Notice.ToID); err == nil && small.IsParked(launcher) {
			if err := d.unpark(launcher.ID, "report"); err != nil {
				log.Printf("[atrium] could not resume %s for a report: %v", launcher.DisplayTitle(), err)
			}
		}
	}
	res, err := d.st.RecordReport(write)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if res.Relayed {
		d.KickRelays()
	}
	if itemEnd != nil && itemEnd.changed && in.Status == ReportDone && itemEnd.item.Pool != "" && strings.TrimSpace(in.Learned) != "" {
		d.appendLearned(task, itemEnd.item, in.Learned)
	}
	if in.Ended && in.Status == ReportDone && isTaskCard(task) {
		d.startTaskCapture(task, in, false)
	}
	if itemEnd != nil && itemEnd.changed && !isTaskCard(task) {
		d.itemNotify(task, itemEnd.item, itemNoticeText(task, itemEnd.item, in, sha, recap)+doneTail(in))
	}
	d.askHuman(task, in)
	// A QUESTION IN A REPORT is owed an answer until the launcher gives one; any report without
	// one withdraws it. See owed.go.
	if ask := strings.TrimSpace(in.Ask); ask != "" {
		if err := d.st.SetOwedAsk(task.ID, firstWords(ask)); err != nil {
			log.Printf("[atrium] could not record %s's question: %v", task.DisplayTitle(), err)
		}
	} else {
		_ = d.st.ClearOwedAsk(task.ID)
	}
	// A REPORT THAT REACHED NOBODY is made visible, to the orchestrator, held. Before, it stamped
	// reported_at and left the board saying a report was waiting.
	if res.Notice == nil && !res.Relayed && in.Status != ReportProgress && agentLaunched(task) && !in.viaSay && itemEnd == nil {
		d.orphanReport(task, reportBody(task, in.Status, sha, unverified, dirty, recap)+leftoverTail(in)+doneTail(in))
	}
	if status == store.StatusDone || in.Status == store.StatusNeedsInput {
		// Whatever it was doing, it is not doing now. Not for a worker's
		// report mid-work, which is still doing it.
		d.act.forget(task.ID)
	}
	d.Publish(task.ID)
	// A worker with no Stop hook never records its spend otherwise. See usage.go.
	d.recordUsage(task.ID)
	// A report kept on the launcher's card is not a report delivered: the worker is told so, and says so.
	// "queued" is a row in the launcher's queue, typed at its turn end. Never true: nothing here has landed.
	told := any(false)
	if res.Notice != nil {
		told = "queued"
	}
	if res.Notice != nil && res.Notice.Held {
		told = "held"
	}
	if res.Relayed {
		told = "relayed"
	}
	exits := d.exitsOnReport(task, in)
	if exits {
		go d.exitAfterReport(task.ID)
	}

	// The room announces the session handing its work over, which the hub reads
	// as a card changing column without knowing the session declared it done. See
	// lifecycle.go.
	if status == store.StatusDone || in.Status == store.StatusNeedsInput {
		finishLine := task.DisplayTitle() + " reported it finished (" + status + ")"
		if recap != "" {
			finishLine += " with a recap"
		}
		d.EmitLifecycle("session-finish", finishLine)
	}

	log.Printf("[atrium] %s reports %s%s", task.DisplayTitle(), logLine(map[bool]string{true: in.Status, false: "done"}[in.Status != ""]),
		map[bool]string{true: ", and left a recap", false: " and said nothing about what it did"}[recap != ""])

	out := map[string]any{
		"ok": true, "recorded": true, "task_id": task.ID, "status": status,
		"unverified": unverified, "launcher_told": told,
	}
	if exits {
		out["runner_exits"], out["runner_note"] = true, "your runner exits in a few seconds: "+exitReportWhy+". stop now."
	}
	if res.Item != nil {
		// Said back so a worker reads, in the same turn, that `done` handed
		// the work over rather than closed it.
		out["work_state"] = res.Item.State
	}
	return out, http.StatusOK, nil
}

// reportBody is what a launcher reads when a worker reports.
func reportBody(task *store.Task, status, sha string, unverified bool, dirty []string, recap string) string {
	if status == "" {
		status = ReportDone
	}
	who := task.WireName
	if task.Alias != "" {
		who = task.Alias
	}
	head := "@" + who + " " + status
	if sha != "" {
		head += " " + text.Shorten(sha, 8)
		if unverified {
			head += " unverified"
		}
	}
	if len(dirty) > 0 {
		head += ", " + dirtyNote(dirty)
	}
	if recap != "" {
		if status == ReportBlocked {
			// A blocked worker's ask rides in the recap and is the point of the report: all of it, on one line.
			head += ": " + strings.Join(strings.Fields(strings.TrimPrefix(recap, "needs: ")), " ")
		} else {
			line, _, _ := strings.Cut(strings.TrimSpace(recap), "\n")
			head += ": " + line
		}
	}
	return head
}

// leftoverTail is what a done said it skipped and left unverified, one line each, for the launcher's notice.
func leftoverTail(in FinishRequest) string {
	out := ""
	if s := strings.Join(strings.Fields(in.Skipped), " "); s != "" {
		out += "\nskipped: " + s
	}
	if u := strings.Join(strings.Fields(in.Unverified), " "); u != "" {
		out += "\nunverified: " + u
	}
	return out
}

// doneTail is where on the hub a done's commit is and the follow-ups a spike filed, one line each.
func doneTail(in FinishRequest) string {
	out := ""
	if in.onHub != "" {
		out += "\n" + in.onHub
	}
	if f := strings.Join(strings.Fields(in.FollowUps), " "); f != "" {
		out += "\nfollow-ups: " + f
	}
	return out
}

// dirtyNote says how many files a done left uncommitted, naming up to five of them.
func dirtyNote(dirty []string) string {
	files := "files"
	if len(dirty) == 1 {
		files = "file"
	}
	named := dirty
	if len(named) > 5 {
		named = named[:5]
	}
	note := fmt.Sprintf("%d %s not committed (%s", len(dirty), files, strings.Join(named, ", "))
	if more := len(dirty) - len(named); more > 0 {
		note += fmt.Sprintf(" and %d more", more)
	}
	return note + ")"
}

// taskFor resolves a session to its card, by id when it has one and by wire
// name otherwise.
//
// Never creates one. Everywhere else a session announcing itself is a reason
// to make a card; here it is not, because a card created at the moment a
// session says it finished would be a card holding one fact and no history.
func (d *Daemon) taskFor(agent, taskID string) (*store.Task, error) {
	if taskID != "" {
		if t, err := d.st.Get(taskID); err == nil {
			return t, nil
		}
	}
	t, err := d.st.GetByWireName(d.st.Qualify(agent))
	if err == nil {
		return t, nil
	}
	if name := strings.TrimSpace(agent); name != "" {
		if t, e := d.st.Get(name); e == nil && t != nil {
			return t, nil
		}
		if t, e := d.st.GetByAlias(strings.TrimPrefix(name, "@")); e == nil && t != nil {
			return t, nil
		}
	}
	return nil, err
}

// ownCard is the card a hook's ATRIUM_TASK_ID names on this room, or nil. A card that moved away is not it.
func (d *Daemon) ownCard(id string) *store.Task {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	t, err := d.st.Get(id)
	if err != nil || t == nil || t.WireName == "" || t.MovedTo != "" {
		return nil
	}
	return t
}

// finishHooks are the seams of finishing a card.
type finishHooks struct {
	commitExists  func(dir, sha string) bool
	commitInDir   func(dir, sha string) bool
	commitOnHub   func(h hubAsker, task *store.Task, sha string) bool
	pushBranch    func(d *Daemon, task *store.Task) (string, error)
	worktreeDirty func(dir string) []string
}

// hubAsker is the part of the daemon commitOnHub asks the hub through.
type hubAsker interface {
	HubTransport() (http.RoundTripper, error)
	CloneRoots() []string
}

func defaultFinishHooks() finishHooks {
	return finishHooks{commitExists: commitExists, commitInDir: commitInDir, commitOnHub: commitOnHub,
		pushBranch: pushBranch, worktreeDirty: worktreeDirty}
}
