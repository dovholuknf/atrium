package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestTurnRefusesABareCardLinkAndNamesTheReadableOne(t *testing.T) {
	var got struct{ Decision, Reason string }
	out := cardLinkGuard(turnInput{LastAssistantMessage: "Watch it at http://atrium.ziti/#card=01a25c8a-77 when it lands."})
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Decision != "block" {
		t.Fatalf("got %q, %v", out, err)
	}
	for _, want := range []string{"atrium_link", `"01a25c8a-77"`, "/terminal/<handle>"} {
		if !strings.Contains(got.Reason, want) {
			t.Fatalf("missing %q in %q", want, got.Reason)
		}
	}
}

func TestTurnLetsAWalkLinkAndProseThrough(t *testing.T) {
	for _, msg := range []string{
		"Sign it:\nhttp://atrium.ziti/#card=c1&walk=/home/a/wt",
		"http://atrium.ziti/#walk=%2Fx&card=c1",
		"The walk template is <board>/#card=<card>&walk=<folder>, and #card= alone is refused.",
		"http://atrium.ziti/sg3/terminal/worker",
	} {
		if out := cardLinkGuard(turnInput{LastAssistantMessage: msg}); out != keepGoing {
			t.Fatalf("%q was refused: %q", msg, out)
		}
	}
}

func TestTurnCardLinkBlocksOncePerTurn(t *testing.T) {
	in := turnInput{LastAssistantMessage: "http://atrium.ziti/#card=c1", StopHookActive: true}
	if out := cardLinkGuard(in); out != keepGoing {
		t.Fatalf("blocked inside a blocked turn: %q", out)
	}
}

func TestStdioLinkRefusesACardOnAnotherRoomWithoutAsking(t *testing.T) {
	t.Setenv("ATRIUM_AGENT_NAME", "me")
	t.Setenv("ATRIUM_ROOM", "room-a")
	t.Setenv("ATRIUM_LOCATION", "-")
	_, err := linkFor(context.Background(), "", "kid@room-e")
	if err == nil || !strings.Contains(err.Error(), "room room-e") {
		t.Fatalf("err = %v", err)
	}
}
