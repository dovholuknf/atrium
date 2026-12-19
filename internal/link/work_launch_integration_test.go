//go:build integration

package link

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A LAUNCH THAT NAMES NO ITEM STARTS, and says no backlog item was attached.
func TestALaunchWithNoItemStartsAndSaysSo(t *testing.T) {
	h := newClassHarness(t, classTasks)
	s := h.connect(t, "boss", "alpha")
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "atrium_launch",
		Arguments: map[string]any{"cwd": "/work/dir", "prompt": "do the thing", "stay_open": true}})
	if err != nil || res == nil || res.IsError {
		t.Fatalf("a launch with no item was refused: %+v, %v", res, err)
	}
	if len(*h.launches) != 1 {
		t.Fatalf("launches = %d, want 1", len(*h.launches))
	}
}

func TestCloseWhenDoneLaunchesALifetimeWorkCardAndALaunchWithoutItDoesNot(t *testing.T) {
	h := newClassHarness(t, classTasks)
	s := h.connect(t, "boss", "alpha")
	for _, close := range []bool{true, false} {
		if _, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "atrium_launch",
			Arguments: map[string]any{"cwd": "/work/dir", "prompt": "x", "close_when_done": close, "stay_open": !close}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := (*h.launches)[0]["lifetime"]; got != LifetimeWork {
		t.Errorf("close_when_done launched lifetime %v, want %q", got, LifetimeWork)
	}
	if got := (*h.launches)[1]["lifetime"]; got != "" && got != nil {
		t.Errorf("a plain launch launched lifetime %v", got)
	}
}

// THE ATTACHMENT IS A TAG on the launch, and it is not the isolated tag.
func TestALaunchCarriesTheAttachmentTag(t *testing.T) {
	h := newClassHarness(t, classTasks)
	body := itemLaunchBody(t, h, map[string]any{"cwd": "/work/dir", "prompt": "x", "item": "f-thing"})
	if WorkOfTags(tagsOf(body)) != "f-thing" || hasTag(tagsOf(body), ItemTag) {
		t.Fatalf("tags = %v", tagsOf(body))
	}
}

// A LAUNCH BY AN AGENT MUST SAY HOW THE WORK ENDS: close_when_done or stay_open. The refusal names both.
func TestALaunchThatSaysNothingAboutHowTheWorkEndsIsRefused(t *testing.T) {
	h := newClassHarness(t, classTasks)
	s := h.connect(t, "boss", "alpha")
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "atrium_launch",
		Arguments: map[string]any{"cwd": "/work/dir", "prompt": "x"}})
	if err == nil && (res == nil || !res.IsError) {
		t.Fatal("a launch that did not say how its work ends was accepted")
	}
	if len(*h.launches) != 0 {
		t.Fatalf("launches = %d, want none", len(*h.launches))
	}
}
