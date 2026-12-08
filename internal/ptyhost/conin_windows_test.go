//go:build windows

package ptyhost

import (
	"fmt"
	"os"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// keyRecord is an INPUT_RECORD read as a KEY_EVENT_RECORD.
type keyRecord struct {
	EventType       uint16
	_               uint16
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	Char            uint16
	ControlKeyState uint32
}

// conKeys reads the console the way crush does, as key records with VT input on. A key down with no character is
// one conhost made up, as it does for an escape sequence a read split.
func conKeys(out func(string)) {
	h := windows.Handle(os.Stdin.Fd())
	_ = windows.SetConsoleMode(h, windows.ENABLE_VIRTUAL_TERMINAL_INPUT|windows.ENABLE_EXTENDED_FLAGS)
	read := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")
	out("READY\r\n")
	recs := make([]keyRecord, 512)
	chars, synth := 0, 0
	for {
		var n uint32
		if r, _, _ := read.Call(uintptr(h), uintptr(unsafe.Pointer(&recs[0])), uintptr(len(recs)),
			uintptr(unsafe.Pointer(&n))); r == 0 {
			os.Exit(3)
		}
		for _, k := range recs[:n] {
			if k.EventType != 1 || k.KeyDown == 0 {
				continue
			}
			if k.Char == 0 {
				synth++
				continue
			}
			chars++
			if k.Char == 'q' {
				out(fmt.Sprintf("CHARS:%d SYNTH:%d\r\n", chars, synth))
				os.Exit(0)
			}
		}
	}
}

// conPaste reads the console like conKeys and types like a prompt with bracketed paste on: an Enter outside a
// paste submits, which prints SUBMIT paste=<chars between the markers> synth=<keys with no char>.
func conPaste(out func(string)) {
	h := windows.Handle(os.Stdin.Fd())
	_ = windows.SetConsoleMode(h, windows.ENABLE_VIRTUAL_TERMINAL_INPUT|windows.ENABLE_EXTENDED_FLAGS)
	read := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")
	out("READY\r\n")
	recs := make([]keyRecord, 512)
	var all []uint16
	start, pasted, synth, inPaste := 0, 0, 0, false
	ends := func(m string) bool {
		return len(all) >= len(m) && string(utf16.Decode(all[len(all)-len(m):])) == m
	}
	for {
		var n uint32
		if r, _, _ := read.Call(uintptr(h), uintptr(unsafe.Pointer(&recs[0])), uintptr(len(recs)),
			uintptr(unsafe.Pointer(&n))); r == 0 {
			os.Exit(3)
		}
		for _, k := range recs[:n] {
			if k.EventType != 1 || k.KeyDown == 0 {
				continue
			}
			if k.Char == 0 {
				synth++
				continue
			}
			all = append(all, k.Char)
			switch {
			case ends("\x1b[200~"):
				start, inPaste = len(all), true
			case inPaste && ends("\x1b[201~"):
				pasted, inPaste = len(all)-6-start, false
			case k.Char == '\r' && !inPaste:
				out(fmt.Sprintf("SUBMIT paste=%d synth=%d\r\n", pasted, synth))
				os.Exit(0)
			}
		}
	}
}
