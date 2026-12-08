//go:build integration

package cli

import (
	"strings"
	"testing"
)

// From another room a stage report goes through this room's link, naming the path and the stage. The link stamps who.
func TestFlowStageFromAnotherRoomGoesThroughItsLink(t *testing.T) {
	t.Setenv("ATRIUM_AGENT_NAME", "sa1")
	t.Setenv("ATRIUM_ROOM", "room-a")
	noHubBoard(t)
	got := fakeRoom(t, 200, `{"id":"f-x","stage":"merged"}`)
	out, err := runHuman(t, "flow", "stage", "f-x", "merged", "--sha", "abc")
	if err != nil {
		t.Fatal(err)
	}
	if len(*got) != 1 || (*got)[0].path != "/v1/hub/ask" {
		t.Fatalf("asked %+v", *got)
	}
	b := (*got)[0].body
	inner, _ := b["body"].(map[string]any)
	if b["method"] != "POST" || b["path"] != "/_hub/flow/items/f-x" || inner["stage"] != "merged" || inner["sha"] != "abc" {
		t.Fatalf("asked the room %v", b)
	}
	if !strings.Contains(out, `"stage": "merged"`) {
		t.Fatalf("out %q", out)
	}
}

// A session that is not the recorded orchestrator is refused an epoch close before anything is written.
func TestFlowEpochCloseRefusesAnotherCard(t *testing.T) {
	t.Setenv("ATRIUM_AGENT_NAME", "sa1")
	t.Setenv("ATRIUM_ROOM", "room-a")
	t.Setenv("ATRIUM_TASK_ID", "c-me")
	n := fakeHubBoard(t, 200, `{"roles":[{"role":"orchestrator","room":"room-a","card":"c-other"}]}`)
	if _, err := runHuman(t, "flow", "epoch-close", "--branch", "x"); err == nil ||
		!strings.Contains(err.Error(), "only the orchestrator") {
		t.Fatalf("err = %v", err)
	}
	if *n != 1 {
		t.Fatalf("asked the hub %d times, want only the roles read", *n)
	}
}
