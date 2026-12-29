//go:build integration

package conn

import (
	"bufio"
	"bytes"
	"context"
	"log"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// slowFailDialer fails each dial only when the dial's context ends, an attempt longer than Silence.
type slowFailDialer struct{}

func (slowFailDialer) Dial(ctx context.Context) (net.Conn, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (slowFailDialer) Describe() string { return "slow" }

// refusingDialer is a hub that answers every hello with a refusal.
type refusingDialer struct{ why string }

func (d refusingDialer) Dial(context.Context) (net.Conn, error) {
	a, b := net.Pipe()
	go func() {
		defer func() { _ = b.Close() }()
		var h hello
		if readJSON(bufio.NewReader(b), &h) == nil {
			_ = writeJSON(b, welcome{OK: false, Error: d.why})
		}
	}()
	return a, nil
}
func (refusingDialer) Describe() string { return "refusing" }

// runWaits runs a room until it has logged n retries and answers the waits it logged.
func runWaits(t *testing.T, r *Room, n int) []time.Duration {
	t.Helper()
	logs := &lockedLog{}
	old := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(old) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = r.Run(ctx); close(done) }()
	deadline := time.Now().Add(20 * time.Second)
	for strings.Count(logs.String(), "trying again in") < n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond) // wait: polls the log under a deadline
	}
	cancel()
	<-done
	var waits []time.Duration
	retryWait := regexp.MustCompile(`trying again in ([0-9.]+[a-zµ]+)\)`)
	for _, m := range retryWait.FindAllStringSubmatch(logs.String(), -1) {
		d, err := time.ParseDuration(m[1])
		if err != nil {
			t.Fatalf("parse %q: %v", m[1], err)
		}
		waits = append(waits, d)
	}
	if len(waits) < n {
		t.Fatalf("logged %d retries, want %d:\n%s", len(waits), n, logs.String())
	}
	return waits[:n]
}

func TestAnAttemptLongerThanSilenceKeepsBackingOff(t *testing.T) {
	r := &Room{Name: "r", Dial: slowFailDialer{}, T: Timings{
		Silence: 20 * time.Millisecond, DialWait: 30 * time.Millisecond,
		Backoff: 10 * time.Millisecond, BackoffMax: 80 * time.Millisecond,
	}}
	waits := runWaits(t, r, 5)
	if waits[4] != 80*time.Millisecond {
		t.Fatalf("waits = %v, want them to climb to the 80ms ceiling", waits)
	}
}

func TestARoomTheHubDoesNotKnowBacksOffToTheLongCeiling(t *testing.T) {
	r := &Room{Name: "r", Dial: refusingDialer{why: `this hub has no room called "r". make one`}, T: Timings{
		Backoff: 10 * time.Millisecond, BackoffMax: 20 * time.Millisecond, RefusedMax: 80 * time.Millisecond,
	}}
	waits := runWaits(t, r, 5)
	if waits[4] != 80*time.Millisecond {
		t.Fatalf("waits = %v, want them past BackoffMax to the 80ms RefusedMax", waits)
	}
}

func TestAPassingRefusalKeepsTheShortCeiling(t *testing.T) {
	r := &Room{Name: "r", Dial: refusingDialer{why: "this hub's store has halted"}, T: Timings{
		Backoff: 10 * time.Millisecond, BackoffMax: 20 * time.Millisecond, RefusedMax: 80 * time.Millisecond,
	}}
	waits := runWaits(t, r, 4)
	if waits[3] != 20*time.Millisecond {
		t.Fatalf("waits = %v, want the 20ms BackoffMax", waits)
	}
}
