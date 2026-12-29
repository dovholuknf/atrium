//go:build integration

package conn

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

// concurrent ssh opens cannot pass MaxStreams.
func TestReproStreamCapHoldsUnderConcurrentOpens(t *testing.T) {
	h := NewHub(Timings{Beat: time.Hour, Silence: time.Hour, DialWait: 20 * time.Second})
	hubSide, roomSide := net.Pipe()
	defer func() { _ = roomSide.Close() }()
	needs := make(chan struct{}, 1024)
	go func() { // the room reads the control connection and counts each "need" frame
		br := bufio.NewReader(roomSide)
		for {
			line, err := br.ReadBytes('\n')
			if err != nil {
				return
			}
			if bytes.Contains(line, []byte(`"need"`)) {
				needs <- struct{}{}
			}
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go h.control(ctx, "sparta", hello{}, hubSide, bufio.NewReader(hubSide), "")
	waitFor(t, 5*time.Second, func() bool { return h.Has("sparta") })

	h.mu.Lock()
	a := h.rooms[wire.KeyOf("sparta")]
	h.mu.Unlock()
	a.mu.Lock()
	a.access = &wire.RemoteAccess{On: true, From: []string{"*"}}
	a.mu.Unlock()

	const callers = MaxStreams + 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	opened := 0
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st, err := h.OpenStream(ctx, "sparta", "hub", ""); err == nil {
				mu.Lock()
				opened++
				mu.Unlock()
				_ = st
			}
		}()
	}
	for i := 0; i < MaxStreams; i++ {
		select {
		case <-needs:
		case <-time.After(10 * time.Second):
			t.Fatalf("only %d of %d callers reached the dial", i, MaxStreams)
		}
	}
	for i := 0; i < MaxStreams; i++ {
		hubEnd, far := net.Pipe()
		go func() {
			defer func() { _ = far.Close() }()
			br := bufio.NewReader(far)
			for {
				l, err := br.ReadString('\n')
				if err != nil {
					return
				}
				if l == "\r\n" {
					break
				}
			}
			_, _ = far.Write([]byte("HTTP/1.1 101 Switching Protocols\r\n\r\n"))
			buf := make([]byte, 1)
			_, _ = far.Read(buf)
		}()
		a.idle <- hubEnd
	}
	wg.Wait()
	if opened > MaxStreams {
		t.Fatalf("%d streams opened against a cap of %d", opened, MaxStreams)
	}
}
