//go:build integration && windows

package ptyhost

import (
	"io"
	"os"

	"fmt"
	pty "github.com/aymanbagabas/go-pty"
	"strings"
	"testing"
	"time"
)

// A paste whose end marker sits across conhost's 4096-byte read reached crush with a made-up shift key inside the
// marker, so the paste never ended and no later key did anything (tour B14).
func TestAPasteEndMarkerAcrossAConsoleReadArrivesWhole(t *testing.T) {
	_, addr := testHost(t, Options{})
	c := daemonT(t, addr)
	sp := spawnT(t, c, "card1", KindRunner, 0, "conkeys")
	a, err := c.Attach(sp.RunID, 0)
	if err != nil {
		t.Fatal(err)
	}
	s := newStream(a)
	s.until(t, 20*time.Second, has("READY"))
	body := strings.Repeat("x", conInRead-8)
	paste := "\x1b[200~" + body + "\x1b[201~"
	if err := c.Write(sp.RunID, []byte(paste)); err != nil {
		t.Fatal(err)
	}
	if err := c.Write(sp.RunID, []byte("q")); err != nil {
		t.Fatal(err)
	}
	s.until(t, 20*time.Second, has("SYNTH:"))
	if want := fmt.Sprintf("CHARS:%d SYNTH:0", len(paste)+1); !contains(s.all, want) {
		t.Fatalf("want %q, got %q", want, tailOf(s.all, 80))
	}
}

// Every keystroke waited the full second for a drained pipe that a live ConPTY never reports, so typing echoed 1 s
// late.
func TestAKeystrokeIntoAConPtyIsNotHeldBack(t *testing.T) {
	pt, err := pty.New()
	if err != nil {
		t.Fatal(err)
	}
	defer pt.Close()
	cmd := pt.Command(os.Args[0], "-test.run=^TestPtyHelper$", "--", "echo")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	go func() { _, _ = io.Copy(io.Discard, pt) }()
	for i := 0; i < 5; i++ {
		start := time.Now()
		if _, err := WritePty(pt, []byte("a")); err != nil {
			t.Fatal(err)
		}
		// The held-back write took a full second; half of that is far from a loaded runner's few tens of milliseconds.
		if d := time.Since(start); d > 500*time.Millisecond {
			t.Fatalf("key %d took %v to write", i, d)
		}
	}
}

// A large paste and then Enter, each its own write as the board sends them, must submit the whole paste.
func TestALargePasteThenEnterSubmits(t *testing.T) {
	_, addr := testHost(t, Options{})
	c := daemonT(t, addr)
	sp := spawnT(t, c, "card1", KindRunner, 0, "conpaste")
	a, err := c.Attach(sp.RunID, 0)
	if err != nil {
		t.Fatal(err)
	}
	s := newStream(a)
	s.until(t, 20*time.Second, has("READY"))
	line := "paste line\t" + strings.Repeat("x", 60) + "\r"
	body := strings.Repeat(line, 96*1024/len(line))
	if err := c.Write(sp.RunID, []byte("\x1b[200~"+body+"\x1b[201~")); err != nil {
		t.Fatal(err)
	}
	if err := c.Write(sp.RunID, []byte("\r")); err != nil {
		t.Fatal(err)
	}
	s.until(t, 30*time.Second, has("SUBMIT"))
	if want := fmt.Sprintf("SUBMIT paste=%d synth=0", len(body)); !contains(s.all, want) {
		t.Fatalf("want %q, got %q", want, tailOf(s.all, 80))
	}
}
