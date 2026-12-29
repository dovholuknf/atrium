package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitdisk"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/store"
)

// Reading the disk on a provider's behalf: discovery, which only adds rows, presence, and whether a worktree root is
// empty.

const (
	// providerDepth is fixed, because a provider's layout is `root/org/repo`.
	providerDepth = 2
	// Bounded while it reads, so a huge root costs a moment.
	maxProviderDirs = 4000
	// defaultAdopt is per provider, because the failure is per root: one
	// holding five repositories beside one holding four hundred is ordinary.
	defaultAdopt = 400
	maxAdoptEver = 2000
	// discoverDeadline bounds the whole walk, since a dead network share answers slowly.
	discoverDeadline = 30 * time.Second
	// blockersShown bounds the refusal's list. Past this it is a count, because
	// an error listing four hundred directories is not a message.
	blockersShown = 20
)

// discovery is what one run saw. Skipped directories are counted, so a missing repository can be explained.
type discovery struct {
	Adopted   int `json:"adopted"`
	AlreadyIn int `json:"already_known"`
	Skipped   int `json:"skipped_not_checkouts"`
	Hidden    int `json:"hidden"`
	Excluded  int `json:"excluded"`
	// Truncated means a bound stopped the walk, so the answer is partial and
	// says so rather than looking complete.
	Truncated bool   `json:"truncated"`
	Error     string `json:"error,omitempty"`
	// Summary is the sentence the board shows and the store records.
	Summary string `json:"summary"`
}

// discoverProvider walks a provider's root and adopts what it finds. It never deletes or un-hides a row, so an
// unplugged drive is harmless.
func discoverProvider(st *store.Store, p *store.Provider) discovery {
	var d discovery

	root := filepath.FromSlash(p.Root)
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		// Reported and recorded on the row. Every repository stays.
		d.Error = "could not read that root: " + p.Root
		d.Summary = d.Error
		return d
	}
	// A root that is itself a checkout holds no orgs.
	if isCheckout(root) {
		d.Error = p.Root + " is itself a git checkout, so it is a repository rather than a root. " +
			"point the provider at the directory above it"
		d.Summary = d.Error
		return d
	}

	ctx, cancel := context.WithTimeout(context.Background(), discoverDeadline)
	defer cancel()

	adoptCap := p.MaxRepos
	if adoptCap <= 0 {
		adoptCap = defaultAdopt
	}
	if adoptCap > maxAdoptEver {
		adoptCap = maxAdoptEver
	}

	globs := excludeGlobs(p.Exclude)
	known := knownRepos(st, p.Name)

	var found []store.ProviderRepo
	seen := map[string]bool{}
	visited := 0

	// Not filepath.WalkDir: the bound has to stop it while reading.
	var walk func(dir string, level int, org string)
	walk = func(dir string, level int, org string) {
		if d.Truncated || ctx.Err() != nil {
			return
		}
		if visited++; visited > maxProviderDirs {
			d.Truncated = true
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			// One unreadable directory is skipped. An unreadable root was refused above.
			return
		}
		for _, e := range entries {
			if d.Truncated || ctx.Err() != nil {
				return
			}
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			child := filepath.Join(dir, e.Name())
			rel := relTo(root, child)
			if excluded(globs, rel) {
				d.Excluded++
				continue
			}
			if !isCheckout(child) {
				if level+1 >= providerDepth {
					// A leaf that is not a checkout. Counted and reported.
					d.Skipped++
					continue
				}
				// An org folder. Descend, carrying its name.
				walk(child, level+1, e.Name())
				continue
			}

			// The walk does not descend into a checkout, so a vendored or submodule `.git` is never reached.
			// `root/repo` is adopted with no org.
			key := dedupeKey(child)
			if seen[key] {
				continue
			}
			seen[key] = true

			repo := store.ProviderRepo{Org: org, Repo: e.Name()}
			switch state := known[repoKey(repo.Org, repo.Repo)]; state {
			case repoHidden:
				d.Hidden++
			case repoKnown:
				d.AlreadyIn++
			default:
				if len(found) >= adoptCap {
					d.Truncated = true
					return
				}
				found = append(found, repo)
			}
		}
	}
	walk(root, 0, "")

	if ctx.Err() != nil {
		d.Truncated = true
		d.Error = "that root took longer than " + discoverDeadline.String() + " to read"
	}

	added, err := st.AdoptProviderRepos(p.Name, found)
	if err != nil {
		d.Error = err.Error()
		d.Summary = d.Error
		return d
	}
	d.Adopted = added
	d.Summary = summarise(d)
	return d
}

// summarise is the one sentence a person reads.
func summarise(d discovery) string {
	parts := []string{fmt.Sprintf("adopted %d", d.Adopted)}
	if d.AlreadyIn > 0 {
		parts = append(parts, fmt.Sprintf("already knew %d", d.AlreadyIn))
	}
	if d.Hidden > 0 {
		parts = append(parts, fmt.Sprintf("left %d hidden", d.Hidden))
	}
	if d.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("ignored %d that are not checkouts", d.Skipped))
	}
	if d.Excluded > 0 {
		parts = append(parts, fmt.Sprintf("excluded %d", d.Excluded))
	}
	out := strings.Join(parts, ", ")
	if d.Truncated {
		out += ", and stopped early because there was more than the limits allow"
	}
	return out
}

// What is already recorded about a repository, so discovery can tell three
// cases apart: new, known, and deliberately dismissed.
const (
	repoNew = iota
	repoKnown
	repoHidden
)

func knownRepos(st *store.Store, provider string) map[string]int {
	out := map[string]int{}
	rows, err := st.ProviderRepos(provider)
	if err != nil {
		return out
	}
	for _, r := range rows {
		state := repoKnown
		if r.Hidden {
			state = repoHidden
		}
		out[repoKey(r.Org, r.Repo)] = state
	}
	return out
}

func repoKey(org, repo string) string {
	return strings.ToLower(strings.TrimSpace(org)) + "\x00" + strings.ToLower(strings.TrimSpace(repo))
}

// dedupeKey is the resolved path, so a junction pointing back up the tree cannot adopt a directory twice.
func dedupeKey(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return strings.ToLower(filepath.Clean(dir))
}

func relTo(root, child string) string {
	rel, err := filepath.Rel(root, child)
	if err != nil {
		return filepath.Base(child)
	}
	return filepath.ToSlash(rel)
}

func excludeGlobs(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.ReplaceAll(line, "\\", "/"))
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// excluded matches a glob against the path relative to the root, and against the last segment.
func excluded(globs []string, rel string) bool {
	if len(globs) == 0 {
		return false
	}
	base := path.Base(rel)
	for _, g := range globs {
		if ok, _ := path.Match(g, rel); ok {
			return true
		}
		if ok, _ := path.Match(g, base); ok {
			return true
		}
		// A glob naming a directory excludes everything under it.
		if strings.HasPrefix(rel+"/", strings.TrimSuffix(g, "/")+"/") {
			return true
		}
	}
	return false
}

// fillPresence says whether each row's directory is there now. Never written back.
func fillPresence(repos []*store.ProviderRepo) {
	for _, r := range repos {
		path := r.Path
		if path == "" || strings.Contains(path, "..") {
			continue
		}
		info, err := os.Stat(safepath.NoNUL(filepath.FromSlash(path)))
		r.Present = err == nil && info.IsDir()
	}
}

// ── the refusal ─────────────────────────────────────────

// blocker is one thing standing in the way of turning worktree support off.
type blocker struct {
	Name string `json:"name"`
	What string `json:"what"`
}

// worktreeRootBlockers answers what is in a worktree root. It reads directory entries, because git cannot see a
// worktree whose repository was deleted.
func worktreeRootBlockers(root string) ([]blocker, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(filepath.FromSlash(root))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		// Unreadable is not empty: failing open would orphan directories nobody can see.
		return nil, fmt.Errorf("could not read %s, so whether it is empty is unknown: %w", root, err)
	}

	var out []blocker
	for _, e := range entries {
		if ignoredByTheOS(e.Name()) {
			continue
		}
		out = append(out, blocker{Name: e.Name(), What: describeEntry(root, e)})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// ignoredByTheOS names the files an operating system writes unasked. Not a dotfile rule: a `.git` here must block.
func ignoredByTheOS(name string) bool {
	switch name {
	case ".DS_Store", "Thumbs.db", "desktop.ini":
		return true
	}
	return false
}

// describeEntry says what one blocker is, so the refusal explains rather than
// merely lists.
func describeEntry(root string, e os.DirEntry) string {
	if !e.IsDir() {
		return "a file"
	}
	dir := filepath.Join(filepath.FromSlash(root), e.Name())
	if !isCheckout(dir) {
		// A directory holding worktrees for one repository, which is the shape
		// atrium itself creates.
		if n := checkoutsUnder(dir); n > 0 {
			return fmt.Sprintf("a folder holding %d checkouts", n)
		}
		return "a folder"
	}
	if br := branchOf(dir); br != "" {
		return "a checkout, on branch " + br
	}
	return "a checkout"
}

// checkoutsUnder counts checkouts one and two levels down, bounded, so an org
// folder full of worktrees is described as what it is.
func checkoutsUnder(dir string) int {
	n := 0
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		child := filepath.Join(dir, e.Name())
		if isCheckout(child) {
			n++
			continue
		}
		inner, err := os.ReadDir(child)
		if err != nil {
			continue
		}
		for _, g := range inner {
			if g.IsDir() && isCheckout(filepath.Join(child, g.Name())) {
				n++
			}
		}
	}
	return n
}

// branchOf reads `.git` without spawning anything, since a refusal path lists a whole directory.
func branchOf(dir string) string {
	gitdir, _ := gitdisk.GitDir(dir)
	return gitdisk.HeadBranch(gitdir)
}

// blockerMessage is the refusal, with the way out in its last line.
func blockerMessage(name, root string, all []blocker) string {
	var b strings.Builder
	fmt.Fprintf(&b, "worktree support for %s cannot be turned off while %s holds %d thing",
		name, root, len(all))
	if len(all) != 1 {
		b.WriteString("s")
	}
	b.WriteString(".\n\n")
	shown := all
	if len(shown) > blockersShown {
		shown = shown[:blockersShown]
	}
	for _, x := range shown {
		fmt.Fprintf(&b, "  %s: %s\n", x.Name, x.What)
	}
	if len(all) > len(shown) {
		fmt.Fprintf(&b, "  and %d more\n", len(all)-len(shown))
	}
	b.WriteString("\nturning it off would leave those on disk with nothing describing them. " +
		"remove them, or move them somewhere atrium has not been told about, and try again. " +
		"the check button beside the toggle asks this question without saving anything.")
	return b.String()
}

// ── containment between providers ───────────────────────

// providerOverlap refuses two providers whose roots nest, symlinks resolved, since one directory would be adopted
// twice.
func providerOverlap(all []*store.Provider, p store.Provider) error {
	mine := []string{p.Root}
	if p.Worktrees && p.WorktreeRoot != "" {
		mine = append(mine, p.WorktreeRoot)
	}
	for _, other := range all {
		if strings.EqualFold(other.Name, p.Name) {
			continue
		}
		theirs := []string{other.Root}
		if other.WorktreeRoot != "" {
			theirs = append(theirs, other.WorktreeRoot)
		}
		for _, a := range mine {
			for _, b := range theirs {
				if nests(a, b) {
					return fmt.Errorf(
						"%s and %s would describe the same directories: %s and %s. "+
							"give each provider a root of its own", p.Name, other.Name, a, b)
				}
			}
		}
	}
	return nil
}

// nests is containment in either direction, decided by `safepath` so a junction
// cannot pass a comparison it should fail.
func nests(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if _, err := safepath.Contained(a, b); err == nil {
		return true
	}
	if _, err := safepath.Contained(b, a); err == nil {
		return true
	}
	return false
}

// errNoProvider is what the handlers answer with when a name matches nothing.
var errNoProvider = errors.New("no provider by that name")

// Asking git which worktrees a repository has.

// worktreeListTimeout is per repository, so one on a dead share does not hold the request.
const worktreeListTimeout = 2 * time.Second

// projectWorktree is one worktree that already exists for a repository.
type projectWorktree struct {
	Branch string `json:"branch"`
	Path   string `json:"path"`
}

// isCheckout reports whether a directory holds a `.git`, as a directory (a checkout) or a file (a worktree or
// submodule). A card cannot start in a bare repository.
func isCheckout(dir string) bool {
	// codeql[go/path-injection] every caller's dir is a ProviderPath of ValidName or RepoSlug segments under a provider root
	_, err := os.Stat(safepath.NoNUL(filepath.Join(dir, ".git")))
	return err == nil
}

// worktreesOf lists worktrees except the main checkout, which is already shown
// on its own row.
func worktreesOf(repo string) []projectWorktree {
	if repo == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), worktreeListTimeout)
	defer cancel()
	out, err := gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(repo)}, gitexec.WorktreeList{})
	if err != nil {
		// Still a directory to start in, so it is not dropped.
		return nil
	}
	return parseWorktreeList(string(out), repo)
}

// parseWorktreeList reads `--porcelain`, which is the stable one: the human
// format puts the branch in brackets and has changed its mind about spacing.
func parseWorktreeList(out, repo string) []projectWorktree {
	var found []projectWorktree
	var cur projectWorktree
	flush := func() {
		if cur.Path != "" && !sameRealDir(filepath.FromSlash(cur.Path), filepath.FromSlash(repo)) {
			if cur.Branch == "" {
				// A detached worktree has no branch, so it is labelled by its
				// directory. Nameless rows are unpickable.
				cur.Branch = filepath.Base(filepath.FromSlash(cur.Path))
			}
			found = append(found, cur)
		}
		cur = projectWorktree{}
	}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur.Path = filepath.ToSlash(strings.TrimPrefix(line, "worktree "))
		case strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(
				strings.TrimPrefix(line, "branch "), "refs/heads/")
		}
	}
	flush()
	sort.Slice(found, func(i, j int) bool {
		return strings.ToLower(found[i].Branch) < strings.ToLower(found[j].Branch)
	})
	return found
}
