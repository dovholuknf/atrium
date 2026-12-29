package cli

import (
	"strings"
	"testing"
)

func TestAStoppedRunSaysTheRoomIsStillUpAndHowToStopIt(t *testing.T) {
	got := roomKeepsRunningNote("http://127.0.0.1:18781")
	for _, want := range []string{"room keeps running", "atrium stop --url http://127.0.0.1:18781"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q lacks %q", got, want)
		}
	}
}
