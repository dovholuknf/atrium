// Package text holds the small string and setting helpers more than one package needs.
package text

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ShortSHA is the first 7 characters of a commit id, or all of it when shorter.
func ShortSHA(sha string) string { return Shorten(sha, 7) }

// Shorten is the first n characters of an id, or all of it when shorter. It is for ASCII ids, not prose.
func Shorten(id string, n int) string {
	if n < 0 || len(id) <= n {
		return id
	}
	return id[:n]
}

// CutBytes bounds s to n bytes without splitting a character.
func CutBytes(s string, n int) string {
	if n < 0 {
		n = 0
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// CutRunes bounds s to n characters.
func CutRunes(s string, n int) string {
	if n < 0 {
		n = 0
	}
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// ParseSeconds reads a setting that is a number of seconds, `off`, or unset. Unset takes def, and an empty def means
// off. It answers on=false for off, a bad value and a value of zero or less, so a typo never turns a feature on.
func ParseSeconds(v, def string) (d time.Duration, on bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		v = strings.TrimSpace(def)
	}
	if v == "" || v == "off" {
		return 0, false
	}
	secs, err := strconv.ParseFloat(v, 64)
	if err != nil || secs <= 0 || secs > float64(1<<62)/float64(time.Second) {
		return 0, false
	}
	return time.Duration(secs * float64(time.Second)), true
}

// LogLine prints v and drops the CR and LF a caller could use to forge a second log line.
func LogLine(v any) string {
	return strings.ReplaceAll(strings.ReplaceAll(fmt.Sprint(v), "\n", ""), "\r", "")
}
