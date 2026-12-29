package daemon

import (
	"net/http"

	"github.com/dovholuknf/atrium/internal/daemon/hublink"
)

// handleInterrupt is the phone's interrupt button: one Esc into the card's terminal, the key the desktop board's
// Esc sends, which stops the turn in flight. It is refused while a new-context cycle owns the terminal, as typing
// is, and when the card is not mid-turn, where an Esc would only clear the operator's line.
func (d *Daemon) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("id")
	run := d.sup.get(taskID)
	if run == nil {
		hublink.WriteJSONCode(w, http.StatusNotFound, hublink.ErrBody("no supervised terminal on this card"))
		return
	}
	switch {
	case d.HoldingMessages(taskID):
		hublink.WriteJSONCode(w, http.StatusConflict, hublink.ErrBody("a new-context cycle owns that terminal"))
		return
	case !d.act.midTurn(taskID):
		hublink.WriteJSONCode(w, http.StatusConflict, hublink.ErrBody("the card is not mid-turn"))
		return
	}
	run.noteOperatorTyped([]byte{0x1b})
	if err := run.writeOperatorInput([]byte{0x1b}); err != nil {
		hublink.WriteJSONCode(w, http.StatusInternalServerError, hublink.ErrBody(err.Error()))
		return
	}
	hublink.WriteJSONCode(w, http.StatusOK, map[string]any{"interrupted": true})
}
