package daemon

import (
	"strings"
	"time"
	"unicode"

	"github.com/dovholuknf/atrium/internal/store"
)

const (
	hookShowMax   = 300
	hookShowTries = 20
)

// hookShowLine is what the human typed, as Claude Code draws a user line.
func hookShowLine(m *store.Message) string {
	var b strings.Builder
	for _, c := range strings.Join(strings.Fields(m.Text), " ") {
		if !unicode.IsControl(c) {
			b.WriteRune(c)
		}
	}
	text := []rune(b.String())
	if len(text) > hookShowMax {
		text = append(text[:hookShowMax], '…')
	}
	return "> " + string(text)
}

// showLine draws a line into the output stream only, never the pty input, so the agent's prompt is untouched. It
// waits for an escape-sequence ground point so it cannot split a sequence the agent is drawing.
func (r *runner) showLine(line string, tries int) {
	if r.buf == nil {
		return
	}
	r.mu.Lock()
	if r.esc.Ground() {
		r.outputLocked([]byte("\r\n\x1b[48;5;237m" + line + "\x1b[0m\r\n"))
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	if tries > 0 {
		time.AfterFunc(50*time.Millisecond, func() { r.showLine(line, tries-1) })
	}
}

// showHookMessages puts what the human sent that a hook just handed over on the card's terminal.
func (d *Daemon) showHookMessages(taskID string, msgs []*store.Message) {
	if d.sup == nil {
		return
	}
	r := d.sup.get(taskID)
	if r == nil {
		return
	}
	for _, m := range msgs {
		if !m.FromHuman() {
			continue
		}
		r.showLine(hookShowLine(m), hookShowTries)
	}
}
