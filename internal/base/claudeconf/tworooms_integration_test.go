//go:build integration

package claudeconf

import (
	"os"
	"testing"
)

func withMachineRoom(t *testing.T, exe string) {
	t.Helper()
	t.Cleanup(machineRoom.swap(func() string { return exe }))
}

func TestASecondRoomLeavesTheMachineRoomsHooksAlone(t *testing.T) {
	path := withHome(t, "")
	const machine, second = "C:/Users/u/.atrium/bin/atrium.exe", "C:/Users/u/.atrium/ctl-bin/atrium.exe"
	withMachineRoom(t, machine)

	if _, _, err := Install(machine); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, exe := range []string{machine, second} {
		rep, err := Inspect(exe)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Missing != 0 {
			t.Fatalf("%s reports %d missing on the machine room's hooks", exe, rep.Missing)
		}
		for _, h := range rep.Hooks {
			if h.Stale {
				t.Fatalf("%s reports %s stale: %s", exe, h.Event, h.Found)
			}
		}
	}

	_, res, err := Install(second)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if res.Changed || string(after) != string(before) {
		t.Fatalf("the second room's install rewrote the machine room's hooks:\n%s", after)
	}

	withMachineRoom(t, "")
	if _, _, err := Install("C:/src/atrium/build.claude/atrium.exe"); err != nil {
		t.Fatal(err)
	}
	withMachineRoom(t, machine)
	rep, err := Inspect(second)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Missing == 0 {
		t.Fatal("hooks naming a binary that is neither room's still have to read as stale")
	}
}
