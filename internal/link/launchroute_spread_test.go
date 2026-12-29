package link

import (
	"strings"
	"testing"
)

func TestSpreadPicksTheLeastBusyMachine(t *testing.T) {
	room, why := pickSpread([]spreadRoom{
		{Name: "claude-sg4", Host: "sg4", Running: 5, Cap: 10, Idle: -1, Own: true},
		{Name: "sg4-control", Host: "sg4", Running: 4, Cap: 5, Idle: -1},
		{Name: "sg3", Host: "sg3", Running: 1, Cap: 5, Idle: -1},
	})
	if room != "sg3" || !strings.Contains(why, "sg3") {
		t.Fatalf("got %q %q", room, why)
	}
}

func TestSpreadTieGoesToIdleCPUThenOwnRoomThenName(t *testing.T) {
	a, b := 80.0, 20.0
	if room, _ := pickSpread([]spreadRoom{
		{Name: "a", Host: "h1", Cap: 5, Idle: b}, {Name: "b", Host: "h2", Cap: 5, Idle: a},
	}); room != "b" {
		t.Fatalf("idle cpu: got %q", room)
	}
	if room, _ := pickSpread([]spreadRoom{
		{Name: "a", Host: "h1", Cap: 5, Idle: -1}, {Name: "b", Host: "h2", Cap: 5, Idle: -1, Own: true},
	}); room != "b" {
		t.Fatalf("own room: got %q", room)
	}
	if room, _ := pickSpread([]spreadRoom{
		{Name: "b", Host: "h2", Cap: 5, Idle: -1}, {Name: "a", Host: "h1", Cap: 5, Idle: -1},
	}); room != "a" {
		t.Fatalf("name: got %q", room)
	}
}

func TestSpreadAllFullPicksNothing(t *testing.T) {
	if room, _ := pickSpread([]spreadRoom{
		{Name: "a", Host: "h1", Running: 5, Cap: 5}, {Name: "b", Host: "h2", Running: 2, Cap: 2},
	}); room != "" {
		t.Fatalf("got %q", room)
	}
}

func TestSpreadKeepsALightRoomLast(t *testing.T) {
	rooms := []spreadRoom{
		{Name: "sg4", Host: "sg4", Running: 0, Cap: 10, Light: true, Idle: -1},
		{Name: "sg3", Host: "sg3", Running: 4, Cap: 5, Idle: -1},
	}
	if room, _ := pickSpread(rooms); room != "sg3" {
		t.Fatalf("got %q", room)
	}
	rooms[1].Running = 5
	room, why := pickSpread(rooms)
	if room != "sg4" || !strings.Contains(why, "kept light") {
		t.Fatalf("got %q %q", room, why)
	}
}

func TestLocalRepoPathStaysHome(t *testing.T) {
	for repo, want := range map[string]bool{
		"D:/git/github/openziti/ziti": true,
		`C:\git\ziti`:                 true,
		"/home/a/ziti":                true,
		"github.com/openziti/ziti":    false,
		"":                            false,
	} {
		if got := localRepoPath(repo); got != want {
			t.Errorf("localRepoPath(%q) = %v, want %v", repo, got, want)
		}
	}
}
