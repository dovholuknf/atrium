package store

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/gitdisk"
	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// Which repository a directory belongs to, and which branch is checked out, so a card can be named after them and not
// after its directory.
//
// Read from the files and not from `git rev-parse`, because every hook of every session registers and a subprocess
// there is too slow. A parse failure falls back to the directory name.

// GitInfo is what a directory says about itself.
type GitInfo struct {
	// Repo is the repository's own directory name, not the working
	// directory's. A subdirectory and a worktree both resolve to it.
	Repo string
	// Branch is the checked-out branch. Empty on a detached head, which is a
	// real state and not an error: the card falls back to naming the repo.
	Branch string
	// Sub is where inside the repository the session is working, relative to the repository root, with forward slashes.
	// Empty at the root. It is part of the name, so two sessions in one repository look different.
	Sub string
	// Linked marks a worktree and not the repository's own checkout. It changes the name. See TitleFor.
	Linked bool
	// Origin is the URL of the remote the checkout came from: `origin`, else `hub` (a card home cloned from the
	// hub has only that), else the first remote. Empty with no remote.
	Origin string
}

// gitWalkLimit bounds how far up the tree to look for a repository, for a directory that is in none.
const gitWalkLimit = 24

// ReadGitInfo answers what repository and branch a directory belongs to.
//
// A zero value means "not in a repository, or could not tell", and every
// caller treats that the same way: keep whatever it had.
func ReadGitInfo(dir string) GitInfo {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return GitInfo{}
	}
	dir = filepath.FromSlash(dir)
	start := dir

	for i := 0; i < gitWalkLimit; i++ {
		dotgit := filepath.Join(dir, ".git")
		fi, err := os.Lstat(noNUL(dotgit))
		if err == nil {
			var out GitInfo
			if fi.IsDir() {
				// An ordinary checkout. The repository is this directory.
				out = GitInfo{Repo: filepath.Base(dir), Branch: gitdisk.HeadBranch(dotgit), Origin: remoteURL(dotgit)}
			} else {
				// A linked worktree. `.git` is a file naming the real git
				// directory, which lives inside the main repository, so the
				// repository's name is recoverable from that path and the
				// branch is in the HEAD beside it.
				out = worktreeInfo(dotgit)
			}
			out.Sub = relativeTo(dir, start)
			return out
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return GitInfo{}
}

// relativeTo returns where `start` sits below `root`, with forward slashes.
// Empty when they are the same place or when the answer would climb out.
func relativeTo(root, start string) string {
	rel, err := filepath.Rel(root, start)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	return filepath.ToSlash(rel)
}

// worktreeInfo reads a `.git` file, which is how a linked worktree points at its real git directory:
// `gitdir: /path/to/repo/.git/worktrees/<name>`. The repository's name is the directory holding that `.git`, because
// the worktree directory is named for the branch.
func worktreeInfo(dotgitFile string) GitInfo {
	gitdir, linked := gitdisk.GitDir(filepath.Dir(dotgitFile))
	if !linked || gitdir == "" {
		return GitInfo{}
	}

	out := GitInfo{Branch: gitdisk.HeadBranch(gitdir), Linked: true, Origin: remoteURL(gitdisk.CommonDir(gitdir))}

	// .../<repo>/.git/worktrees/<name> -> <repo>. Walked by name rather than
	// by counting segments, since a git directory can be somewhere else
	// entirely and then there is no repository name to find here.
	dir := gitdir
	for i := 0; i < gitWalkLimit; i++ {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		if filepath.Base(dir) == ".git" {
			out.Repo = filepath.Base(parent)
			return out
		}
		dir = parent
	}
	return out
}

// remoteURL reads the remote a checkout came from out of a git directory's config: `origin`, else `hub`, else the
// first remote with a url.
func remoteURL(gitdir string) string {
	file, err := safepath.LocalDir(filepath.Join(gitdir, "config"))
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	urls := map[string]string{}
	first, remote := "", ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			remote = ""
			head := strings.TrimSpace(strings.Trim(line, "[]"))
			if kind, name, ok := strings.Cut(head, " "); ok && strings.EqualFold(kind, "remote") {
				remote = strings.Trim(strings.TrimSpace(name), `"`)
			}
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if remote == "" || !ok || !strings.EqualFold(strings.TrimSpace(key), "url") {
			continue
		}
		if _, seen := urls[remote]; seen {
			continue
		}
		urls[remote] = strings.Trim(strings.TrimSpace(val), `"`)
		if first == "" {
			first = remote
		}
	}
	for _, name := range []string{"origin", "hub", first} {
		if u := urls[name]; u != "" {
			return u
		}
	}
	return ""
}

// TitleFor names a card so it says which project and which piece of work:
//
//   - A linked worktree is `ziti-sdk-csharp/bump-vcpkg-dep`.
//   - A repository's own checkout is `main:atrium`.
//
// A directory outside any repository has only its own name.
func TitleFor(g GitInfo, worktree, fallback string) string {
	// Where in the repository, when it is not the root. Two sessions in one
	// repository are two pieces of work, and naming both after the repository
	// made them the same row twice with no way to tell which was which.
	sub := ""
	if g.Sub != "" {
		sub = "/" + g.Sub
	}
	switch {
	case g.Linked && g.Branch != "" && g.Repo != "":
		return g.Repo + "/" + g.Branch + sub
	case g.Linked && g.Branch != "":
		return g.Branch + sub
	case g.Repo != "" && g.Branch != "":
		return g.Branch + ":" + g.Repo + sub
	case g.Repo != "":
		return g.Repo + sub
	case fallback != "":
		return fallback
	case worktree != "":
		return filepath.Base(filepath.FromSlash(worktree))
	}
	return "untitled"
}
