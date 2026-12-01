package ptyhost

import (
	"bytes"
	"unicode/utf8"

	pty "github.com/aymanbagabas/go-pty"
)

// conInRead is what conhost reads from a ConPTY's input pipe at once. It ends each read by turning an escape sequence
// cut there into synthesized keys, so a paste end marker split across two reads never ends the paste (crush, B14).
const conInRead = 4096

// conInEscMax is the longest escape sequence a piece is cut before rather than through.
const conInEscMax = 32

// WritePty writes b to p. A ConPTY gets it in pieces of at most one conhost read, each cut before an escape sequence
// or a rune the read would split, and each written once conhost has read everything before it.
func WritePty(p pty.Pty, b []byte) (int, error) {
	cp, ok := p.(pty.ConPty)
	if !ok {
		return p.Write(b)
	}
	in := cp.InputPipe()
	n := 0
	for len(b) > 0 {
		waitConInRead(in)
		cut := conInPiece(b)
		w, err := in.Write(b[:cut])
		n += w
		if err != nil {
			return n, err
		}
		b = b[cut:]
	}
	return n, nil
}

// conInPiece is how much of b goes in the next write.
func conInPiece(b []byte) int {
	if len(b) <= conInRead {
		return len(b)
	}
	cut := conInRead
	if i := bytes.LastIndexByte(b[cut-conInEscMax:cut], 0x1b); i >= 0 {
		cut -= conInEscMax - i
	}
	for cut > 0 && !utf8.RuneStart(b[cut]) {
		cut--
	}
	return cut
}
