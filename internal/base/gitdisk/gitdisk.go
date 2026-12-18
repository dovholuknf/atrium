// Package gitdisk reads a checkout's git directory, common directory and HEAD from the files, with no git process.
// Every path it opens goes through safepath.LocalDir, so a relative, `..` or NUL path is never read.
package gitdisk

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// GitDir is checkout's git directory: its `.git` folder, or the folder a `.git` file names after `gitdir:`. linked
// is true for the file form. "" when checkout has no `.git` or its file does not name one.
func GitDir(checkout string) (dir string, linked bool) {
	dotgit, err := safepath.LocalDir(filepath.Join(checkout, ".git"))
	if err != nil {
		return "", false
	}
	fi, err := os.Stat(dotgit)
	if err != nil {
		return "", false
	}
	if fi.IsDir() {
		return dotgit, false
	}
	raw, err := os.ReadFile(dotgit)
	if err != nil {
		return "", false
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
	if !ok {
		return "", false
	}
	return resolve(filepath.Dir(dotgit), rest), true
}

// CommonDir is the directory gitdir's worktrees share, named by its `commondir` file. gitdir itself when it has none.
func CommonDir(gitdir string) string {
	file, err := safepath.LocalDir(filepath.Join(gitdir, "commondir"))
	if err != nil {
		return gitdir
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return gitdir
	}
	if common := resolve(gitdir, string(raw)); common != "" {
		return common
	}
	return gitdir
}

// HeadRef is the ref gitdir's HEAD points at, such as `refs/heads/main`. "" on a detached HEAD. ok is false when
// HEAD cannot be read.
func HeadRef(gitdir string) (ref string, ok bool) {
	file, err := safepath.LocalDir(filepath.Join(gitdir, "HEAD"))
	if err != nil {
		return "", false
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", false
	}
	return RefOf(string(raw)), true
}

// HeadBranch is the branch gitdir's HEAD is on. "" on a detached or unreadable HEAD.
func HeadBranch(gitdir string) string {
	ref, _ := HeadRef(gitdir)
	return strings.TrimPrefix(ref, "refs/heads/")
}

// RefOf is the ref a HEAD file's text points at, "" when it holds a commit.
func RefOf(head string) string {
	ref, ok := strings.CutPrefix(strings.TrimSpace(head), "ref:")
	if !ok {
		return ""
	}
	return strings.TrimSpace(ref)
}

// resolve is the path a git pointer file names, taken against base when relative. "" when it names nothing or is
// not a local path.
func resolve(base, named string) string {
	p := filepath.FromSlash(strings.TrimSpace(named))
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	p, err := safepath.LocalDir(p)
	if err != nil {
		return ""
	}
	return p
}
