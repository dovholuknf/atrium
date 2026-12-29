package api

import (
	"context"
	"log"
	"time"
)

// Each step of an open is broadcast as an `open-progress` event with the id the board sent, and logged with its
// seconds.

// openProgressEvent is the event kind a step is broadcast as.
const openProgressEvent = "open-progress"

type progressKey struct{}

// opSteps says the steps of one open, and times them.
type opSteps struct {
	id    string
	label string
	say   func(step string)
	last  time.Time
	name  string
}

func (s *Server) newOpSteps(id, label string) *opSteps {
	o := &opSteps{id: id, label: label, last: time.Now()}
	if id != "" {
		o.say = func(step string) { s.Broadcast(openProgressEvent, map[string]any{"id": id, "step": step}) }
	}
	return o
}

// begin ends the step that was running, logging its seconds, and says the next one.
func (o *opSteps) begin(name, line string) {
	if o == nil {
		return
	}
	o.end()
	o.name, o.last = name, time.Now()
	if o.say != nil && line != "" {
		o.say(line)
	}
}

// note says a line without starting a step.
func (o *opSteps) note(line string) {
	if o != nil && o.say != nil && line != "" {
		o.say(line)
	}
}

// end logs the running step's seconds.
func (o *opSteps) end() {
	if o == nil || o.name == "" {
		return
	}
	log.Printf("[atrium open] %s: %s took %.2fs", logLine(o.label), o.name, time.Since(o.last).Seconds())
	o.name = ""
}

func withOpSteps(ctx context.Context, o *opSteps) context.Context {
	return context.WithValue(ctx, progressKey{}, o)
}

// stepsOf is the steps recorder a context carries, or nil, which every method takes.
func stepsOf(ctx context.Context) *opSteps {
	o, _ := ctx.Value(progressKey{}).(*opSteps)
	return o
}
