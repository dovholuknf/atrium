package gitsync

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

// PackEvery is how often the hub lets git pack each repository of its store.
const PackEvery = 24 * time.Hour

// PackAll runs `git gc --auto` in each repository of the store, one at a time, under the repository's own lock so it
// never runs beside a push or a merge. A repository whose lock stays held is left for the next pass, and a failure
// is logged and the pass goes on.
func (h *Hub) PackAll(ctx context.Context) {
	entries, err := h.Store().List()
	if err != nil {
		log.Printf("[hub] pack: %v", err)
		return
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		h.pack(ctx, e.Ref.Name())
	}
}

// pack never prunes: every merge candidate (`merge-tree --write-tree`) writes trees nothing references, millions of
// them, and a prune walks every one of them under the store lock, so gc runs with --no-prune and pruneExpire=never.
func (h *Hub) pack(ctx context.Context, name string) {
	dir, err := h.Store().Path(name)
	if err != nil {
		return
	}
	l := h.lock("store:" + strings.ToLower(name))
	if !h.lockWithin(ctx, l) {
		return
	}
	defer h.holding(l, "the pack pass")()
	if ml := h.Store().mirrorLock(dir); ml != nil {
		if !h.lockWithin(ctx, ml) {
			return
		}
		defer h.holding(ml, "the pack pass")()
	}
	start := time.Now()
	before := packStamp(dir)
	if _, err := h.Store().gitc(ctx, dir, []string{"pack.threads=1", "gc.pruneExpire=never", "gc.logExpiry=1.day.ago"}, gitexec.GcAuto{}); err != nil {
		log.Printf("[hub] pack: %s: %v", name, err)
		return
	}
	if packStamp(dir) != before {
		log.Printf("[hub] pack: %s packed in %s", name, time.Since(start).Round(time.Second))
	}
}

// packStamp changes when git wrote or removed a pack, which is how the pass knows a gc did work. Counting loose
// objects would walk millions of files.
func packStamp(dir string) time.Time {
	fi, err := os.Stat(filepath.Join(dir, "objects", "pack"))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
