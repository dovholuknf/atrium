package conn

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// a clipped claim is still valid UTF-8.
func TestReproCleanClaimKeepsValidUTF8(t *testing.T) {
	for _, pad := range []string{"", "a"} {
		if got := CleanClaim(pad + strings.Repeat("é", 100)); !utf8.ValidString(got) {
			t.Fatalf("CleanClaim with pad %q ends in broken UTF-8: %q", pad, got[len(got)-4:])
		}
	}
}
