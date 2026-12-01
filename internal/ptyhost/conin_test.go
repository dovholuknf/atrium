package ptyhost

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestConInPieceNeverCutsAnEscapeOrARune(t *testing.T) {
	short := []byte("\x1b[200~hi\x1b[201~")
	if got := conInPiece(short); got != len(short) {
		t.Fatalf("a short write is one piece: %d of %d", got, len(short))
	}
	for pad := conInRead - 12; pad <= conInRead+2; pad++ {
		b := []byte("\x1b[200~" + strings.Repeat("x", pad) + "\x1b[201~")
		cut := conInPiece(b)
		if cut > conInRead {
			t.Fatalf("pad %d: piece of %d is over one read", pad, cut)
		}
		if end := bytes.LastIndex(b, []byte("\x1b[201~")); cut > end && cut < end+6 {
			t.Fatalf("pad %d: cut at %d splits the end marker at %d", pad, cut, end)
		}
	}
	b := []byte(strings.Repeat("x", conInRead-1) + "é" + "tail")
	if cut := conInPiece(b); !utf8.Valid(b[:cut]) {
		t.Fatalf("cut at %d splits a rune", cut)
	}
}
