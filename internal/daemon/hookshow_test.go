package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

func TestHookShowLineLooksTyped(t *testing.T) {
	t.Parallel()
	if got := hookShowLine(&store.Message{Text: "hi\nthere"}); got != "> hi there" {
		t.Fatalf("human line = %q", got)
	}
	if got := hookShowLine(&store.Message{Text: "x\x1b[31m"}); got != "> x[31m" {
		t.Fatalf("control line = %q", got)
	}
}

func TestShowLineGoesToViewersNotThePty(t *testing.T) {
	t.Parallel()
	f := newFakePTY()
	t.Cleanup(func() { _ = f.Close() })
	r := &runner{
		taskID: "show", pty: f, started: time.Now(), buf: newRing(1<<16, 80),
		watchers: map[chan []byte]struct{}{}, done: make(chan struct{}),
	}
	_, _, _, _, _, updates := r.subscribeSized()
	r.showLine("> hello", 0)
	select {
	case got := <-updates:
		if !strings.Contains(string(got), "> hello") {
			t.Fatalf("viewer got %q", got)
		}
	default:
		t.Fatal("viewer saw nothing")
	}
}
