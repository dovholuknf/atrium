//go:build windows

package winproc

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestReadUnicodeShortLengths(t *testing.T) {
	src, err := windows.UTF16FromString("abc")
	if err != nil {
		t.Fatal(err)
	}
	for _, length := range []uint16{0, 1} {
		s := windows.NTUnicodeString{Length: length, MaximumLength: 8, Buffer: &src[0]}
		got, ok := ReadUnicode(windows.CurrentProcess(), s)
		if !ok || got != "" {
			t.Fatalf("Length %d: got %q, %v", length, got, ok)
		}
	}
	s := windows.NTUnicodeString{Length: 4, MaximumLength: 8, Buffer: &src[0]}
	if got, ok := ReadUnicode(windows.CurrentProcess(), s); !ok || got != "ab" {
		t.Fatalf("Length 4: got %q, %v", got, ok)
	}
}
