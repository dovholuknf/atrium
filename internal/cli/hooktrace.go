package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/apilog"
	"github.com/dovholuknf/atrium/internal/base/procstart"
	"github.com/dovholuknf/atrium/internal/daemon"
)

// hookTrace is when `atrium hook` first sent a request and when the last answer came back. The hook is one process
// that makes a handful of requests, so a package value is the whole state.
type hookTimes struct {
	mu       sync.Mutex
	sent     time.Time
	answered time.Time
}

// reset forgets both times, for a test that traces more than one hook in a process.
func (h *hookTimes) reset() {
	h.mu.Lock()
	h.sent, h.answered = time.Time{}, time.Time{}
	h.mu.Unlock()
}

var hookTrace hookTimes

type tracedTransport struct{ next http.RoundTripper }

func (t tracedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	hookTrace.mu.Lock()
	if hookTrace.sent.IsZero() {
		hookTrace.sent = time.Now()
	}
	hookTrace.mu.Unlock()
	res, err := t.next.RoundTrip(r)
	hookTrace.mu.Lock()
	hookTrace.answered = time.Now()
	hookTrace.mu.Unlock()
	return res, err
}

// hookCall is one line of hook-calls.log: what one `atrium hook` process did, as the client saw it.
type hookCall struct {
	Event        string     `json:"event"`
	Card         string     `json:"card,omitempty"`
	PID          int        `json:"pid"`
	ProcessStart *time.Time `json:"process_start,omitempty"`
	Entered      time.Time  `json:"entered"`
	Sent         *time.Time `json:"sent,omitempty"`
	Answered     *time.Time `json:"answered,omitempty"`
	Exited       time.Time  `json:"exited"`
	StartupMs    *float64   `json:"startup_ms,omitempty"`
	AnswerMs     *float64   `json:"answer_ms,omitempty"`
}

// traceHook starts timing one hook and returns what writes its line. Nothing in it may fail the hook.
func traceHook(event string) func() {
	entered := time.Now()
	return func() {
		defer func() { _ = recover() }()
		c := hookCall{Event: event, Card: os.Getenv("ATRIUM_TASK_ID"), PID: os.Getpid(), Entered: entered, Exited: time.Now()}
		if at, err := procstart.Of(c.PID); err == nil {
			c.ProcessStart = &at
			ms := msBetween(at, entered)
			c.StartupMs = &ms
		}
		hookTrace.mu.Lock()
		sent, answered := hookTrace.sent, hookTrace.answered
		hookTrace.mu.Unlock()
		if !sent.IsZero() {
			c.Sent = &sent
			if !answered.IsZero() {
				c.Answered = &answered
				ms := msBetween(sent, answered)
				c.AnswerMs = &ms
			}
		}
		apilog.Append(filepath.Join(daemon.StateDir(), "hook-calls.log"), 0, c)
	}
}

func msBetween(a, b time.Time) float64 { return float64(b.Sub(a).Microseconds()) / 1000 }
