package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"github.com/dovholuknf/atrium/internal/daemon/hublink"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// THE ROOM'S HALF OF A MOVE. The hub drives a move between rooms by calling these, in
// order. Every route is a POST with a JSON body and is idempotent by move id:
// the hub repeats a step it did not see answered. Room A runs freeze, renew, check, capture, bundle, park, moved,
// queue, ack, release and undo. Room B runs receive, deliver and adopt. A successor is launched through
// /v1/launch with moved_from, and ended through /v1/tasks/{id}/exit.

// maxMoveBundle is the most one bundle carries, so a hub never streams an unbounded transcript.
const maxMoveBundle = 64 << 20

// maxMoveTranscript is the most a conversation may be, which travels in moveChunk pieces rather than in one body.
const maxMoveTranscript = 1 << 30

// moveChunk is one piece of a streamed conversation.
const moveChunk = 8 << 20

// maxMoveBody is what a route reads: a full bundle base64 encoded in JSON is 4/3 of it, plus room for the rest.
const maxMoveBody = maxMoveBundle/3*4 + 1<<20

var (
	moveConvName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	moveMemoryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	moveFileName   = regexp.MustCompile(`^(BRIEF\.md|REPORT\.md|HANDOFF\.[A-Za-z0-9._-]+\.md|\.atrium/incoming/[A-Za-z0-9][A-Za-z0-9._ -]*)$`)
)

// moveFile is one file in a bundle. Data is base64 on the wire.
type moveFile struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

// moveBundle is a card's conversation and the files that go with it.
type moveBundle struct {
	Conversation string     `json:"conversation"`
	Cwd          string     `json:"cwd,omitempty"`
	Jsonl        []byte     `json:"jsonl,omitempty"`
	JsonlSize    int64      `json:"jsonl_size,omitempty"`
	Memory       []moveFile `json:"memory,omitempty"`
	Files        []moveFile `json:"files,omitempty"`
}

type moveAsk struct {
	ID        string   `json:"id"`
	MoveID    string   `json:"move_id"`
	To        string   `json:"to"`
	Room      string   `json:"room"`
	Lease     int      `json:"lease_seconds"`
	Wip       bool     `json:"wip"`
	Fresh     bool     `json:"fresh"`
	MsgID     string   `json:"msg_id"`
	MsgIDs    []string `json:"msg_ids"`
	From      string   `json:"from"`
	Text      string   `json:"text"`
	Alias     string   `json:"alias"`
	Pinned    bool     `json:"pinned"`
	PinOrder  int      `json:"pin_order"`
	Gated     bool     `json:"gated"`
	Auto      bool     `json:"auto_approve"`
	WaitTurn  bool     `json:"wait_turn"`
	Cwd       string   `json:"cwd"`
	Repo      string   `json:"repo"`
	Branch    string   `json:"branch"`
	Base      string   `json:"base"`
	Full      bool     `json:"full"`
	NoHub     bool     `json:"no_hub"`
	Stream    bool     `json:"stream"`
	Tip       string   `json:"tip"`
	Hub       bool     `json:"hub"`
	Offset    int64    `json:"offset"`
	Final     bool     `json:"final"`
	Chunk     []byte   `json:"chunk"`
	Conv      string   `json:"conv"`
	Git       []byte   `json:"git"`
	rawBundle json.RawMessage
}

func (d *Daemon) moveHandler() http.Handler {
	mux := http.NewServeMux()
	steps := map[string]func(http.ResponseWriter, *http.Request, *moveAsk){
		"freeze": d.moveFreeze, "renew": d.moveRenew, "check": d.moveCheck, "precheck": d.movePrecheck, "capture": d.moveCapture,
		"bundle": d.moveBundle, "park": d.movePark, "moved": d.moveMoved, "queue": d.moveQueue,
		"ack": d.moveAck, "release": d.moveRelease, "undo": d.moveUndo,
		"receive": d.moveReceive, "deliver": d.moveDeliver, "adopt": d.moveAdopt,
		"gitpack": d.moveGitPack, "jsonlread": d.moveJsonlRead, "jsonlwrite": d.moveJsonlWrite, "worktree": d.moveWorktree, "unworktree": d.moveUnworktree,
	}
	for name, fn := range steps {
		fn := fn
		mux.HandleFunc("POST /v1/move/"+name, func(w http.ResponseWriter, r *http.Request) {
			raw, err := io.ReadAll(io.LimitReader(r.Body, maxMoveBody+1))
			if err != nil {
				small.WriteJSONErr(w, http.StatusBadRequest, err)
				return
			}
			if len(raw) > maxMoveBody {
				small.WriteJSONErr(w, http.StatusRequestEntityTooLarge, fmt.Errorf("a move body is at most %d bytes", maxMoveBody))
				return
			}
			var in moveAsk
			if err := json.Unmarshal(raw, &in); err != nil {
				small.WriteJSONErr(w, http.StatusBadRequest, err)
				return
			}
			in.rawBundle = raw
			fn(w, r, &in)
		})
	}
	return mux
}

// moveCard is the card a step is about, or writes the refusal.
func (d *Daemon) moveCard(w http.ResponseWriter, in *moveAsk) *store.Task {
	id := strings.TrimSpace(in.ID)
	if i := strings.IndexByte(id, '~'); i > 0 {
		id = id[i+1:]
	}
	if id == "" {
		small.WriteJSONErr(w, http.StatusBadRequest, errors.New("say which card"))
		return nil
	}
	t, err := d.st.Get(id)
	if err != nil {
		small.WriteJSONErr(w, http.StatusNotFound, fmt.Errorf("no card %s here", id))
		return nil
	}
	in.ID = t.ID
	return t
}

// moveRefusal writes a store refusal as the status the hub reads.
func moveRefusal(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, store.ErrMoved), errors.Is(err, store.ErrLeaseExpired),
		errors.Is(err, store.ErrNotFrozen), errors.Is(err, store.ErrFrozenByOther):
		code = http.StatusConflict
	}
	small.WriteJSONErr(w, code, err)
}

func (d *Daemon) moveFreeze(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	lease := time.Duration(in.Lease) * time.Second
	f, err := d.st.Freeze(t.ID, in.MoveID, lease)
	if err != nil {
		moveRefusal(w, err)
		return
	}
	d.Publish(t.ID)
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "freeze": f})
}

func (d *Daemon) moveRenew(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if err := d.st.RenewFreeze(t.ID, in.MoveID, time.Duration(in.Lease)*time.Second); err != nil {
		moveRefusal(w, err)
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true})
}

// moveExclude keeps atrium's own files out of the clean-tree question, and out of a wip commit.
var moveExclude = []string{"BRIEF.md", "REPORT.md", "HANDOFF.*.md", ".atrium/incoming"}

func moveGit(dir string, op gitexec.Op) (string, error) {
	var errb bytes.Buffer
	out, err := gitexec.Run(context.Background(), gitexec.Opts{Dir: dir, Stderr: &errb}, op)
	if err != nil {
		if errb.Len() == 0 {
			return string(out), fmt.Errorf("git %s: %w", gitexec.Name(op), err)
		}
		return string(out), fmt.Errorf("git %s: %s", gitexec.Name(op), strings.TrimSpace(errb.String()))
	}
	return string(out), nil
}

// moveStage stages everything but atrium's own files. Git refuses an exclude naming a path .gitignore covers, and
// such a path is out already, so the add is retried without the last entry.
func moveStage(dir string) error {
	_, err := moveGit(dir, gitexec.AddAll{Exclude: moveExclude})
	if err != nil {
		_, err = moveGit(dir, gitexec.AddAll{Exclude: moveExclude[:len(moveExclude)-1]})
	}
	return err
}

// moveCheck is checks 1 and 2 of the design, run again after the freeze: the card is idle and its tree is clean.
// With wip, a dirty tree is committed instead of refused.
func (d *Daemon) moveCheck(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	var fails []string
	if d.act.midTurn(t.ID) || d.Nctx.Holding(t.ID) {
		fails = append(fails, "busy: "+t.DisplayTitle()+" is mid-turn")
	}
	wip := false
	if t.Worktree != "" {
		if _, err := os.Stat(filepath.Join(t.Worktree, ".git")); err == nil {
			lines, err := moveDirty(t.Worktree)
			if err != nil {
				fails = append(fails, "dirty: "+err.Error())
			} else if lines > 0 {
				if !in.Wip {
					fails = append(fails, moveDirtyRefusal(lines))
				} else {
					room := strings.TrimSpace(in.Room)
					log.Printf("[atrium] move: the wip commit in %s runs none of the repository's hooks, the card's agent could have written them", t.Worktree)
					if err := moveStage(t.Worktree); err != nil {
						fails = append(fails, "dirty: "+err.Error())
					} else if _, err := moveGit(t.Worktree, gitexec.Commit{Message: "WIP: move to " + room}); err != nil {
						fails = append(fails, "dirty: "+err.Error())
					} else {
						wip = true
						if sha, err := moveGit(t.Worktree, gitexec.RevParse{Rev: "HEAD"}); err == nil {
							moveWips.Store(t.ID, strings.TrimSpace(sha))
						}
					}
				}
			}
		}
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": len(fails) == 0, "failures": fails, "wip": wip})
}

// moveDirty counts the changed files of a worktree, atrium's own left out.
func moveDirty(dir string) (int, error) {
	out, err := moveGit(dir, gitexec.Status{Exclude: moveExclude})
	if err != nil || strings.TrimSpace(out) == "" {
		return 0, err
	}
	return len(strings.Split(strings.TrimSpace(out), "\n")), nil
}

func moveDirtyRefusal(files int) string {
	return fmt.Sprintf("dirty: %d files. pass --wip to commit them", files)
}

// movePrecheck answers what freeze, check and gitpack would refuse, and changes nothing. It is its own route so a room
// too old to know it answers 404 rather than making check's WIP commit.
func (d *Daemon) movePrecheck(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	f, err := d.st.Frozen(t.ID)
	if err != nil {
		moveRefusal(w, err)
		return
	}
	var fails []string
	if f != nil {
		fails = append(fails, store.ErrFrozenByOther.Error())
	}
	if d.act.midTurn(t.ID) || d.Nctx.Holding(t.ID) {
		fails = append(fails, "busy: "+t.DisplayTitle()+" is mid-turn")
	}
	ans := map[string]any{}
	if _, err := os.Stat(filepath.Join(t.Worktree, ".git")); err != nil {
		ans["skipped"] = moveNoWorktree
	} else {
		if files, err := moveDirty(t.Worktree); err != nil {
			fails = append(fails, "dirty: "+err.Error())
		} else if files > 0 && !in.Wip {
			fails = append(fails, moveDirtyRefusal(files))
		}
		if _, err := moveBranch(t.Worktree); err != nil {
			fails = append(fails, err.Error())
		}
		origin, _ := moveGit(t.Worktree, gitexec.RemoteGetURL{Name: "origin"})
		ans["origin"] = strings.TrimSpace(origin)
	}
	ans["ok"], ans["failures"] = len(fails) == 0, fails
	hublink.WriteJSONCode(w, http.StatusOK, ans)
}

// moveCapture writes the card's handoff and answers when it is written. It is the idle handoff's capture, run
// to the end inside the request.
func (d *Daemon) moveCapture(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	file := cycle.HandoffName(t)
	if d.sup.Get(t.ID) == nil {
		// Parked or gone: nothing to type into. A handoff already in the cwd stays the read-me.
		_, err := os.Stat(filepath.Join(t.Worktree, file))
		hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "file": file, "skipped": "no runner", "exists": err == nil})
		return
	}
	gen, ok := d.Nctx.BeginCaptureOnly(t.ID, file, d.ConversationOf(t))
	if !ok {
		small.WriteJSONErr(w, http.StatusConflict, errors.New("busy: a capture is already running on this card"))
		return
	}
	step, err := d.NcCapture(t.ID, gen, file)
	d.Nctx.Finish(t.ID, gen)
	d.ReleaseHeld(t.ID)
	if err != nil {
		small.WriteJSONErr(w, http.StatusBadGateway, fmt.Errorf("capture failed at %s: %w", step, err))
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "file": file})
}

func readCapped(path string, budget *int64) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", filepath.Base(path))
	}
	if fi.Size() > *budget {
		return nil, fmt.Errorf("%w: %s is %d bytes, more than the %d a move carries in one piece", errTooLarge, filepath.Base(path), fi.Size(), *budget)
	}
	*budget -= fi.Size()
	return os.ReadFile(path)
}

var errTooLarge = errors.New("too large")

// moveBundle reads the card's last conversation, its project memory and its atrium files. A card with no
// transcript still answers, with the files, so a --fresh move works.
func (d *Daemon) moveBundle(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	b := moveBundle{Conversation: d.ConversationOf(t), Cwd: t.Worktree}
	budget := int64(maxMoveBundle)
	fail := func(err error) {
		code := http.StatusInternalServerError
		if errors.Is(err, errTooLarge) {
			code = http.StatusRequestEntityTooLarge
		}
		small.WriteJSONErr(w, code, err)
	}
	proj, err := api.ProjectDirFor(t.Worktree)
	if err == nil && !in.Fresh && in.Stream && b.Conversation != "" && moveConvName.MatchString(b.Conversation) {
		if fi, serr := os.Stat(filepath.Join(proj, b.Conversation+".jsonl")); serr == nil && fi.Mode().IsRegular() {
			if fi.Size() > maxMoveTranscript {
				fail(fmt.Errorf("%w: the conversation %s.jsonl is %d bytes, more than the %d a move carries", errTooLarge, b.Conversation, fi.Size(), int64(maxMoveTranscript)))
				return
			}
			b.JsonlSize = fi.Size()
		}
	} else if err == nil && !in.Fresh && b.Conversation != "" && moveConvName.MatchString(b.Conversation) {
		data, rerr := readCapped(filepath.Join(proj, b.Conversation+".jsonl"), &budget)
		switch {
		case rerr == nil:
			b.Jsonl = data
		case !os.IsNotExist(rerr):
			fail(rerr)
			return
		}
	}
	if err == nil {
		ents, _ := os.ReadDir(filepath.Join(proj, "memory"))
		for _, e := range ents {
			if e.IsDir() || !moveMemoryName.MatchString(e.Name()) {
				continue
			}
			data, rerr := readCapped(filepath.Join(proj, "memory", e.Name()), &budget)
			if os.IsNotExist(rerr) {
				continue
			}
			if rerr != nil {
				fail(rerr)
				return
			}
			{
				b.Memory = append(b.Memory, moveFile{Name: e.Name(), Data: data})
			}
		}
	}
	var names []string
	for _, dir := range []string{"", ".atrium/incoming/"} {
		ents, _ := os.ReadDir(filepath.Join(t.Worktree, dir))
		for _, e := range ents {
			if !e.IsDir() {
				names = append(names, dir+e.Name())
			}
		}
	}
	for _, name := range names {
		if !moveFileName.MatchString(name) {
			continue
		}
		data, rerr := readCapped(filepath.Join(t.Worktree, filepath.FromSlash(name)), &budget)
		if os.IsNotExist(rerr) {
			continue
		}
		if rerr != nil {
			fail(rerr)
			return
		}
		{
			b.Files = append(b.Files, moveFile{Name: name, Data: data})
		}
	}
	sort.Slice(b.Files, func(i, j int) bool { return b.Files[i].Name < b.Files[j].Name })
	hublink.WriteJSONCode(w, http.StatusOK, b)
}

// moveJsonlRead is A answering one piece of the conversation, so the hub never holds the whole of it.
func (d *Daemon) moveJsonlRead(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	conv := d.ConversationOf(t)
	proj, err := api.ProjectDirFor(t.Worktree)
	if err != nil || !moveConvName.MatchString(conv) || in.Offset < 0 {
		small.WriteJSONErr(w, http.StatusBadRequest, errors.New("there is no conversation to read"))
		return
	}
	f, err := os.Open(filepath.Join(proj, conv+".jsonl"))
	if err != nil {
		small.WriteJSONErr(w, http.StatusNotFound, err)
		return
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, moveChunk)
	n, err := f.ReadAt(buf, in.Offset)
	if err != nil && !errors.Is(err, io.EOF) {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "chunk": buf[:n], "eof": errors.Is(err, io.EOF)})
}

// moveJsonlWrite is B taking one piece at its offset into a partial file, renamed to the conversation on the last.
func (d *Daemon) moveJsonlWrite(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	cwdDir := strings.TrimSpace(in.Cwd)
	if fi, err := os.Stat(cwdDir); err != nil || !fi.IsDir() {
		small.WriteJSONErr(w, http.StatusBadRequest, errors.New("cwd is not a folder here"))
		return
	}
	if !moveConvName.MatchString(in.Conv) {
		small.WriteJSONErr(w, http.StatusBadRequest, errors.New("that conversation name is not allowed"))
		return
	}
	proj, err := api.ProjectDirFor(cwdDir)
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	part, err := safepath.Contained(proj, filepath.Join(proj, in.Conv+".jsonl.part"))
	if err != nil {
		small.WriteJSONErr(w, http.StatusBadRequest, err)
		return
	}
	if err := os.MkdirAll(proj, 0o755); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	if in.Offset == 0 {
		_ = os.Remove(part)
	}
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	fi, err := f.Stat()
	if err == nil && fi.Size() != in.Offset {
		err = fmt.Errorf("the partial conversation is %d bytes, not %d", fi.Size(), in.Offset)
	}
	if err == nil {
		_, err = f.WriteAt(in.Chunk, in.Offset)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && in.Final {
		err = os.Rename(part, strings.TrimSuffix(part, ".part"))
	}
	if err != nil {
		small.WriteJSONErr(w, http.StatusConflict, err)
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "size": in.Offset + int64(len(in.Chunk))})
}

// movePark parks the old runner as an idle park does: it exits, and the card stays, frozen and resumable.
func (d *Daemon) movePark(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if f, _ := d.st.Frozen(t.ID); f == nil {
		small.WriteJSONErr(w, http.StatusConflict, store.ErrNotFrozen)
		return
	}
	if small.IsParked(t) && d.sup.Get(t.ID) == nil {
		hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "parked": true})
		return
	}
	was := t.Status
	if r := d.sup.get(t.ID); r != nil {
		if _, dup := d.idle.parking.LoadOrStore(t.ID, true); dup {
			small.WriteJSONErr(w, http.StatusConflict, errors.New("a park is already running on this card"))
			return
		}
		defer d.idle.parking.Delete(t.ID)
		r.noteCause(store.CauseAsked, "atrium move")
		d.hk.idleLeave(r, t.ID, d.exitKeysFor(t.ID), d.hk.windDownKeyGap)
		deadline := time.Now().Add(d.hk.idleGoneWait)
		for d.sup.Get(t.ID) != nil && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		if d.sup.Get(t.ID) != nil {
			small.WriteJSONErr(w, http.StatusGatewayTimeout, errors.New("the runner did not leave"))
			return
		}
	}
	if err := d.parkCard(t.ID, was, map[string]any{"by": "move"}); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "parked": true})
}

// moveMoved sets `moved_to`, the cut-over. After the lease it is refused.
func (d *Daemon) moveMoved(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if t.MovedTo != "" && t.MovedTo == in.To {
		hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "moved_to": t.MovedTo})
		return
	}
	if _, _, ok := splitMovedTo(in.To); !ok {
		small.WriteJSONErr(w, http.StatusBadRequest, errors.New("to is room~card"))
		return
	}
	if err := d.st.SetMovedTo(t.ID, in.MoveID, in.To); err != nil {
		moveRefusal(w, err)
		return
	}
	d.Publish(t.ID)
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "moved_to": in.To})
}

func (d *Daemon) moveQueue(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	q, err := d.st.FreezeQueue(t.ID)
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	if q == nil {
		q = []store.FrozenMessage{}
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "queue": q})
}

func (d *Daemon) moveAck(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if err := d.st.AckFrozen(t.ID, in.MsgIDs...); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true})
}

// moveRelease closes the old card: its alias is released with a note, it is marked done, and the freeze ends once
// its queue has gone to the successor. Its handle stays reserved while `moved_to` is set.
func (d *Daemon) moveRelease(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if t.MovedTo == "" {
		small.WriteJSONErr(w, http.StatusConflict, errors.New("the card has not moved: moved_to is not set"))
		return
	}
	q, err := d.st.FreezeQueue(t.ID)
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	if len(q) > 0 {
		small.WriteJSONErr(w, http.StatusConflict, fmt.Errorf("%d messages are not forwarded yet", len(q)))
		return
	}
	if err := d.st.ReleaseAlias(t.ID, "moved to "+t.MovedTo); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	if t.Status != store.StatusDone {
		if err := d.st.SetStatus(t.ID, store.StatusDone); err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if _, err := d.st.Unfreeze(t.ID, in.MoveID, false); err != nil {
		moveRefusal(w, err)
		return
	}
	d.Publish(t.ID)
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true})
}

// moveUndo leaves the card as it was: resumed, unfrozen, its queue replayed in order. Refused once it has moved.
func (d *Daemon) moveUndo(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if t.MovedTo != "" {
		moveRefusal(w, fmt.Errorf("%w: %s", store.ErrMoved, t.MovedTo))
		return
	}
	if err := d.undoCard(t.ID, in.MoveID); err != nil {
		moveRefusal(w, err)
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true})
}

// undoCard resumes a parked card and ends its freeze with the queue replayed. The lease sweep uses it as well.
func (d *Daemon) undoCard(id, moveID string) error {
	if f, _ := d.st.Frozen(id); f == nil {
		return nil
	}
	d.unwip(id)
	if err := d.unpark(id, "move"); err != nil {
		return err
	}
	if _, err := d.st.Unfreeze(id, moveID, true); err != nil {
		return err
	}
	d.ReleaseHeld(id)
	return nil
}

// moveReceive is B writing the bundle. Only through safepath, and only names that pass an allowlist: the jsonl
// under B's own encoded cwd, the memory folder beside it, and the two file patterns into the cwd.
func (d *Daemon) moveReceive(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	var b moveBundle
	if err := json.Unmarshal(in.rawBundle, &b); err != nil {
		small.WriteJSONErr(w, http.StatusBadRequest, err)
		return
	}
	cwdDir := strings.TrimSpace(in.Cwd)
	if fi, err := os.Stat(cwdDir); err != nil || !fi.IsDir() {
		small.WriteJSONErr(w, http.StatusBadRequest, errors.New("cwd is not a folder here"))
		return
	}
	proj, err := api.ProjectDirFor(cwdDir)
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	write := func(root, name string, data []byte) error {
		p, err := safepath.Contained(root, filepath.Join(root, name))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, data, 0o644)
	}
	wrote := 0
	if len(b.Jsonl) > 0 {
		if !moveConvName.MatchString(b.Conversation) {
			small.WriteJSONErr(w, http.StatusBadRequest, errors.New("that conversation name is not allowed"))
			return
		}
		if err := write(proj, b.Conversation+".jsonl", b.Jsonl); err != nil {
			small.WriteJSONErr(w, http.StatusBadRequest, err)
			return
		}
		wrote++
	}
	for _, f := range b.Memory {
		if f.Name != safepath.SafeName(f.Name) || !moveMemoryName.MatchString(f.Name) {
			small.WriteJSONErr(w, http.StatusBadRequest, fmt.Errorf("memory file %q is not allowed", f.Name))
			return
		}
		if err := write(filepath.Join(proj, "memory"), f.Name, f.Data); err != nil {
			small.WriteJSONErr(w, http.StatusBadRequest, err)
			return
		}
		wrote++
	}
	for _, f := range b.Files {
		if !moveFileName.MatchString(f.Name) {
			small.WriteJSONErr(w, http.StatusBadRequest, fmt.Errorf("file %q is not allowed", f.Name))
			return
		}
		if err := write(cwdDir, f.Name, f.Data); err != nil {
			small.WriteJSONErr(w, http.StatusBadRequest, err)
			return
		}
		wrote++
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true, "wrote": wrote})
}

// moveDeliver is B taking one forwarded message by id. A repeat is answered `acked` and not delivered again.
func (d *Daemon) moveDeliver(w http.ResponseWriter, r *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if strings.TrimSpace(in.MsgID) == "" || strings.TrimSpace(in.Text) == "" {
		small.WriteJSONErr(w, http.StatusBadRequest, errors.New("a delivery needs msg_id and text"))
		return
	}
	fresh, err := d.st.SeenMove(in.MsgID, t.ID)
	if err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	if !fresh {
		hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"acked": true, "msg_id": in.MsgID, "duplicate": true})
		return
	}
	from := strings.TrimSpace(in.From)
	if from == "" {
		from = "atrium"
	}
	if run := d.sup.Get(t.ID); run != nil && !d.keptRunnerReady(t.ID, run, time.Now()) {
		// A runner that has not said SessionStart loses what is typed, so the note waits for it as a woken card's does.
		if _, err := d.st.QueueCaused(t.ID, in.Text, from, "", "", in.WaitTurn); err != nil {
			_ = d.st.ForgetMove(in.MsgID)
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
		d.Publish(t.ID)
		d.injectKept(t.ID)
		hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"acked": true, "msg_id": in.MsgID})
		return
	}
	when := WhenImmediate
	if in.WaitTurn {
		when = WhenDone
	}
	raw, _ := json.Marshal(map[string]any{"text": in.Text, "from": from, "when": when})
	inner, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/v1/tasks/"+t.ID+"/message", bytes.NewReader(raw))
	if err != nil {
		_ = d.st.ForgetMove(in.MsgID)
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	inner.SetPathValue("id", t.ID)
	rec := &hublink.AnswerRecorder{Code: http.StatusOK}
	d.handleMessage(rec, inner)
	if rec.Code >= 400 {
		_ = d.st.ForgetMove(in.MsgID)
		hublink.WriteJSONCode(w, rec.Code, map[string]any{"error": strings.TrimSpace(rec.Body.String())})
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"acked": true, "msg_id": in.MsgID})
}

// moveAdopt is the cut-over note to the successor: it takes the alias, the pin and the gate settings.
func (d *Daemon) moveAdopt(w http.ResponseWriter, _ *http.Request, in *moveAsk) {
	t := d.moveCard(w, in)
	if t == nil {
		return
	}
	if alias := strings.TrimSpace(in.Alias); alias != "" {
		if err := d.st.SetAlias(t.ID, alias); err != nil {
			small.WriteJSONErr(w, http.StatusConflict, err)
			return
		}
	}
	if in.Pinned {
		if err := d.st.SetPinSlot(t.ID, in.PinOrder); err != nil {
			small.WriteJSONErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err := d.st.SetGated(t.ID, in.Gated); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := d.st.SetAutoApprove(t.ID, in.Auto); err != nil {
		small.WriteJSONErr(w, http.StatusInternalServerError, err)
		return
	}
	d.Publish(t.ID)
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"ok": true})
}

// moveWips is the WIP commit each card's check made, by card id. Only that sha is ever reset, and a room restart
// forgets it, which leaves the commit in place rather than guessing.
var moveWips sync.Map

// unwip puts back as uncommitted the WIP commit this move's check made, so an undone move leaves the tree as it was.
func (d *Daemon) unwip(id string) {
	made, ok := moveWips.LoadAndDelete(id)
	if !ok {
		return
	}
	t, err := d.st.Get(id)
	if err != nil || t.Worktree == "" {
		return
	}
	head, err := moveGit(t.Worktree, gitexec.RevParse{Rev: "HEAD"})
	if err != nil || strings.TrimSpace(head) != made.(string) {
		return
	}
	if _, err := moveGit(t.Worktree, gitexec.ResetSoft{Commit: "HEAD~1"}); err != nil {
		log.Printf("[atrium] %s: the move's WIP commit stays: %v", id, err)
	}
}
