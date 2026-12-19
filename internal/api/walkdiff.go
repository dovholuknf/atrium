package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// walkDiffWait is under the hub's 12s room read wait, so a slow diff is this room's answer and not the hub's 503.
const walkDiffWait = 10 * time.Second

// maxWalkDiffBytes bounds the patch the walk is handed.
const maxWalkDiffBytes = 4 << 20

// maxWalkUntracked bounds the new files read into it, one git each.
const maxWalkUntracked = 200

// walkEmptyTree is the base of last resort, so a repo with none of walkBases walks every commit it has.
// git has one per object format, told apart by the length of a commit id.
const (
	walkEmptyTree1   = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	walkEmptyTree256 = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
)

func walkEmptyTree(head string) string {
	if len(head) == len(walkEmptyTree256) {
		return walkEmptyTree256
	}
	return walkEmptyTree1
}

// walkBases are the refs a branch is compared with when the card is not a pull request worktree, in order.
var walkBases = []string{"origin/HEAD", "origin/main", "origin/master", "hub/claude/main", "claude/main", "main", "master"}

// walkClaudeMains are tried before walkBases: a claude/* branch measured from an origin/HEAD far behind claude/main
// walked hundreds of files it never touched.
var walkClaudeMains = []string{"hub/claude/main", "claude/main"}

// walkModes are what the walk's switch compares: the working tree and new files against the index, the index against
// HEAD, and HEAD plus edits to tracked files against the merge base with the branch's base.
var walkModes = []string{"unstaged", "staged", "branch"}

type walkDiffOut struct {
	Branch    string         `json:"branch"`
	Base      string         `json:"base"`
	MergeBase string         `json:"merge_base"`
	Head      string         `json:"head"`
	Diff      string         `json:"diff"`
	Truncated bool           `json:"truncated"`
	Mode      string         `json:"mode"`
	Modes     map[string]int `json:"modes"`
	Why       string         `json:"why,omitempty"`
	Commits   []walkCommit   `json:"commits,omitempty"`
	Dirty     []string       `json:"dirty,omitempty"`
	Landed    *walkCommit    `json:"landed,omitempty"`
}

// walkCommit is one commit of the branch, or the merge that landed it.
type walkCommit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

var walkSHARe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// walkOwnDir holds the walk agent file, which is never part of the change being walked.
const walkOwnDir = ".atrium/"

// GET /v1/tasks/{id}/diff is the card's worktree, or the folder ?dir= names, compared the way ?mode= says, for the walk
// with no findings. No mode opens on unstaged when there is any, else staged, else branch. A git folder with nothing
// to walk answers 200 with why. ?probe=1 answers only whether the folder is git, ?summary=1 leaves the patch out, so every git card has a walk.
func (s *Server) walkDiff(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	dir := strings.TrimSpace(task.Worktree)
	if dir == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}
	if want := strings.TrimSpace(r.URL.Query().Get("dir")); want != "" {
		real, _, err := containedOrOpen(dir, filepath.FromSlash(want), s.openRoots)
		if err != nil {
			writeErr(w, http.StatusForbidden, safepath.ErrOutside)
			return
		}
		dir = filepath.ToSlash(real)
	}
	mode := r.URL.Query().Get("mode")
	if mode != "" && !slices.Contains(walkModes, mode) {
		writeErr(w, http.StatusBadRequest, errors.New("mode is unstaged, staged or branch"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), durOr(s.walkWait, walkDiffWait))
	defer cancel()
	slow := func() bool { return s.walkSlow(ctx, w, r, task.ID, dir) }
	top, err := gitIn(ctx, dir, gitexec.RevParseShowToplevel{})
	if err == nil {
		// A card inside a bigger repo would otherwise diff every sibling folder, so the top must be the card's or open.
		if _, _, cerr := containedOrOpen(task.Worktree, filepath.FromSlash(strings.TrimSpace(top)), s.openRoots); cerr != nil {
			err = errors.New("repo top is outside the card")
		}
	}
	if err != nil {
		if slow() {
			return
		}
		inner := walkOnlyRepo(dir)
		if inner != "" && r.URL.Query().Get("dir") == "" {
			// A .git file in the folder can point anywhere, so the inner repo's git dir must be the card's or open too.
			if igit, ierr := gitIn(ctx, inner, gitexec.RevParseGitDirs{Absolute: true, GitDir: true}); ierr != nil {
				inner = ""
			} else if _, _, cerr := containedOrOpen(task.Worktree, filepath.FromSlash(strings.TrimSpace(igit)), s.openRoots); cerr != nil {
				inner = ""
			}
		}
		if inner != "" && r.URL.Query().Get("dir") == "" {
			dir = inner
		} else {
			why := filepath.ToSlash(dir) + " is not a git checkout"
			if r.URL.Query().Get("summary") != "" && r.URL.Query().Get("probe") == "" {
				// The board polls the summary for every card, and a card with no git has no changes.
				writeJSON(w, http.StatusOK, walkDiffOut{Modes: map[string]int{}, Why: why})
				return
			}
			writeErr(w, http.StatusConflict, errors.New(why))
			return
		}
	}
	if r.URL.Query().Get("probe") != "" {
		writeJSON(w, http.StatusOK, walkDiffOut{Branch: "", Modes: map[string]int{}})
		return
	}
	if sha := r.URL.Query().Get("commit"); sha != "" {
		if !walkSHARe.MatchString(sha) {
			writeErr(w, http.StatusBadRequest, errors.New("commit is a hex sha"))
			return
		}
		out, status, err := walkCommitDiff(ctx, dir, sha)
		if slow() {
			return
		}
		if err != nil {
			writeErr(w, status, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	out, status, err := walkModeDiff(ctx, dir, mode)
	if slow() {
		return
	}
	s.walkSlowSaid.Delete(task.ID + "\x00" + dir)
	if err != nil {
		writeErr(w, status, err)
		return
	}
	if r.URL.Query().Get("summary") != "" {
		out.Diff = ""
	}
	writeJSON(w, http.StatusOK, out)
}

// walkSlow answers 504 naming the folder when the diff ran out of time, and logs it once for the card and folder.
func (s *Server) walkSlow(ctx context.Context, w http.ResponseWriter, r *http.Request, card, dir string) bool {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) || r.Context().Err() != nil {
		return false
	}
	wait := durOr(s.walkWait, walkDiffWait)
	msg := fmt.Sprintf("git took longer than %s to diff %s, so its walk cannot be shown. "+
		"a folder of many untracked files not in .gitignore is the usual cause", wait, filepath.ToSlash(dir))
	if _, said := s.walkSlowSaid.LoadOrStore(card+"\x00"+dir, true); !said {
		log.Printf("[atrium api walk] diff id=%s: %s", card, msg)
	}
	writeErr(w, http.StatusGatewayTimeout, errors.New(msg))
	return true
}

// walkOnlyRepo is the one git checkout directly inside dir, "" when there are none or several.
func walkOnlyRepo(dir string) string {
	ents, err := os.ReadDir(filepath.FromSlash(dir))
	if err != nil {
		return ""
	}
	found := ""
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(filepath.FromSlash(dir), e.Name(), ".git")); err != nil {
			continue
		}
		if found != "" {
			return ""
		}
		found = dir + "/" + e.Name()
	}
	return found
}

// walkModeAnswer is the patch for mode, with how many files each mode holds.
func walkModeAnswer(ctx context.Context, dir, mode string) (walkDiffOut, int, error) {
	untracked := len(walkOthers(ctx, dir))
	modes := map[string]int{
		"unstaged": walkNames(ctx, dir, gitexec.Diff{NameOnly: true, Z: true}) + untracked,
		"staged":   walkNames(ctx, dir, gitexec.Diff{Cached: true, NameOnly: true, Z: true}),
	}
	var out walkDiffOut
	status, berr := walkBranchHead(ctx, dir, &out)
	onBase := berr == nil && out.Base == out.Branch
	if onBase {
		modes["branch"] = 0
	} else if berr == nil {
		modes["branch"] = walkNames(ctx, dir, gitexec.Diff{Revs: []string{out.MergeBase}, NameOnly: true, Z: true})
	}
	if mode == "" {
		mode = "branch"
		if modes["unstaged"] > 0 {
			mode = "unstaged"
		} else if modes["staged"] > 0 {
			mode = "staged"
		}
	}
	out.Mode, out.Modes = mode, modes
	if berr == nil && !onBase {
		out.Commits = walkCommits(ctx, dir, out.MergeBase)
		if modes["unstaged"]+modes["staged"] > 0 {
			out.Dirty = append(walkLines(ctx, dir, gitexec.Diff{Revs: []string{"HEAD"}, NameOnly: true, Z: true}), walkOthers(ctx, dir)...)
		}
	}
	var patch []byte
	var err error
	switch mode {
	case "branch":
		if berr != nil {
			if status != http.StatusConflict {
				return out, status, berr
			}
			out.Why = berr.Error()
			return out, http.StatusOK, nil
		}
		if onBase {
			out.Why = "nothing to walk: " + out.Branch + " is a base, so only its unstaged and staged changes are walked"
			return out, http.StatusOK, nil
		}
		patch, err = gitOut(ctx, dir, nil, gitexec.Diff{Revs: []string{out.MergeBase}, NoExtDiff: true, NoTextconv: true,
			NoColor: true, FindRenames: true})
	case "unstaged":
		patch, err = gitOut(ctx, dir, nil, gitexec.Diff{NoExtDiff: true, NoTextconv: true, NoColor: true, FindRenames: true})
		if err == nil {
			patch = append(patch, walkUntracked(ctx, dir, maxWalkDiffBytes-len(patch))...)
		}
	case "staged":
		patch, err = gitOut(ctx, dir, nil, gitexec.Diff{Cached: true, NoExtDiff: true, NoTextconv: true, NoColor: true,
			FindRenames: true})
	}
	if err != nil {
		return out, http.StatusInternalServerError, err
	}
	if len(patch) > maxWalkDiffBytes {
		patch, out.Truncated = patch[:maxWalkDiffBytes], true
	}
	out.Diff = string(patch)
	if out.Diff == "" {
		name := out.Branch
		if name == "" {
			name = filepath.Base(filepath.FromSlash(dir))
		}
		out.Why = "nothing " + mode + " in " + name
		if mode == "branch" {
			out.Why = "nothing to walk: " + name + " is at its base " + out.Base + " and nothing is uncommitted"
			out.Landed = walkLanded(ctx, dir, out.Base)
		}
	}
	return out, http.StatusOK, nil
}

// walkNames is how many paths a -z listing names, 0 when git cannot say.
func walkNames(ctx context.Context, dir string, op gitexec.Op) int {
	list, err := gitOut(ctx, dir, nil, op)
	if err != nil {
		return 0
	}
	n := 0
	for _, p := range strings.Split(string(list), "\x00") {
		if p != "" {
			n++
		}
	}
	return n
}

// walkBranchHead fills in HEAD, the branch, its base and their merge base.
func walkBranchHead(ctx context.Context, dir string, out *walkDiffOut) (int, error) {
	head, err := gitIn(ctx, dir, gitexec.RevParseVerify{Rev: "HEAD^{commit}", Quiet: true})
	if err != nil {
		return http.StatusConflict, errors.New(filepath.ToSlash(dir) + " has no commit to walk")
	}
	out.Head = strings.TrimSpace(head)
	if b, err := gitIn(ctx, dir, gitexec.RevParseAbbrevRef{Rev: "HEAD"}); err == nil {
		out.Branch = strings.TrimSpace(b)
	}
	base, _ := walkBase(ctx, dir, out.Branch)
	if base == "" {
		base = walkEmptyTree(out.Head)
	}
	mb, err := base+"\n", error(nil)
	if base != walkEmptyTree(out.Head) {
		mb, err = gitIn(ctx, dir, gitexec.MergeBase{A: base, B: "HEAD"})
	}
	if err != nil {
		return http.StatusConflict, errors.New(out.Branch + " shares no history with " + base)
	}
	out.Base, out.MergeBase = base, strings.TrimSpace(mb)
	return http.StatusOK, nil
}

// walkUntracked is each new file git does not ignore as a patch from nothing, until room runs out.
func walkUntracked(ctx context.Context, dir string, room int) []byte {
	var out []byte
	for i, rel := range walkOthers(ctx, dir) {
		if len(out) > room || i >= maxWalkUntracked {
			break
		}
		p, err := gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(dir), Env: []string{"GIT_TERMINAL_PROMPT=0"}},
			gitexec.DiffNoIndex{A: "/dev/null", B: rel})
		// git diff --no-index exits 1 when the sides differ
		var ee *exec.ExitError
		if err == nil || errors.As(err, &ee) && ee.ExitCode() == 1 {
			out = append(out, p...)
		}
	}
	return out
}

// walkBase is the ref to compare with: the pull request's merge base when the worktree carries one, the branch itself
// when it is one of walkBases, else the one of walkClaudeMains, then of walkBases, that HEAD is fewest commits ahead of.
// why is what was looked for when there is none.
func walkBase(ctx context.Context, dir, branch string) (base, why string) {
	if raw, err := os.ReadFile(filepath.Join(filepath.FromSlash(dir), filepath.FromSlash(prBriefFile))); err == nil {
		for _, l := range strings.Split(string(raw), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), "Merge base:"); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v), ""
			}
		}
	}
	if slices.Contains(walkBases, branch) {
		return branch, ""
	}
	if base = walkNearest(ctx, dir, walkClaudeMains); base != "" {
		return base, ""
	}
	if base = walkNearest(ctx, dir, walkBases); base != "" {
		return base, ""
	}
	return "", "looked for " + strings.Join(walkBases, ", ")
}

// walkNearest is the one of refs that HEAD is fewest commits ahead of, the earlier on a tie, "" when none shares
// history with HEAD.
func walkNearest(ctx context.Context, dir string, refs []string) (base string) {
	ahead := -1
	for _, ref := range refs {
		if _, err := gitIn(ctx, dir, gitexec.RevParseVerify{Rev: ref + "^{commit}", Quiet: true}); err != nil {
			continue
		}
		mb, err := gitIn(ctx, dir, gitexec.MergeBase{A: ref, B: "HEAD"})
		if err != nil {
			continue
		}
		n, err := gitIn(ctx, dir, gitexec.RevListCount{Revs: []string{strings.TrimSpace(mb) + "..HEAD"}})
		c, cerr := strconv.Atoi(strings.TrimSpace(n))
		if err != nil || cerr != nil {
			continue
		}
		if ahead < 0 || c < ahead {
			base, ahead = ref, c
		}
	}
	return base
}

// walkLines is a -z listing as names.
func walkLines(ctx context.Context, dir string, op gitexec.Op) []string {
	list, err := gitOut(ctx, dir, nil, op)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range strings.Split(string(list), "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// walkOthers are the new files git does not ignore, less the walk's own.
func walkOthers(ctx context.Context, dir string) []string {
	var out []string
	for _, p := range walkLines(ctx, dir, gitexec.LsFiles{Others: true, ExcludeStandard: true, Z: true}) {
		if !strings.HasPrefix(p, walkOwnDir) {
			out = append(out, p)
		}
	}
	return out
}

// walkCommits are the branch's commits since the merge base, oldest first.
func walkCommits(ctx context.Context, dir, mergeBase string) []walkCommit {
	revs := mergeBase + "..HEAD"
	if mergeBase == walkEmptyTree1 || mergeBase == walkEmptyTree256 {
		revs = "HEAD"
	}
	raw, err := gitOut(ctx, dir, nil, gitexec.Log{Revs: []string{revs}, Format: "%h%x00%s", Reverse: true, MaxCount: 100})
	if err != nil {
		return nil
	}
	var out []walkCommit
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if sha, subj, ok := strings.Cut(l, "\x00"); ok {
			out = append(out, walkCommit{SHA: sha, Subject: subj})
		}
	}
	return out
}

// walkLanded is the merge on base that brought HEAD in, nil when HEAD is not behind a merge.
func walkLanded(ctx context.Context, dir, base string) *walkCommit {
	raw, err := gitOut(ctx, dir, nil, gitexec.Log{Revs: []string{"HEAD.." + base}, AncestryPath: true, Merges: true,
		Format: "%h%x00%s", Reverse: true, MaxCount: 1})
	if err != nil {
		return nil
	}
	if sha, subj, ok := strings.Cut(strings.TrimSpace(string(raw)), "\x00"); ok {
		return &walkCommit{SHA: sha, Subject: subj}
	}
	return nil
}

// walkCommitDiff is one commit alone, against its first parent.
func walkCommitDiff(ctx context.Context, dir, sha string) (walkDiffOut, int, error) {
	out := walkDiffOut{Mode: "commit", Head: sha}
	if b, err := gitIn(ctx, dir, gitexec.RevParseAbbrevRef{Rev: "HEAD"}); err == nil {
		out.Branch = strings.TrimSpace(b)
	}
	left := sha + "^"
	if full, err := gitIn(ctx, dir, gitexec.RevParseVerify{Rev: sha + "^{commit}", Quiet: true}); err == nil {
		if _, err := gitIn(ctx, dir, gitexec.RevParseVerify{Rev: left + "^{commit}", Quiet: true}); err != nil {
			left = walkEmptyTree(strings.TrimSpace(full))
		}
	}
	patch, err := gitOut(ctx, dir, nil, gitexec.Diff{Revs: []string{left, sha}, NoExtDiff: true, NoTextconv: true, NoColor: true,
		FindRenames: true})
	if err != nil {
		return out, http.StatusNotFound, errors.New("no commit " + sha + " to walk")
	}
	if len(patch) > maxWalkDiffBytes {
		patch, out.Truncated = patch[:maxWalkDiffBytes], true
	}
	out.Diff = string(patch)
	return out, http.StatusOK, nil
}
