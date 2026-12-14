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

func TestASecondRoomSeesAndFixesTheMachineRoomsSplitRows(t *testing.T) {
	const machine, second = "C:/Users/u/.atrium/bin/atrium.exe", "C:/Users/u/.atrium/ctl-bin/atrium.exe"
	path := withHome(t, `{"hooks":{"PreToolUse":[{"matcher":"","hooks":[`+
		`{"type":"command","command":"`+machine+` hook --event permission","timeout":86400},`+
		`{"type":"command","command":"`+machine+` hook --event tool-start"}]}]}}`)
	withMachineRoom(t, machine)

	stale := func(exe string) (n int, rows []string) {
		rep, err := Inspect(exe)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range rep.Hooks {
			if h.Stale {
				n++
			}
		}
		return n, rep.FoldRows
	}
	m, mrows := stale(machine)
	s, srows := stale(MachineExe(second))
	if m != 2 || s != m || len(srows) != len(mrows) {
		t.Fatalf("the second room reads %d stale %q, the machine room %d %q", s, srows, m, mrows)
	}
	if _, _, err := Install(MachineExe(second)); err != nil {
		t.Fatal(err)
	}
	if got := preToolCommands(t, path); len(got) != 1 || got[0] != machine+" hook --event "+foldedArg {
		t.Fatalf("the second room's fix did not fold for the machine room: %q", got)
	}
}
