package text

import (
	"testing"
	"time"
)

func TestShortSHA(t *testing.T) {
	for in, want := range map[string]string{"": "", "abc": "abc", "abcdefg": "abcdefg", "abcdef0123456": "abcdef0"} {
		if got := ShortSHA(in); got != want {
			t.Errorf("ShortSHA(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Shorten("abcdef0123456", 12); got != "abcdef012345" {
		t.Errorf("Shorten 12 = %q", got)
	}
	if got := Shorten("abc", -1); got != "abc" {
		t.Errorf("Shorten -1 = %q", got)
	}
}

func TestCutKeepsCharactersWhole(t *testing.T) {
	s := "aé世😀z"
	for _, c := range []struct {
		n     int
		bytes string
		runes string
	}{
		{0, "", ""},
		{1, "a", "a"},
		{2, "a", "aé"},
		{3, "aé", "aé世"},
		{4, "aé", "aé世😀"},
		{5, "aé", "aé世😀z"},
		{6, "aé世", "aé世😀z"},
		{7, "aé世", "aé世😀z"},
		{9, "aé世", "aé世😀z"},
		{10, "aé世😀", "aé世😀z"},
		{11, "aé世😀z", "aé世😀z"},
		{-1, "", ""},
	} {
		if got := CutBytes(s, c.n); got != c.bytes {
			t.Errorf("CutBytes(%d) = %q, want %q", c.n, got, c.bytes)
		}
		if got := CutRunes(s, c.n); got != c.runes {
			t.Errorf("CutRunes(%d) = %q, want %q", c.n, got, c.runes)
		}
	}
}

func TestParseSeconds(t *testing.T) {
	for _, c := range []struct {
		v, def string
		d      time.Duration
		on     bool
	}{
		{"90", "", 90 * time.Second, true},
		{" 90 ", "", 90 * time.Second, true},
		{"1.5", "", 1500 * time.Millisecond, true},
		{"", "86400", 24 * time.Hour, true},
		{"  ", "60", time.Minute, true},
		{"", "", 0, false},
		{"off", "60", 0, false},
		{"", "off", 0, false},
		{"0", "60", 0, false},
		{"-5", "60", 0, false},
		{"5m", "60", 0, false},
		{"soon", "60", 0, false},
		{"1e30", "60", 0, false},
	} {
		d, on := ParseSeconds(c.v, c.def)
		if d != c.d || on != c.on {
			t.Errorf("ParseSeconds(%q, %q) = %v, %v, want %v, %v", c.v, c.def, d, on, c.d, c.on)
		}
	}
}

func TestLogLineDropsCRAndLF(t *testing.T) {
	if got := LogLine("a\r\nb\nc"); got != "abc" {
		t.Fatalf("LogLine = %q, want abc", got)
	}
	if got := LogLine(42); got != "42" {
		t.Fatalf("LogLine(42) = %q", got)
	}
}
