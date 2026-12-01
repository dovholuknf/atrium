//go:build integration && windows

package ptyhost

import (
	"fmt"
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
