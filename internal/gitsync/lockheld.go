package gitsync

import (
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
	"time"
)

// lockHolder is the job holding one of the Hub's locks, and since when, so a refused push can say who kept it.
type lockHolder struct {
	key, job string
	since    time.Time
}

// holding records job as l's holder, which the caller has just locked, and answers the unlock that clears it.
func (h *Hub) holding(l *sync.Mutex, job string) func() {
	h.mu.Lock()
	if h.holders == nil {
		h.holders = map[*sync.Mutex]lockHolder{}
	}
	key := ""
	for k, m := range h.locks {
		if m == l {
			key = k
			break
		}
	}
	h.holders[l] = lockHolder{key: key, job: job, since: time.Now()}
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.holders, l)
		h.mu.Unlock()
		l.Unlock()
	}
}

// heldBy says which job holds l and for how long, or that nothing recorded it.
func (h *Hub) heldBy(l *sync.Mutex) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	hd, ok := h.holders[l]
	if !ok {
		return "a job that did not name itself"
	}
	return fmt.Sprintf("%s (%s) for %s", hd.job, hd.key, time.Since(hd.since).Round(time.Millisecond))
}

func (h *Hub) logBusy(l *sync.Mutex, waited time.Duration) {
	log.Printf("[hub] git: gave up on a repository lock after %s, held by %s", waited.Round(time.Millisecond), h.heldBy(l))
}

// callerJob names the function `skip` frames up, for a lock taken on behalf of several jobs.
func callerJob(skip int) string {
	pc, _, _, ok := runtime.Caller(skip + 1)
	if !ok {
		return "unknown"
	}
	name := runtime.FuncForPC(pc).Name()
	return name[strings.LastIndex(name, ".")+1:]
}
