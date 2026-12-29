package home

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/cardroot"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
	"github.com/dovholuknf/atrium/internal/wtfree"
)

// CARD HOMES: one folder per launched card under the room's card root. See docs/runtime/card-home-design.md.
//
// ATRIUM MAKES THE FOLDER AND RECORDS IT FIRST, which is the whole reason it may remove the folder whole: the ledger
// row proves the folder is atrium's. A folder under the root with no row is never removed, and a path never comes from a
// request, only from a row.

// homeGoneWait is how long a reclaim waits for the runner to exit before it keeps the home.
var HomeGoneWait = 60 * time.Second

// SourceHomeKept is the notice a launcher gets when a home it accepted could not be removed.
const SourceHomeKept = "home-kept"

const (
	HomeWork  = "work"
	HomeTmp   = "tmp"
	HomeMeta  = ".atrium"
	homeBrief = "BRIEF.md"
)

var SlugRun = regexp.MustCompile(`[^a-z0-9]+`)

// homeSlug is a card's title, else its wire name, as a folder name part: lowercase, runs of anything else turned into
// one dash, trimmed, cut at 40.
func HomeSlug(title, wire string) string {
	for _, s := range []string{title, wire} {
		g := strings.Trim(SlugRun.ReplaceAllString(strings.ToLower(s), "-"), "-")
		if len(g) > 40 {
			g = strings.Trim(g[:40], "-")
		}
		if g != "" {
			return g
		}
	}
	return "card"
}

// homeID6 is six random characters that tell two cards with one title apart.
func HomeID6() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// cardRoot is this room's card root, refusing one a home's removal could do harm in.
func (d *Service) CardRoot() (string, error) {
	set, _ := d.St.Setting(cardroot.Setting)
	scm, _ := d.St.Setting(gitsync.SettingSCMRoot)
	return cardroot.Resolve(set, gitsync.EffectiveSCMRoot(scm))
}

// homeDirs are the places inside one home.
type HomeDirs struct {
	Dir, Work, Tmp, Meta string
	// Brief is the folder BRIEF.md is written in: the home itself in the first layout, Meta in the flat one.
	Brief string
}

// DirsOf is the first layout, where a home holds work/, tmp/ and .atrium/. A row in any layout goes by RowDirs.
func DirsOf(path string) HomeDirs {
	dir := filepath.FromSlash(path)
	return HomeDirs{Dir: dir, Work: filepath.Join(dir, HomeWork), Tmp: filepath.Join(dir, HomeTmp), Meta: filepath.Join(dir, HomeMeta), Brief: dir}
}

// RowDirs are the places of a home in the layout its row says. A flat home is the working directory itself, and what
// atrium keeps for the card (tmp, says, the brief) is in the room's state folder, never in the repo tree.
func (d *Service) RowDirs(row store.CardHome) HomeDirs {
	if row.Layout != store.CardHomeFlat {
		return DirsOf(row.Path)
	}
	dir := filepath.FromSlash(row.Path)
	state := d.cardState(row)
	meta := filepath.Join(state, "meta")
	return HomeDirs{Dir: dir, Work: dir, Tmp: filepath.Join(state, HomeTmp), Meta: meta, Brief: meta}
}

func (d *Service) cardState(row store.CardHome) string {
	return filepath.Join(d.StateDir(), "card-homes", row.ID)
}

// homeOf is the open home a card works in, false for a card with none.
func (d *Service) HomeOf(cardID string) (store.CardHome, bool) {
	row, ok, err := d.St.CardHomeByCard(cardID)
	if err != nil || !ok || row.State == store.CardHomeRemoved || row.Kind == store.CardHomeTask {
		return store.CardHome{}, false
	}
	return row, true
}

// saysDir is where a long say from a launcher is written: the card's .atrium/says, "" for a card with no home.
func (d *Service) SaysDir(cardID string) string {
	if h, ok := d.HomeOf(cardID); ok {
		return filepath.Join(d.RowDirs(h).Meta, "says")
	}
	return ""
}

// homeRequest says which kind of home a launch wants, "" for none: a launch with a directory of its own, a launch onto
// a card that exists and a resume get none.
func HomeRequest(req shared.LaunchRequest, cwd string, onto bool) string {
	if cwd != "" || onto || req.Resume != "" {
		return ""
	}
	switch {
	case req.Throwaway:
		return store.CardHomeThrowaway
	case strings.TrimSpace(req.Repo) != "" && RepoIsRef(req.Repo):
		return store.CardHomeWorktree
	case req.Home:
		return store.CardHomeScratch
	}
	return ""
}

// RepoIsRef says whether a repo names something atrium can resolve (`host/owner/repo`, or an absolute path) and not a
// label such as `owner/repo`, which every launcher that records where it started has always sent.
func RepoIsRef(repo string) bool {
	repo = strings.TrimSpace(repo)
	if filepath.IsAbs(filepath.FromSlash(repo)) {
		return true
	}
	parts := strings.Split(repo, "/")
	return len(parts) == 3 && (strings.Contains(parts[0], ".") || parts[0] == gitsync.DefaultHost)
}

// homeLaunchRefusal is why a launch cannot have the home it asked for, before anything is made.
func HomeLaunchRefusal(req shared.LaunchRequest, cwd string) error {
	if cwd != "" && RepoIsRef(req.Repo) {
		return errors.New("pass cwd for a directory you made, or repo for one atrium makes, not both")
	}
	return nil
}

// makeHome records and makes a home. A worktree home leaves work/ to git, a scratch or throwaway home makes it empty.
// The row is written first, so a crash between the two leaves a row pointing at nothing and never a folder with none.
func (d *Service) MakeHome(kind, title, wire string) (store.CardHome, HomeDirs, error) {
	root, err := d.CardRoot()
	if err != nil {
		return store.CardHome{}, HomeDirs{}, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return store.CardHome{}, HomeDirs{}, fmt.Errorf("could not make the card root %s: %v", filepath.ToSlash(root), err)
	}
	slug := HomeSlug(title, wire)
	var path string
	for i := 0; ; i++ {
		path = filepath.Join(root, slug+"-"+HomeID6())
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			if _, taken, _ := d.St.CardHomeByPath(filepath.ToSlash(path)); !taken {
				break
			}
		}
		if i == 8 {
			return store.CardHome{}, HomeDirs{}, errors.New("could not find a free name for the card's home")
		}
	}
	if _, err := safepath.Contained(root, path); err != nil {
		return store.CardHome{}, HomeDirs{}, fmt.Errorf("the card's home %s is not inside the card root", filepath.ToSlash(path))
	}
	row, err := d.St.CardHomeNew(store.CardHome{Path: filepath.ToSlash(path), Kind: kind})
	if err != nil {
		return store.CardHome{}, HomeDirs{}, err
	}
	dd := DirsOf(row.Path)
	fail := func(err error) (store.CardHome, HomeDirs, error) {
		_ = RemoveTree(dd.Dir)
		_ = d.St.CardHomeSet(row.Path, store.CardHomeRemoved, "the home could not be made", "")
		return store.CardHome{}, HomeDirs{}, fmt.Errorf("could not make the card's home: %v", err)
	}
	for _, p := range []string{dd.Dir, dd.Tmp, dd.Meta} {
		if err := os.Mkdir(p, 0o755); err != nil {
			return fail(err)
		}
	}
	if kind != store.CardHomeWorktree {
		if err := os.Mkdir(dd.Work, 0o755); err != nil {
			return fail(err)
		}
	}
	return row, dd, nil
}

// flatName is a part of a flat home's path, refused when it could leave its folder.
func flatName(p string) (string, error) {
	if p == "" || p == "." || p == ".." || strings.ContainsAny(p, `/\:`) {
		return "", fmt.Errorf("%q cannot be a folder name in the card root", p)
	}
	return p, nil
}

// MakeFlatHome records and makes a home in the flat layout: the card's working directory is the home itself, at
// `<root>/<forge>/<org>/<repo>/<slug>` for place forge, org and repo, else `<root>/scratch/<slug>-<id6>`. A worktree
// home leaves the folder to git. What atrium keeps for the card is made in the state folder. The row is written first.
func (d *Service) MakeFlatHome(kind, title, wire string, place ...string) (store.CardHome, HomeDirs, error) {
	root, err := d.CardRoot()
	if err != nil {
		return store.CardHome{}, HomeDirs{}, err
	}
	parent := filepath.Join(root, "scratch")
	if len(place) > 0 {
		parent = root
		for _, p := range place {
			if p, err = flatName(p); err != nil {
				return store.CardHome{}, HomeDirs{}, err
			}
			parent = filepath.Join(parent, p)
		}
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return store.CardHome{}, HomeDirs{}, fmt.Errorf("could not make %s: %v", filepath.ToSlash(parent), err)
	}
	slug := HomeSlug(title, wire)
	var path string
	for i := 0; ; i++ {
		path = filepath.Join(parent, slug)
		if len(place) == 0 || i > 0 {
			path = filepath.Join(parent, slug+"-"+HomeID6())
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			if _, taken, _ := d.St.CardHomeByPath(filepath.ToSlash(path)); !taken {
				break
			}
		}
		if i == 8 {
			return store.CardHome{}, HomeDirs{}, errors.New("could not find a free name for the card's home")
		}
	}
	if _, err := safepath.Contained(root, path); err != nil {
		return store.CardHome{}, HomeDirs{}, fmt.Errorf("the card's home %s is not inside the card root", filepath.ToSlash(path))
	}
	row, err := d.St.CardHomeNew(store.CardHome{Path: filepath.ToSlash(path), Kind: kind, Layout: store.CardHomeFlat})
	if err != nil {
		return store.CardHome{}, HomeDirs{}, err
	}
	dd := d.RowDirs(row)
	fail := func(err error) (store.CardHome, HomeDirs, error) {
		_ = RemoveTree(d.cardState(row))
		if kind != store.CardHomeWorktree {
			_ = RemoveTree(dd.Dir)
		}
		_ = d.St.CardHomeSet(row.Path, store.CardHomeRemoved, "the home could not be made", "")
		return store.CardHome{}, HomeDirs{}, fmt.Errorf("could not make the card's home: %v", err)
	}
	for _, p := range []string{dd.Tmp, dd.Meta} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return fail(err)
		}
	}
	if kind != store.CardHomeWorktree {
		if err := os.Mkdir(dd.Dir, 0o755); err != nil {
			return fail(err)
		}
	}
	return row, dd, nil
}

// resolveRepo is the clone a `repo` names: an absolute path to a clone on this room, or `host/owner/repo`, found under
// git.scm_root and cloned from the hub when it is not there yet.
func (d *Service) ResolveRepo(ctx context.Context, repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	if filepath.IsAbs(filepath.FromSlash(repo)) {
		dir := filepath.FromSlash(repo)
		if !shared.HasDotGit(dir) {
			return "", fmt.Errorf("in a copy needs a git repository, and %s is not one on this room. launch in place instead", repo)
		}
		return dir, nil
	}
	if first, rest, ok := strings.Cut(repo, "/"); ok && first == gitsync.DefaultHost {
		repo = "github.com/" + rest
	}
	ref, err := gitsync.ParseURL("https://" + repo)
	if err != nil {
		return "", err
	}
	_, dest, err := d.Scm(nil).ClonePath(ref)
	if err != nil {
		return "", err
	}
	if shared.HasDotGit(dest) {
		return dest, nil
	}
	res, err := d.CloneFromHub(ctx, "https://"+repo)
	if err != nil {
		return "", err
	}
	if res.Path != "" {
		return filepath.FromSlash(res.Path), nil
	}
	return dest, nil
}

// OriginRef is the forge repo a clone's origin, else its hub remote, names. A card home's work/ is under the card root,
// so its path says no `host/owner/repo` and the room's git reading keeps only the clone's folder name. The board keys
// repo colours on this.
func OriginRef(clone string) (gitsync.Ref, bool) {
	if out, err := shared.GitIn(clone, gitexec.RemoteGetURL{Name: "origin"}); err == nil {
		if ref, err := gitsync.ParseURL(strings.TrimSpace(out)); err == nil {
			return ref, true
		}
	}
	// A clone made from the hub has only a hub remote, `http://<room>/git/hub/<host>/<owner>/<repo>.git`.
	out, err := shared.GitIn(clone, gitexec.RemoteGetURL{Name: "hub"})
	if err != nil {
		return gitsync.Ref{}, false
	}
	u, err := url.Parse(strings.TrimSpace(out))
	if err != nil {
		return gitsync.Ref{}, false
	}
	_, rest, ok := strings.Cut(u.Path, gitsync.StorePrefix)
	if !ok {
		return gitsync.Ref{}, false
	}
	ref, err := gitsync.ParseName(strings.TrimSuffix(strings.Trim(rest, "/"), ".git"))
	return ref, err == nil
}

// BackfillHomeOrigins gives each worktree home's card the host and org of its clone's origin, for cards launched before
// LaunchHome recorded them. A card that already has either is left alone.
func (d *Service) BackfillHomeOrigins() int {
	rows, err := d.St.CardHomesOpen()
	if err != nil {
		return 0
	}
	n := 0
	for _, row := range rows {
		if row.Kind != store.CardHomeWorktree || row.Card == "" || row.Clone == "" {
			continue
		}
		t, err := d.St.Get(row.Card)
		if err != nil || t.Host != "" || t.Org != "" {
			continue
		}
		ref, ok := OriginRef(filepath.FromSlash(row.Clone))
		if !ok {
			continue
		}
		if d.St.SetPlace(t.ID, store.Place{Host: ref.Host, Org: ref.Owner}) == nil {
			n++
		}
	}
	return n
}

var BranchOK = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// addHomeWorktree puts `<home>/work` on a branch of the clone, made from base when the branch is new. Argv, never a shell.
func AddHomeWorktree(clone string, dd HomeDirs, branch, base, slug string, env []string) (usedBranch, usedBase string, err error) {
	named := strings.TrimSpace(branch) != ""
	if branch = strings.TrimSpace(branch); branch == "" {
		branch = "claude/" + slug
	}
	if !BranchOK.MatchString(branch) || strings.Contains(branch, "..") {
		return "", "", fmt.Errorf("%q is not a branch name atrium will make a worktree on", branch)
	}
	if _, err := shared.GitIn(clone, gitexec.CheckRefFormat{Name: branch, Branch: true}); err != nil {
		return "", "", fmt.Errorf("%q is not a branch name: %v", branch, err)
	}
	if _, err := shared.GitIn(clone, gitexec.RevParseGitDirs{GitDir: true}); err != nil {
		return "", "", gitRefusal(clone, err)
	}
	fromDefault := false
	if base = strings.TrimSpace(base); base == "" {
		base, fromDefault = DefaultBase(clone), true
	}
	if !BranchOK.MatchString(base) || strings.Contains(base, "..") {
		return "", "", fmt.Errorf("%q is not a start atrium will branch from", base)
	}
	if named && !localBranch(clone, branch) && fetchHubBranch(clone, branch, env) {
		_, err = shared.GitIn(clone, gitexec.WorktreeAdd{Path: dd.Work, NewBranch: branch, Commitish: "hub/" + branch})
		return branch, "", WrapGit("add the worktree", err)
	}
	if localBranch(clone, branch) {
		if at := BranchHeldAt(clone, branch); at != "" {
			return "", "", fmt.Errorf("branch %s is already checked out at %s: pick another branch, or open that card", branch, at)
		}
		_, err = shared.GitIn(clone, gitexec.WorktreeAdd{Path: dd.Work, Commitish: branch})
		return branch, "", WrapGit("add the worktree", err)
	}
	if fromDefault && Unborn(clone) {
		base = shared.DefaultCullInto
	}
	fresh, ferr := freshHubBase(clone, base, env)
	if ferr != nil && !(fromDefault && Unborn(clone)) {
		return "", "", ferr
	}
	if ferr == nil {
		base = fresh
	}
	if !RefExists(clone, base) {
		if Unborn(clone) {
			_, err = shared.GitIn(clone, gitexec.WorktreeAdd{Path: dd.Work, NewBranch: branch, Orphan: true})
			return branch, "", WrapGit("add the worktree", err)
		}
		return "", "", fmt.Errorf("branch %s does not exist in this repo: pick another base for the card, or fetch %s into the clone first", base, base)
	}
	_, err = shared.GitIn(clone, gitexec.WorktreeAdd{Path: dd.Work, NewBranch: branch, Commitish: base})
	return branch, base, WrapGit("add the worktree", err)
}

// gitRefusal is git's own reason a clone cannot be read, and for another account's checkout the command that lets it
// through, because every later git call here swallows its error and reads as a missing branch.
func gitRefusal(clone string, err error) error {
	if strings.Contains(err.Error(), "dubious ownership") {
		return fmt.Errorf("git refuses %s: %v. as the account the room runs as, run `git config --global --add "+
			"safe.directory %s`, then launch again", clone, err, filepath.ToSlash(clone))
	}
	return fmt.Errorf("git cannot read %s: %v", clone, err)
}

// notOnHub is a fetch the hub answered with a missing repository, as when the clone's hub remote names another
// atrium or a repo this hub never held. An unreachable hub is not this.
func notOnHub(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "' not found") || strings.Contains(m, "returned error: 404")
}

// freshHubBase is the hub's claude/main, fetched now, for a clone that has a hub remote, because the clone's own
// claude/main can be weeks behind. A fetch that fails refuses the launch rather than branching from stale code.
func freshHubBase(clone, base string, env []string) (string, error) {
	if !hasHubRemote(clone) {
		return base, nil
	}
	if base != shared.DefaultCullInto {
		if !localBranch(clone, base) && fetchHubBranch(clone, base, env) {
			return "hub/" + base, nil
		}
		return base, nil
	}
	const tip = "hub/" + shared.DefaultCullInto
	spec := "+refs/heads/" + shared.DefaultCullInto + ":refs/remotes/" + tip
	if _, err := shared.GitWith(gitexec.Opts{Dir: clone, Env: env}, gitexec.Fetch{Remote: "hub", Refspecs: []string{spec}, NoTags: true, Quiet: true}); err != nil {
		if notOnHub(err) && localBranch(clone, base) {
			log.Printf("[atrium] this hub does not hold %s, so the copy is based on the clone's own %s: %v", clone, base, err)
			return base, nil
		}
		return "", fmt.Errorf("the hub's %s could not be fetched, so this launch would start from a stale one: %v", shared.DefaultCullInto, err)
	}
	return tip, nil
}

func hasHubRemote(clone string) bool {
	remotes, err := shared.GitIn(clone, gitexec.RemoteList{})
	return err == nil && slices.Contains(strings.Fields(remotes), "hub")
}

func localBranch(clone, branch string) bool {
	_, err := shared.GitIn(clone, gitexec.RevParseVerify{Rev: "refs/heads/" + branch, Quiet: true})
	return err == nil
}

// fetchHubBranch fetches the hub's branch into hub/<branch> and says whether the hub had it, so a launch on a branch
// the room's clone lacks starts from the hub's instead of failing.
func fetchHubBranch(clone, branch string, env []string) bool {
	if !hasHubRemote(clone) {
		return false
	}
	spec := "+refs/heads/" + branch + ":refs/remotes/hub/" + branch
	_, err := shared.GitWith(gitexec.Opts{Dir: clone, Env: env}, gitexec.Fetch{Remote: "hub", Refspecs: []string{spec}, NoTags: true, Quiet: true})
	return err == nil && RefExists(clone, "refs/remotes/hub/"+branch)
}

// BranchState is what a launch on a branch of a clone would meet, for the launch dialog to warn before it launches.
type BranchState struct {
	Branch string `json:"branch"`
	Exists bool   `json:"exists"`
	Ahead  int    `json:"ahead"`
	Last   string `json:"last,omitempty"`
	HeldAt string `json:"held_at,omitempty"`
	HeldBy string `json:"held_by,omitempty"`
	Free   string `json:"free"`
}

// BranchCheck answers BranchStateIn for the clone a repo names, and never clones: a repo not on this room has no
// branches yet, so any name is free.
func (d *Service) BranchCheck(repo, branch string) (BranchState, error) {
	branch = strings.TrimSpace(branch)
	if !BranchOK.MatchString(branch) || strings.Contains(branch, "..") {
		return BranchState{}, fmt.Errorf("%q is not a branch name atrium will make a worktree on", branch)
	}
	clone := ""
	repo = strings.TrimSpace(repo)
	if filepath.IsAbs(filepath.FromSlash(repo)) {
		clone = filepath.FromSlash(repo)
	} else if ref, err := gitsync.ParseURL("https://" + repo); err == nil {
		if _, dest, err := d.Scm(nil).ClonePath(ref); err == nil {
			clone = dest
		}
	}
	if clone == "" || !shared.HasDotGit(clone) {
		return BranchState{Branch: branch, Free: branch}, nil
	}
	bs := BranchStateIn(clone, branch)
	if bs.HeldAt != "" {
		dir := filepath.Dir(filepath.FromSlash(bs.HeldAt))
		// A flat home is the worktree itself, and a home of the first layout holds it as work/.
		if row, ok, _ := d.St.CardHomeByPath(bs.HeldAt); ok && row.Layout == store.CardHomeFlat {
			bs.HeldBy = row.Card
		} else if row, ok, _ := d.St.CardHomeByPath(filepath.ToSlash(dir)); ok {
			bs.HeldBy = row.Card
		} else if rows, err := d.St.CardHomesOpen(); err == nil {
			// git reports the real path; a symlinked or 8.3 temp dir stores another spelling of it.
			want, _ := filepath.EvalSymlinks(dir)
			wantFlat, _ := filepath.EvalSymlinks(filepath.FromSlash(bs.HeldAt))
			for _, r := range rows {
				if got, err := filepath.EvalSymlinks(filepath.FromSlash(r.Path)); err == nil && want != "" &&
					(strings.EqualFold(got, want) || r.Layout == store.CardHomeFlat && strings.EqualFold(got, wantFlat)) {
					bs.HeldBy = r.Card
					break
				}
			}
		}
	}
	return bs, nil
}

// BranchStateIn reads a branch of a clone: whether it exists, how far it is past the base a new branch starts from,
// its last commit, the worktree holding it, and the first `branch-N` that neither exists nor is held.
func BranchStateIn(clone, branch string) BranchState {
	bs := BranchState{Branch: branch, Free: branch}
	taken := func(b string) bool {
		_, err := shared.GitIn(clone, gitexec.RevParseVerify{Rev: "refs/heads/" + b, Quiet: true})
		return err == nil || BranchHeldAt(clone, b) != ""
	}
	if _, err := shared.GitIn(clone, gitexec.RevParseVerify{Rev: "refs/heads/" + branch, Quiet: true}); err == nil {
		bs.Exists = true
		if n, err := shared.GitIn(clone, gitexec.RevListCount{Revs: []string{DefaultBase(clone) + ".." + branch}}); err == nil {
			bs.Ahead, _ = strconv.Atoi(strings.TrimSpace(n))
		}
		bs.Last, _ = shared.GitIn(clone, gitexec.Log{Revs: []string{branch}, MaxCount: 1, Format: "%cI"})
	}
	bs.HeldAt = BranchHeldAt(clone, branch)
	if bs.Exists || bs.HeldAt != "" {
		for n := 2; n < 100; n++ {
			if b := fmt.Sprintf("%s-%d", branch, n); !taken(b) {
				bs.Free = b
				break
			}
		}
	}
	return bs
}

// BranchHeldAt is the worktree of a clone that has a branch checked out, or "".
func BranchHeldAt(clone, branch string) string {
	out, err := shared.GitIn(clone, gitexec.WorktreeList{})
	if err != nil {
		return ""
	}
	at := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			at = p
		} else if line == "branch refs/heads/"+branch {
			return filepath.ToSlash(at)
		}
	}
	return ""
}

func WrapGit(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("could not %s: %v", what, err)
}

// RefExists says rev names a commit in the clone.
func RefExists(clone, rev string) bool {
	_, err := shared.GitIn(clone, gitexec.RevParseVerify{Rev: rev + "^{commit}", Quiet: true})
	return err == nil
}

// HeadUnborn says the clone's default branch has no commit, whatever other branches exist.
func HeadUnborn(clone string) bool {
	return !RefExists(clone, "HEAD")
}

// Unborn says a clone has no commit yet, as a fresh `git init` has none: there is no base to branch from.
func Unborn(clone string) bool {
	_, err := shared.GitIn(clone, gitexec.RevParseVerify{Rev: "HEAD^{commit}", Quiet: true})
	if err == nil {
		return false
	}
	out, err := shared.GitIn(clone, gitexec.ForEachRef{Count: 1})
	return err == nil && strings.TrimSpace(out) == ""
}

// defaultBase is where a new branch starts: the clone's claude/main, else its default branch.
func DefaultBase(clone string) string {
	if _, err := shared.GitIn(clone, gitexec.RevParseVerify{Rev: "refs/heads/" + shared.DefaultCullInto, Quiet: true}); err == nil {
		return shared.DefaultCullInto
	}
	if out, err := shared.GitIn(clone, gitexec.SymbolicRef{Name: "refs/remotes/origin/HEAD", Short: true}); err == nil && out != "" {
		return out
	}
	if out, err := shared.GitIn(clone, gitexec.SymbolicRef{Name: "HEAD", Short: true}); err == nil && out != "" {
		return out
	}
	return "HEAD"
}

// homeEnv is what a runner in a home sees, over the harness and the machine: its temp folders and where its home is.
func HomeEnv(dd HomeDirs) map[string]string {
	tmp := dd.Tmp
	return map[string]string{
		"TMP": tmp, "TEMP": tmp, "TMPDIR": tmp,
		"ATRIUM_HOME": filepath.ToSlash(dd.Dir),
	}
}

// removeTree removes a folder and everything in it. A link or junction inside is removed as a link and never followed,
// so what it points at is untouched.
func RemoveTree(path string) error {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return RemoveOne(path)
	}
	ents, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := RemoveTree(filepath.Join(path, e.Name())); err != nil {
			return err
		}
	}
	return RemoveOne(path)
}

func RemoveOne(path string) error {
	err := os.Remove(path)
	if err != nil && !os.IsNotExist(err) {
		_ = os.Chmod(path, 0o666)
		err = os.Remove(path)
	}
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// homeGuard is the folder a ledger row names, once it is known to be a real folder inside the card root and not the root.
func (d *Service) HomeGuard(row store.CardHome) (string, error) {
	root, err := d.CardRoot()
	if err != nil {
		return "", err
	}
	path := filepath.FromSlash(row.Path)
	real, err := safepath.Contained(root, path)
	if err != nil {
		return "", fmt.Errorf("%s is not inside the card root, so atrium will not remove it", row.Path)
	}
	if shared.SamePath(real, root) || shared.SamePath(path, root) {
		return "", errors.New("that is the card root itself, which atrium never removes")
	}
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return "", fmt.Errorf("%s is a link, so atrium will not remove it", row.Path)
	}
	return path, nil
}

// HubHas says whether the hub's mirror, as read back into the clone, holds the commit.
// The fetch carries the token the room's own forwarder needs, which refuses a fetch without one.
func (d *Service) HubHas(clone, tip string) bool {
	id := launchFetchCard + strconv.FormatInt(time.Now().UnixNano(), 10)
	d.HubGit.Stashing.Store(id, true)
	defer d.HubGit.Stashing.Delete(id)
	return hubHasWith(clone, tip, d.hubFetchEnv(id, clone))
}

func hubHasWith(clone, tip string, env []string) bool {
	if remotes, err := shared.GitIn(clone, gitexec.RemoteList{}); err != nil || !ContainsLine(remotes, "hub") {
		return false
	}
	_, _ = shared.GitWith(gitexec.Opts{Dir: clone, Env: env}, gitexec.Fetch{Remote: "hub", Quiet: true})
	out, err := shared.GitIn(clone, gitexec.ForEachRef{Contains: tip, Format: "%(refname)", Patterns: []string{"refs/remotes/hub"}})
	return err == nil && out != ""
}

func ContainsLine(s, line string) bool {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}

// homeWorkState reads a worktree home's work/ before anything goes: why it cannot be removed ("" when it can), and
// whether the branch tip is on the hub, which decides whether the local branch goes too.
func (d *Service) HomeWorkState(row store.CardHome, dd HomeDirs) (why, branch string, onHub bool) {
	if _, err := os.Stat(dd.Work); err != nil {
		return "", "", false
	}
	if ents, err := os.ReadDir(dd.Work); err == nil && len(ents) == 0 {
		return "", "", false
	}
	status, err := shared.GitIn(dd.Work, gitexec.Status{V1: true, Untracked: "normal"})
	if err != nil {
		return "work/ could not be read: " + small.FirstLine(err.Error()), "", false
	}
	if status != "" {
		lines := 0
		for _, l := range strings.Split(status, "\n") {
			if l = strings.TrimSpace(l); l != "" && l != "?? BRIEF.md" {
				lines++
			}
		}
		if lines > 0 {
			return "work/ has " + shared.Plural(lines, "uncommitted file"), "", false
		}
	}
	branch, _ = shared.GitIn(dd.Work, gitexec.SymbolicRef{Name: "HEAD", Short: true})
	if branch == "" {
		branch = row.Branch
	}
	tip, err := shared.GitIn(dd.Work, gitexec.RevParseVerify{Rev: "HEAD", Quiet: true})
	if err != nil {
		return "work/ has no commit to check", branch, false
	}
	clone := row.Clone
	if clone == "" {
		clone = dd.Work
	}
	if d.HubHas(clone, tip) {
		return "", branch, true
	}
	if branch != "" {
		if ok, err := d.LandedInto(dd.Work, branch, shared.DefaultCullInto); err == nil && ok {
			return "", branch, false
		}
	}
	ahead, _ := shared.GitIn(dd.Work, gitexec.RevListCount{Revs: []string{tip}, NotRemote: "hub"})
	if ahead == "" {
		ahead = "some"
	}
	return fmt.Sprintf("%s is %s commits ahead of the hub and not landed on %s", shared.OrDefault(branch, "its branch"), ahead,
		shared.DefaultCullInto), branch, false
}

// reclaimHome removes a home whole, after the checks, and records what became of it. force skips the checks on the
// work and never the safety rules: the board's Disk view is the one caller that may. A failed check keeps the home with
// the reason, and the card's launcher gets one notice.
func (d *Service) ReclaimHome(t *store.Task, row store.CardHome, force bool) (removed bool, kept, branch string) {
	removed, kept, branch, _ = d.ReclaimHomeBranch(t, row, force)
	return
}

// reclaimHomeBranch is reclaimHome that also says whether the local branch was in fact deleted.
func (d *Service) ReclaimHomeBranch(t *store.Task, row store.CardHome, force bool) (removed bool, kept, branch string, branchGone bool) {
	keep := func(reason string) (bool, string, string, bool) {
		if row.State != store.CardHomeKept || row.Reason != reason {
			_ = d.St.CardHomeSet(row.Path, store.CardHomeKept, reason, row.Owed)
			if t != nil {
				d.NotifyLauncher(t, SourceHomeKept, row.Path+"|"+reason,
					fmt.Sprintf("the home of %s was kept: %s. It is at %s", t.DisplayTitle(), reason, row.Path))
			}
			log.Printf("[atrium] kept the home %s: %s", row.Path, reason)
		}
		return false, reason, branch, false
	}
	path, err := d.HomeGuard(row)
	if err != nil {
		return keep(err.Error())
	}
	if t != nil && !d.WaitRunnerGone(t.ID, HomeGoneWait) {
		return keep("its runner was still up after " + HomeGoneWait.String())
	}
	dd := d.RowDirs(row)
	onHub := false
	if row.Kind == store.CardHomeWorktree {
		var why string
		why, branch, onHub = d.HomeWorkState(row, dd)
		if why != "" && !force {
			return keep(why)
		}
	}
	if t != nil {
		d.CloseShell(t.ID)
	}
	if row.Kind == store.CardHomeWorktree {
		if clone := d.HomeClone(row, dd); clone != "" {
			if _, err := os.Stat(dd.Work); err == nil {
				if _, err := shared.GitIn(clone, gitexec.WorktreeRemove{Path: dd.Work, Force: 1}); err != nil {
					log.Printf("[atrium] git kept the worktree %s: %v", dd.Work, err)
				}
			}
			_, _ = shared.GitIn(clone, gitexec.WorktreePrune{})
			if onHub && branch != "" && !shared.ProtectedBranch(branch, shared.DefaultCullInto) {
				if _, err := shared.GitIn(clone, gitexec.BranchDelete{Branch: branch}); err == nil {
					branchGone = true
				} else {
					log.Printf("[atrium] kept the branch %s of %s: %v", branch, row.Path, err)
				}
			}
		}
	}
	if err := RemoveTree(path); err != nil {
		return keep("the folder could not be removed: " + small.FirstLine(err.Error()))
	}
	if row.Layout == store.CardHomeFlat {
		_ = RemoveTree(d.cardState(row))
		d.pruneEmptyParents(path)
	}
	_ = d.St.CardHomeSet(row.Path, store.CardHomeRemoved, "", row.Owed)
	log.Printf("[atrium] removed the home %s", row.Path)
	return true, "", branch, branchGone
}

// pruneEmptyParents removes the empty folders a flat home leaves above it, up to and never including the card root.
func (d *Service) pruneEmptyParents(path string) {
	root, err := d.CardRoot()
	if err != nil {
		return
	}
	for dir := filepath.Dir(path); !shared.SamePath(dir, root) && strings.HasPrefix(filepath.ToSlash(dir), filepath.ToSlash(root)+"/"); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			return
		}
	}
}

// homeClone is the clone a worktree home was added from: the ledger's, else the one its .git file points back to.
func (d *Service) HomeClone(row store.CardHome, dd HomeDirs) string {
	if row.Clone != "" && shared.HasDotGit(row.Clone) {
		return filepath.FromSlash(row.Clone)
	}
	common, err := shared.GitIn(dd.Work, gitexec.RevParseGitDirs{Absolute: true, Common: true})
	if err != nil {
		return ""
	}
	return filepath.Dir(filepath.Clean(common))
}

// cullHome is atrium_close merged=true on a card that has a home: the runner leaves, then the home goes by its ledger
// row. The launcher's call is the acceptance, so the card closes as accepted even when a check kept the home.
func (d *Service) CullHome(t *store.Task, into string, row store.CardHome) (*shared.CullResult, error) {
	res := &shared.CullResult{Card: t.ID, Into: into, Worktree: t.Worktree}
	if err := d.LeaveForCull(t, res); err != nil {
		return nil, err
	}
	freed := HomeBytes(row.Path)
	removed, kept, branch, gone := d.ReclaimHomeBranch(t, row, false)
	res.Branch = branch
	res.WorktreeRemoved, res.ScratchRemoved, res.BriefRemoved, res.BranchDeleted = removed, removed, removed, gone
	res.Kept = kept
	if removed {
		res.BytesFreed = freed
	}
	return d.Culled(t, res), nil
}

// sweepHomes is the sweep's step for the ledger: a live row whose folder is gone is marked removed, a kept row is
// tried again, and a throwaway whose runner has exited is removed, as a backstop for a restart between exit and cleanup.
func (d *Service) SweepHomes() error {
	rows, err := d.St.CardHomesOpen()
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Kind == store.CardHomeTask {
			continue
		}
		if _, err := os.Lstat(filepath.FromSlash(row.Path)); os.IsNotExist(err) {
			_ = d.St.CardHomeSet(row.Path, store.CardHomeRemoved, "the folder was already gone", row.Owed)
			continue
		}
		if row.Card == "" {
			continue
		}
		t, err := d.St.Get(row.Card)
		if err != nil {
			continue
		}
		switch {
		case row.Kind == store.CardHomeThrowaway && !t.Throwaway:
		case row.Kind == store.CardHomeThrowaway && !d.HasSession(t.ID) && t.PID <= 0:
			d.EndThrowaway(t.ID)
		case row.State == store.CardHomeKept && strings.HasPrefix(row.Reason, "the folder could not be removed") && !d.HasSession(t.ID):
			d.ReclaimHome(t, row, false)
		}
	}
	return nil
}

// homeBytes is the size of a home on disk, links not followed.
func HomeBytes(path string) int64 {
	return wtfree.DirSize(context.Background(), filepath.FromSlash(path))
}

// ClonePlace is the forge, org and repo folders a worktree home of the clone goes under.
func ClonePlace(clone string) []string {
	if ref, ok := OriginRef(clone); ok {
		return []string{ref.Host, ref.Owner, ref.Repo}
	}
	return []string{"local", "local", filepath.Base(clone)}
}

// launchHome makes the home a launch asked for. A worktree home adds `work/` to the clone named by repo, a scratch home
// wears the keep-open tag as a scratch launch does, and a throwaway home is removed when its runner exits.
func (d *Service) LaunchHome(kind string, req *shared.LaunchRequest) (store.CardHome, HomeDirs, error) {
	clone := ""
	if kind == store.CardHomeWorktree {
		ctx, cancel := context.WithTimeout(context.Background(), CloneTimeout)
		defer cancel()
		var err error
		if clone, err = d.ResolveRepo(ctx, req.Repo); err != nil {
			return store.CardHome{}, HomeDirs{}, err
		}
	}
	leaf := "card"
	if r := strings.Trim(strings.ReplaceAll(strings.TrimSpace(req.Repo), `\`, "/"), "/"); r != "" {
		leaf = r[strings.LastIndex(r, "/")+1:]
	}
	var place []string
	if kind == store.CardHomeWorktree {
		place = ClonePlace(clone)
	}
	row, dd, err := d.MakeFlatHome(kind, req.Title, leaf, place...)
	if err != nil {
		return store.CardHome{}, HomeDirs{}, err
	}
	if kind == store.CardHomeWorktree {
		fetchCard := launchFetchCard + strconv.FormatInt(time.Now().UnixNano(), 10)
		d.HubGit.Stashing.Store(fetchCard, true)
		branch, base, err := AddHomeWorktree(clone, dd, req.Branch, req.Base, HomeSlug(req.Title, leaf), d.hubFetchEnv(fetchCard, clone))
		d.HubGit.Stashing.Delete(fetchCard)
		if err != nil {
			d.ReclaimHome(nil, row, true)
			return store.CardHome{}, HomeDirs{}, err
		}
		row.Clone, row.Branch, row.Base = filepath.ToSlash(clone), branch, base
		if err := d.St.CardHomeWorktree(row.Path, row.Clone, branch, base); err != nil {
			d.ReclaimHome(nil, row, true)
			return store.CardHome{}, HomeDirs{}, err
		}
		req.Branch = branch
		if ref, ok := OriginRef(clone); ok && req.Host == "" && req.Org == "" {
			req.Host, req.Org = ref.Host, ref.Owner
		}
	}
	return row, dd, nil
}
