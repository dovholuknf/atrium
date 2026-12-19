package link

import (
	"context"
	"testing"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

func TestARoomOnAnotherBuildRaisesNoSetupIssue(t *testing.T) {
	p := &Proxy{boardID: "bbbbbbbbbbbb"}
	for _, f := range []*wire.RoomSetup{{Build: "aaaaaaaaaaaa"}, {Build: "aaaaaaaaaaaa", Code: "beef", Commit: "1111111111111111111111111111111111111111"}} {
		f.Answering = true
		if got := p.setupIssues(context.Background(), f); len(got) != 0 {
			t.Fatalf("a room on another build raised %+v", got)
		}
	}
}

func TestAnOldAgentPackIsAPlainNoteAndANewRoomWithNoneIsTold(t *testing.T) {
	tip := func(_ context.Context, repo, _ string) string {
		if repo == "o/a" {
			return "1a2b3c4d5e6f"
		}
		return ""
	}
	old := wire.PackVersion{Runner: "claude", Repo: "o/a", Branch: "main", Commit: "66366ed406c9e8fd"}
	cases := []struct {
		name string
		f    wire.RoomSetup
		want string
	}{
		{"behind", wire.RoomSetup{PacksKnown: true, Packs: []wire.PackVersion{old}}, "agent pack 66366ed, hub has 1a2b3c4"},
		{"current", wire.RoomSetup{PacksKnown: true, Packs: []wire.PackVersion{{Repo: "o/a", Commit: "1a2b3c4d5e6f"}}}, ""},
		{"mirror cannot say", wire.RoomSetup{PacksKnown: true, Packs: []wire.PackVersion{{Repo: "o/b", Commit: "x"}}}, ""},
		{"old room", wire.RoomSetup{Runners: []string{"claude"}}, ""},
		{"none", wire.RoomSetup{PacksKnown: true, Runners: []string{"claude"}}, "no agent pack installed. run atrium room setup --apply"},
		{"none and no claude", wire.RoomSetup{PacksKnown: true, Runners: []string{"codex"}}, ""},
	}
	for _, c := range cases {
		got := packIssues(context.Background(), &c.f, tip, true)
		if c.want == "" && len(got) != 0 || c.want != "" && (len(got) != 1 || got[0].Text != c.want || got[0].Kind != "pack") {
			t.Fatalf("%s: got %+v, want %q", c.name, got, c.want)
		}
	}
	if got := packIssues(context.Background(), &wire.RoomSetup{PacksKnown: true, Runners: []string{"claude"}}, tip, false); len(got) != 0 {
		t.Fatalf("a hub that names no pack told a room it has none: %+v", got)
	}
}
