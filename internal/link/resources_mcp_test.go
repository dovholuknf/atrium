package link

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

func TestLinuxFromCapsShowsSSHHostsWithDockerAndWSLC(t *testing.T) {
	rows := []hubstore.CapabilityRow{
		{Room: "ROOM-E", Cap: "ssh:zbox", State: "fail", Reason: "timeout"},
		{Room: "ROOM-E", Cap: "ssh:agentwsl", State: "pass", Reason: "ok"},
		{Room: "ROOM-E", Cap: "docker:agentwsl", State: "pass"},
		{Room: "ROOM-E", Cap: "wslc", State: "pass"},
		{Room: "ROOM-E", Cap: "docker", State: "fail", Reason: "docker not on PATH"},
		{Room: "ROOM-E", Cap: "go", State: "pass"},
		{Room: "mac", Cap: "go", State: "pass"},
	}
	got := linuxFromCaps(rows)
	if _, ok := got["mac"]; ok {
		t.Fatalf("a room with no linux results has an entry: %+v", got["mac"])
	}
	l := got["room-e"]
	if l == nil || len(l.SSH) != 2 {
		t.Fatalf("room-e linux wrong: %+v", l)
	}
	if l.SSH[0] != (resourceSSH{Host: "agentwsl", State: "pass", Docker: "pass"}) ||
		l.SSH[1] != (resourceSSH{Host: "zbox", State: "fail: timeout"}) {
		t.Fatalf("ssh hosts wrong: %+v", l.SSH)
	}
	if l.WSLC != "pass" || l.Docker != "fail: docker not on PATH" {
		t.Fatalf("wslc or docker wrong: %+v", l)
	}

	var b strings.Builder
	writeLinux(&b, l)
	for _, want := range []string{"  - linux:\n", "    - ssh agentwsl: pass. docker: pass\n",
		"    - ssh zbox: fail: timeout. docker: not probed (declare docker:zbox)\n", "    - wslc: pass\n",
		"    - docker (DOCKER_HOST or local): fail: docker not on PATH\n"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("text has no %q:\n%s", want, b.String())
		}
	}
}

func TestResourcesAnswerListsRoomsToolsAndLinux(t *testing.T) {
	out, err := resourcesAnswer("", []resourceRoom{{Name: "room-d", Online: true, OS: "windows", Arch: "amd64",
		Tools: map[string]string{"go": "V:/tools/go/bin/go.exe"},
		Linux: &resourceLinux{SSH: []resourceSSH{{Host: "agentwsl", State: "pass", Docker: "pass"}}, WSLC: "pass"}},
		{Name: "cdz"}})
	if err != nil || len(out.Rooms) != 2 {
		t.Fatalf("%v %+v", err, out)
	}
	for _, want := range []string{"no state dir", "- room-d, online, windows/amd64", "- cdz, offline",
		"  - go: V:/tools/go/bin/go.exe\n", "    - ssh agentwsl: pass. docker: pass\n", "    - wslc: pass\n"} {
		if !strings.Contains(out.Text, want) {
			t.Fatalf("text has no %q:\n%s", want, out.Text)
		}
	}
	b, _ := json.Marshal(out)
	if !strings.Contains(string(b), `"wslc":"pass"`) || !strings.Contains(string(b), `"text":`) {
		t.Fatalf("a field is missing: %s", b)
	}
}

func TestResourcesAnswerKeepsAwayOfflineAndStarvedApart(t *testing.T) {
	out, err := resourcesAnswer("", []resourceRoom{
		{Name: "a", Away: "marked away by clint"}, {Name: "b"}, {Name: "c", Online: true, Starved: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- a, AWAY, marked away by clint. pick another room", "- b, offline (not attached",
		"- c, attached but not answering"} {
		if !strings.Contains(out.Text, want) {
			t.Fatalf("text has no %q:\n%s", want, out.Text)
		}
	}
}
