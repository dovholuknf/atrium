package cli

import (
	"strings"
	"testing"
)

func TestKickPackSyncIsOneWaitingPassAndNeverBlocks(t *testing.T) {
	for len(packSyncKick) > 0 {
		<-packSyncKick
	}
	kickPackSync()
	kickPackSync()
	kickPackSync()
	if len(packSyncKick) != 1 {
		t.Fatalf("%d passes are waiting", len(packSyncKick))
	}
	<-packSyncKick
}

func TestAFailedPassIsKeptForTheSetupChecklistAndAGoodOneClearsIt(t *testing.T) {
	noteFailure("could not get the pack o/a")
	if got := packSyncFailure(); !strings.HasPrefix(got, "agent pack apply failed: could not get") {
		t.Errorf("failure = %q", got)
	}
	noteFailure("")
	if got := packSyncFailure(); got != "" {
		t.Errorf("failure = %q after a good pass", got)
	}
}
