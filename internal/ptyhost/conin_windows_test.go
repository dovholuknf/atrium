//go:build windows

package ptyhost

import (
	"fmt"
	"os"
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
