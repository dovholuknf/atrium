package roomspec

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Checkout is a git checkout a runner's folder is linked into: the repository it came from (owner/name), its branch and its
// HEAD commit.
type Checkout struct{ Repo, Branch, Commit string }

var originRepoRE = regexp.MustCompile(`([^/:\\]+/[^/:\\]+?)(?:\.git)?/?$`)

// SameRepo is whether two owner/name spellings name one repository.
func SameRepo(a, b string) bool { return a != "" && strings.EqualFold(a, b) }

// LinkedCheckout says whether the runner's folder is the pack run live from a checkout: links inside dir, and inside the real
// folders directly under it (agents, skills), point into a git checkout. It reads only. A link that is dangling or points
// out of any checkout is none of its business and is ignored, since an operator's folder holds other links. The checkout
// the most links point into, with an origin that names owner/name, is the one. No such link is not linked.
func LinkedCheckout(dir string) (Checkout, bool) {
	type root struct {
		path string
		n    int
	}
	var roots []*root
	var scan func(d string, depth int)
	scan = func(d string, depth int) {
		ents, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range ents {
			p := filepath.Join(d, e.Name())
			fi, err := os.Lstat(p)
			if err != nil {
				continue
			}
			switch {
			case IsLink(fi):
				t, err := filepath.EvalSymlinks(p)
				if err != nil {
					continue
				}
				top := gitRoot(t)
				if top == "" {
					continue
				}
				found := false
				for _, r := range roots {
					if sameFile(r.path, top) {
						r.n++
						found = true
						break
					}
				}
				if !found {
					roots = append(roots, &root{path: top, n: 1})
				}
			case fi.IsDir() && depth == 0 && (e.Name() == "agents" || e.Name() == "skills"):
				scan(p, 1)
			}
		}
	}
	scan(dir, 0)
	var best Checkout
	most := 0
	for _, r := range roots {
		repo, branch, commit := readCheckout(r.path)
		if repo != "" && commit != "" && r.n > most {
			best, most = Checkout{Repo: repo, Branch: branch, Commit: commit}, r.n
		}
	}
	return best, most > 0
}

// readCheckout reads a checkout's origin (owner/name), branch and HEAD commit from git's own files, so it starts no git: a
// checkout owned by another account is read as it is, where git would refuse it. A linked worktree is followed to its common dir.
func readCheckout(top string) (repo, branch, commit string) {
	gd := filepath.Join(top, ".git")
	if b, err := os.ReadFile(gd); err == nil { // a file: gitdir: <path>
		g := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:"))
		if !filepath.IsAbs(g) {
			g = filepath.Join(top, g)
		}
		gd = g
	}
	common := gd
	if b, err := os.ReadFile(filepath.Join(gd, "commondir")); err == nil {
		common = strings.TrimSpace(string(b))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gd, common)
		}
	}
	head, err := os.ReadFile(filepath.Join(gd, "HEAD"))
	if err != nil {
		return "", "", ""
	}
	h := strings.TrimSpace(string(head))
	if ref, ok := strings.CutPrefix(h, "ref:"); ok {
		ref = strings.TrimSpace(ref)
		branch = strings.TrimPrefix(ref, "refs/heads/")
		commit = refCommit(gd, common, ref)
	} else {
		branch, commit = "HEAD", h
	}
	cfg, err := os.ReadFile(filepath.Join(common, "config"))
	if err != nil {
		return "", "", ""
	}
	in := false
	for _, ln := range strings.Split(string(cfg), "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "[") {
			in = strings.EqualFold(strings.Join(strings.Fields(ln), " "), `[remote "origin"]`)
			continue
		}
		if k, v, ok := strings.Cut(ln, "="); ok && in && strings.EqualFold(strings.TrimSpace(k), "url") {
			if m := originRepoRE.FindStringSubmatch(strings.TrimSpace(v)); m != nil {
				repo = m[1]
			}
			break
		}
	}
	return repo, branch, commit
}

// refCommit is the commit a ref names: its loose file, else packed-refs.
func refCommit(gd, common, ref string) string {
	for _, d := range []string{gd, common} {
		if b, err := os.ReadFile(filepath.Join(d, filepath.FromSlash(ref))); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	b, err := os.ReadFile(filepath.Join(common, "packed-refs"))
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if f := strings.Fields(ln); len(f) == 2 && f[1] == ref && !strings.HasPrefix(ln, "#") {
			return f[0]
		}
	}
	return ""
}

func sameFile(a, b string) bool {
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}

// gitRoot is the folder holding .git above or at p, "" when there is none.
func gitRoot(p string) string {
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		p = filepath.Dir(p)
	}
	for {
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			return p
		}
		par := filepath.Dir(p)
		if par == p {
			return ""
		}
		p = par
	}
}
