package gitsync

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

// EVERY ITEM'S CHANGELOG ENTRY, READ ONCE PER REF TIP. A lifecycle pass reads landing for each open item, against claude/main
// and against origin's main, and a `git log -- changelog/*/*-<id>.md` per item and ref kept twenty git children alive on
// the live hub. One `git log` per tip lists every added entry and the files of every commit that touched one, and it is
// kept until the tip moves. The rest of a read (patch ids, ancestry, paths) is a fact about shas, kept once asked, and a
// reader that asks while git runs waits for that git. Whether a tip moved is read off the ref store's own files, so a pass
// where nothing moved spawns no git at all.

// landIndex is what one tip's history says of every item's changelog entry.
type landIndex struct {
	done chan struct{}
	err  error
	// added is the first commit that added the item's entry, by item id.
	added map[string]string
	// paths are the files of the non-merge commits that touched the item's entry, newest first, each once.
	paths map[string][]string
}

type landIndexCache struct {
	mu sync.Mutex
	// idx is keyed by dir and tip sha.
	idx map[string]*landIndex
	// tips is the last resolved tip of a ref, keyed by dir and ref, kept while its stamp is unchanged.
	tips map[string]refTip
	// known is a commit the repository holds, keyed by dir and sha. memo is the answers of git about shas. See memo.
	known map[string]bool
	memo  map[string]*memoEntry
	// held is holdsAll's answer, keyed by dir and tip sha, and moves what a move of into changed. See heldmemo.go.
	held      map[string]heldAnswer
	heldDirty bool
	heldOnce  sync.Once
	saveMu    sync.Mutex
	moves     map[string]heldMove
	// clean is cleanMerge's answer, keyed by dir and the merge's sha.
	clean map[string]bool
}

type refTip struct{ stamp, sha string }

// landIndexMax bounds how many tips' indexes are kept. A pass reads at most claude/main, main and the forge's main.
const landIndexMax = 8

// changelogIndexCap bounds the one log's output: every changelog commit with every file it touched.
const changelogIndexCap = 64 << 20

// refStamp changes whenever ref may have moved: the reftable stack's table list, the loose ref, packed-refs' size and
// time. A ref that is in none of them is stamped absent, since it can only appear in one of them.
func refStamp(dir, ref string) string {
	var b strings.Builder
	if l, err := os.ReadFile(filepath.Join(dir, "reftable", "tables.list")); err == nil {
		b.WriteString("rt:")
		b.Write(l)
	}
	if l, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(ref))); err == nil {
		b.WriteString("|loose:")
		b.Write(l)
	} else {
		b.WriteString("|loose:-")
	}
	if fi, err := os.Stat(filepath.Join(dir, "packed-refs")); err == nil {
		fmt.Fprintf(&b, "|packed:%d:%d", fi.Size(), fi.ModTime().UnixNano())
	}
	return b.String()
}

// resolveTip is ref's commit, "" when the repository has no such ref. A sha is its own tip. Git is asked only when the
// ref's stamp changed since the last ask.
func (s *Store) resolveTip(ctx context.Context, dir, ref string) (string, error) {
	if ValidSHA(ref) {
		return ref, nil
	}
	c := &s.landIdx
	key := dir + "\x00" + ref
	stamp := refStamp(dir, ref)
	c.mu.Lock()
	t, ok := c.tips[key]
	c.mu.Unlock()
	if ok && stamp != "" && t.stamp == stamp {
		return t.sha, nil
	}
	out, err := s.git(ctx, dir, gitexec.RevParseVerify{Rev: ref + "^{commit}", Quiet: true})
	sha := strings.TrimSpace(out)
	switch {
	case err != nil && exitCode(err) == 1:
		sha = ""
	case err != nil:
		return "", err
	}
	c.mu.Lock()
	if c.tips == nil {
		c.tips = map[string]refTip{}
	}
	c.tips[key] = refTip{stamp: stamp, sha: sha}
	c.mu.Unlock()
	return sha, nil
}

// repoStamp changes whenever any ref of the repository moves: a reftable stack's table list, or a files repository's
// HEAD, packed-refs and every loose ref. Empty when the repository cannot be read.
func repoStamp(dir string) string {
	l, err := os.ReadFile(filepath.Join(dir, "reftable", "tables.list"))
	if err == nil {
		return string(l)
	}
	return filesStamp(dir)
}

// filesStampFor is how long one walk of a files repository's refs answers, so a pass that asks for every item walks
// once. A ref that moves inside it is seen by the next pass.
const filesStampFor = time.Second

type filesPrint struct {
	at    time.Time
	print string
}

var filesStamps sync.Map

func filesStamp(dir string) string {
	if v, ok := filesStamps.Load(dir); ok && time.Since(v.(filesPrint).at) < filesStampFor {
		return v.(filesPrint).print
	}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		return ""
	}
	f := fnv.New64a()
	refFilesPrint(f, dir)
	p := fmt.Sprintf("files:%x", f.Sum64())
	filesStamps.Store(dir, filesPrint{at: time.Now(), print: p})
	return p
}

// commitKnown is commitHeld asked once per commit. A commit once known stays known, and one the mirror lacked is asked
// again only once a ref has moved, which is how the mirror gets it.
func (s *Store) commitKnown(ctx context.Context, dir, sha string) (bool, error) {
	c := &s.landIdx
	c.mu.Lock()
	had := c.known[dir+"\x00"+sha]
	c.mu.Unlock()
	if had {
		return true, nil
	}
	stamp := repoStamp(dir)
	v, err := s.memo(ctx, "known\x00"+dir+"\x00"+sha+"\x00"+stamp, stamp != "", func() (any, error) {
		return s.commitHeld(ctx, dir, sha)
	})
	if err != nil {
		return false, err
	}
	known := v.(bool)
	if known {
		c.mu.Lock()
		if c.known == nil || len(c.known) > memoMax {
			c.known = map[string]bool{}
		}
		c.known[dir+"\x00"+sha] = true
		c.mu.Unlock()
	}
	return known, nil
}

// memoEntry is one answer of git about commits named by sha, which never changes. A failure is kept until `until`.
type memoEntry struct {
	done  chan struct{}
	v     any
	err   error
	until time.Time
}

// memoMax bounds the answers kept. A pass asks a handful per open item.
const memoMax = 4096

// memoFailFor is how long a failure is kept under its key. A read that hit its cap or its bound fails the same way at
// the same tips, and asking again every pass is what kept git spawning on an idle hub.
const memoFailFor = 10 * time.Minute

// memo answers fn once per key, and readers that ask while it runs wait for the one git rather than start their own. A
// failure is kept for memoFailFor, unless the caller gave up. keep false runs fn without keeping the answer, still
// shared with whoever asked meanwhile. When full, a quarter of the finished answers is dropped, not all of them.
func (s *Store) memo(ctx context.Context, key string, keep bool, fn func() (any, error)) (any, error) {
	c := &s.landIdx
	c.mu.Lock()
	e, ok := c.memo[key]
	if ok && closed(e.done) && e.err != nil && time.Now().After(e.until) {
		ok = false
	}
	if !ok {
		if c.memo == nil {
			c.memo = map[string]*memoEntry{}
		}
		for k, v := range c.memo {
			if len(c.memo) < memoMax*3/4 {
				break
			}
			if closed(v.done) {
				delete(c.memo, k)
			}
		}
		e = &memoEntry{done: make(chan struct{})}
		c.memo[key] = e
	}
	c.mu.Unlock()
	if ok {
		select {
		case <-e.done:
			return e.v, e.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	e.v, e.err = fn()
	e.until = time.Now().Add(memoFailFor)
	close(e.done)
	if !keep || (e.err != nil && errors.Is(ctx.Err(), context.Canceled)) {
		c.mu.Lock()
		if c.memo[key] == e {
			delete(c.memo, key)
		}
		c.mu.Unlock()
	}
	return e.v, e.err
}

// forget drops key's answer, for one read too short to stand for later readers.
func (s *Store) forget(key string) {
	c := &s.landIdx
	c.mu.Lock()
	if e, ok := c.memo[key]; ok && closed(e.done) {
		delete(c.memo, key)
	}
	c.mu.Unlock()
}

func closed(done chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// landIndexAt is the index of ref's tip, nil when the repository has no such ref. Readers of one tip share one log.
func (s *Store) landIndexAt(ctx context.Context, dir, ref string) (*landIndex, error) {
	tip, err := s.resolveTip(ctx, dir, ref)
	if err != nil || tip == "" {
		return nil, err
	}
	c := &s.landIdx
	key := dir + "\x00" + tip
	c.mu.Lock()
	x, ok := c.idx[key]
	if !ok {
		if c.idx == nil || len(c.idx) >= landIndexMax {
			kept := map[string]*landIndex{}
			for k, v := range c.idx {
				if !closed(v.done) {
					kept[k] = v
				}
			}
			c.idx = kept
		}
		x = &landIndex{done: make(chan struct{})}
		c.idx[key] = x
	}
	c.mu.Unlock()
	if ok {
		select {
		case <-x.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if x.err != nil {
			return nil, x.err
		}
		return x, nil
	}
	x.added, x.paths, x.err = s.readLandIndex(ctx, dir, tip)
	close(x.done)
	if x.err != nil {
		c.mu.Lock()
		if c.idx[key] == x {
			delete(c.idx, key)
		}
		c.mu.Unlock()
		return nil, x.err
	}
	return x, nil
}

// readLandIndex is the one log of a tip: every non-merge commit that touched a changelog entry, newest first, with every
// file it touched and how.
func (s *Store) readLandIndex(ctx context.Context, dir, tip string) (map[string]string, map[string][]string, error) {
	out, err := s.h.runner().GitCapped(ctx, dir, s.env(), changelogIndexCap, gitexec.Log{NoMerges: true,
		NoRenames: true, FullDiff: true, NameStatus: true, Format: "commit %H", Revs: []string{tip},
		Paths: []string{"changelog/"}})
	if err != nil {
		return nil, nil, err
	}
	added := map[string]string{}
	paths := map[string][]string{}
	seen := map[string]map[string]bool{}
	flush := func(files, ids []string) {
		for _, id := range ids {
			if seen[id] == nil {
				seen[id] = map[string]bool{}
			}
			for _, f := range files {
				if !seen[id][f] {
					seen[id][f] = true
					paths[id] = append(paths[id], f)
				}
			}
		}
	}
	var commit string
	var files, ids []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if c, ok := strings.CutPrefix(l, "commit "); ok {
			flush(files, ids)
			commit, files, ids = c, nil, nil
			continue
		}
		status, path, ok := strings.Cut(l, "\t")
		if !ok || commit == "" {
			continue
		}
		files = append(files, path)
		if id, ok := changelogID(path); ok {
			ids = append(ids, id)
			if status == "A" {
				added[id] = commit
			}
		}
	}
	flush(files, ids)
	return added, paths, nil
}

// changelogID is the item id of changelog/<dept>/<yyyy-mm-dd>-<id>.md.
func changelogID(path string) (string, bool) {
	parts := strings.Split(path, "/")
	if len(parts) != 3 || parts[0] != "changelog" {
		return "", false
	}
	name, ok := strings.CutSuffix(parts[2], ".md")
	if !ok || len(name) < 12 || name[10] != '-' {
		return "", false
	}
	for i, c := range name[:10] {
		if i == 4 || i == 7 {
			if c != '-' {
				return "", false
			}
		} else if c < '0' || c > '9' {
			return "", false
		}
	}
	return name[11:], true
}
