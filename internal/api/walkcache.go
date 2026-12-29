package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitdisk"
	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

// maxWalkCached bounds the answers kept, each up to maxWalkDiffBytes.
const maxWalkCached = 32

// walkRacy is how recent a change keeps the walk from being cached.
const walkRacy = 3 * time.Second

// walkMaxAge bounds how long a cheap-key hit is trusted without a git status, so an edit to an untracked or unstaged
// file that leaves the index alone shows within this window.
const walkMaxAge = 30 * time.Second

type walkCached struct {
	key, cheap string
	at         time.Time
	out        walkDiffOut
}

type walkRepoDirs struct{ top, gitDir, common string }

var walkCache = struct {
	sync.Mutex
	answers map[string]walkCached
	dirs    map[string]walkRepoDirs
}{answers: map[string]walkCached{}, dirs: map[string]walkRepoDirs{}}

// walkModeDiff is walkModeAnswer, kept while a stat of the index, HEAD and the refs says nothing changed, so a board
// resyncing every few seconds spawns no git on an unchanged tree. Once an entry is older than walkMaxAge, or the cheap
// key moves, one git status settles whether the answer still holds.
func (s *Server) walkModeDiff(ctx context.Context, dir, mode string) (walkDiffOut, int, error) {
	slot := dir + "\x00" + mode
	cheap, cok := walkTreeKey(ctx, dir, true)
	walkCache.Lock()
	c, hit := walkCache.answers[slot]
	walkCache.Unlock()
	if cok && hit && c.cheap == cheap && s.walkNow().Sub(c.at) < walkMaxAge {
		return c.out, http.StatusOK, nil
	}
	key, ok := walkTreeKey(ctx, dir, false)
	if ok && hit && c.key == key {
		walkCache.Lock()
		walkCache.answers[slot] = walkCached{key: key, cheap: cheap, at: s.walkNow(), out: c.out}
		walkCache.Unlock()
		return c.out, http.StatusOK, nil
	}
	out, status, err := walkModeAnswer(ctx, dir, mode)
	if ok && cok && err == nil && status == http.StatusOK {
		walkCache.Lock()
		if len(walkCache.answers) >= maxWalkCached {
			clear(walkCache.answers)
		}
		walkCache.answers[slot] = walkCached{key: key, cheap: cheap, at: s.walkNow(), out: out}
		walkCache.Unlock()
	}
	return out, status, err
}

// walkTreeKey is what the walk's answer for dir depends on, false when it cannot be read or a changed file or packed ref
// is younger than walkRacy, which a coarse mtime could hide a second same-size change behind. The cheap key leaves out
// git status and the files it names.
func walkTreeKey(ctx context.Context, dir string, cheap bool) (string, bool) {
	d, ok := walkDirsOf(ctx, dir)
	if !ok {
		return "", false
	}
	var st []byte
	if !cheap {
		var err error
		st, err = gitexec.Run(ctx, gitexec.Opts{Dir: filepath.FromSlash(dir), Env: []string{"GIT_TERMINAL_PROMPT=0",
			"GIT_OPTIONAL_LOCKS=0"}}, gitexec.Status{Z: true, Untracked: "all"})
		if err != nil {
			return "", false
		}
	}
	var b strings.Builder
	b.Write(st)
	racy := false
	stamp := func(p string, gate bool) {
		b.WriteString("\x00" + p + "\x01")
		if fi, err := os.Stat(p); err == nil {
			b.WriteString(strconv.FormatInt(fi.Size(), 10) + "/" + strconv.FormatInt(fi.ModTime().UnixNano(), 10))
			racy = racy || gate && time.Since(fi.ModTime()) < walkRacy
		}
	}
	read := func(p string) string {
		raw, _ := os.ReadFile(p)
		b.WriteString("\x00" + p + "\x01")
		b.Write(raw)
		return strings.TrimSpace(string(raw))
	}
	recs := strings.Split(string(st), "\x00")
	for i := 0; i < len(recs); i++ {
		r := recs[i]
		if len(r) < 4 {
			continue
		}
		stamp(filepath.Join(d.top, filepath.FromSlash(r[3:])), true)
		if strings.ContainsAny(r[:2], "RC") {
			i++
		}
	}
	read(filepath.Join(filepath.FromSlash(dir), filepath.FromSlash(prBriefFile)))
	stamp(filepath.Join(d.gitDir, "index"), false)
	if ref := gitdisk.RefOf(read(filepath.Join(d.gitDir, "HEAD"))); ref != "" {
		read(filepath.Join(d.common, filepath.FromSlash(ref)))
	}
	stamp(filepath.Join(d.common, "packed-refs"), true)
	stamp(filepath.Join(d.common, "reftable", "tables.list"), true)
	for _, n := range append(append([]string{}, walkClaudeMains...), walkBases...) {
		for _, p := range []string{n, "tags/" + n, "heads/" + n, "remotes/" + n, "remotes/" + n + "/HEAD"} {
			read(filepath.Join(d.common, "refs", filepath.FromSlash(p)))
		}
	}
	return b.String(), !racy
}

// walkDirsOf is dir's worktree top, git directory and common directory, asked of git once per dir.
func walkDirsOf(ctx context.Context, dir string) (walkRepoDirs, bool) {
	walkCache.Lock()
	d, ok := walkCache.dirs[dir]
	walkCache.Unlock()
	if ok {
		return d, true
	}
	top, err := gitIn(ctx, dir, gitexec.RevParseShowToplevel{})
	if err != nil {
		return d, false
	}
	gd, err := gitIn(ctx, dir, gitexec.RevParseGitDirs{Absolute: true, GitDir: true, Common: true})
	lines := strings.Split(strings.TrimSpace(gd), "\n")
	if err != nil || len(lines) != 2 {
		return d, false
	}
	d = walkRepoDirs{top: filepath.FromSlash(strings.TrimSpace(top)), gitDir: filepath.FromSlash(strings.TrimSpace(lines[0])),
		common: filepath.FromSlash(strings.TrimSpace(lines[1]))}
	walkCache.Lock()
	if len(walkCache.dirs) >= maxWalkCached*8 {
		clear(walkCache.dirs)
	}
	walkCache.dirs[dir] = d
	walkCache.Unlock()
	return d, true
}
