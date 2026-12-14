package daemon

import (
	"log"
	"strings"

	"github.com/dovholuknf/atrium/internal/api"
)

// sayThroughDraftOn is the experimental switch that lets a held say through an unsent line by the manual let-through's
// path, so the draft is copied, cleared, the say typed and the draft typed back.
func (d *Daemon) sayThroughDraftOn() bool {
	v, err := d.st.Setting(api.SettingSayThroughDraft)
	return err == nil && strings.TrimSpace(v) == "on"
}

// sayThroughDraft is one try of it for a card whose say waits on the line alone. It reports whether the messages went
// in. Anything letThrough refuses (a line atrium cannot read exactly, a key in the last half second) leaves the say held.
func (pi *pendingInjector) sayThroughDraft(taskID string) bool {
	d := pi.d
	run := d.sup.get(taskID)
	if run == nil || !d.sayThroughDraftOn() || d.act.midTurn(taskID) {
		return false
	}
	pi.mu.Lock()
	var first *pendingMsg
	var ids []string
	if ht := pi.by[taskID]; ht != nil && len(ht.entries) > 0 {
		first = &ht.entries[0]
		for _, e := range ht.entries {
			ids = append(ids, e.msgID)
		}
	}
	pi.mu.Unlock()
	if first == nil || pi.heldFor(taskID, *first) != HeldForLine {
		return false
	}
	run.typeMu.Lock()
	line := ""
	if run.line.exactLocked() {
		line = string(run.line.text)
	}
	run.typeMu.Unlock()
	if line == "" {
		return false
	}
	n, err := d.letThrough(taskID, line)
	if err != nil {
		log.Printf("[atrium] %s: a say was not let through the typed line: %v", taskID, err)
	}
	if n == 0 {
		return false
	}
	gone := map[string]bool{}
	for _, id := range ids[:n] {
		gone[id] = true
	}
	pi.mu.Lock()
	if ht := pi.by[taskID]; ht != nil {
		kept := ht.entries[:0]
		for _, e := range ht.entries {
			if !gone[e.msgID] {
				kept = append(kept, e)
			}
		}
		ht.entries = kept
	}
	pi.mu.Unlock()
	return true
}
