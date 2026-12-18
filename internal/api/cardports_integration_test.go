//go:build integration

package api

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/cardproc"
	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/store"
)

// longChild starts a process that runs for a minute, and reaps it when it ends so its pid really goes.
func longChild(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if runtime.GOOS == "windows" {
		cmd = exec.Command("ping", "-n", "60", "127.0.0.1")
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd
}

func gone(pid int) bool {
	return testwait.PollEvery(100*time.Millisecond, 5*time.Second, func() bool {
		_, err := cardproc.StartTime(pid)
		return errors.Is(err, cardproc.ErrGone)
	})
}

func askPorts(t *testing.T, oh *openHarness, card string, n int) (int, []int) {
	t.Helper()
	rec := post(t, oh.h, "/v1/tasks/"+card+"/ports", map[string]any{"count": n})
	var out struct {
		Ports []int `json:"ports"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Ports
}

// A PORT IS HANDED OUT ONCE: in the room's range, not reserved, not held by a card, binding free. Closing the card
// gives it back.
func TestPortsAreHandedOutOnceAndComeBackOnClose(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	// Five free ports in a row, in a quiet area, not next to the ephemeral ones where neighbours come and go.
	lo := 0
	for p := 31000; p < 39000 && lo == 0; p += 5 {
		if bindsFree(p) && bindsFree(p+1) && bindsFree(p+2) && bindsFree(p+3) && bindsFree(p+4) {
			lo = p
		}
	}
	if lo == 0 {
		t.Skip("no five free ports in a row in 31000-39000")
	}
	busy := lo + 2
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(busy))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := oh.srv.st.SetSetting(SettingCardPorts, strconv.Itoa(lo)+"-"+strconv.Itoa(busy+2)); err != nil {
		t.Fatal(err)
	}
	oh.srv.hk.excludedPorts = func() []cardproc.Range { return []cardproc.Range{{Lo: lo + 1, Hi: lo + 1}} }

	a := cardIn(t, oh.srv.st, t.TempDir())
	code, got := askPorts(t, oh, a.ID, 2)
	if code != 200 || len(got) != 2 || got[0] != lo || got[1] != busy+1 {
		t.Fatalf("%d %v (lo %d, reserved %d, busy %d)", code, got, lo, lo+1, busy)
	}
	b, _, err := oh.srv.st.Register(store.Observed{WireName: "other", Worktree: filepath.ToSlash(t.TempDir()), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if code, got := askPorts(t, oh, b.ID, 2); code != 409 || len(got) != 1 || got[0] != busy+2 {
		t.Fatalf("the second card: %d %v", code, got)
	}
	if code, out := closeCall(t, oh, a.ID, map[string]any{"confirm": true}); code != 200 || out.Left != 0 {
		t.Fatalf("the close: %d %+v", code, out)
	}
	if code, got := askPorts(t, oh, b.ID, 2); code != 200 || len(got) != 2 || got[0] != lo || got[1] != busy+1 {
		t.Errorf("after the close: %d %v", code, got)
	}
}

// The default range is a block picked from the room's name, below the dynamic range and clear of the previews.
func TestTheDefaultPortRangeIsTheRoomsOwnBlock(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	seen := map[string]bool{}
	for _, room := range []string{"room-e", "room-e-control", "sa89", ""} {
		oh.srv.Room = room
		r, err := oh.srv.cardPortRange()
		if err != nil || r.Lo < cardPortBase || r.Hi >= 49152 || r.Hi-r.Lo != cardPortBlock-1 {
			t.Fatalf("%q: %v %v", room, r, err)
		}
		seen[r.String()] = true
	}
	if len(seen) < 3 {
		t.Errorf("the rooms share blocks: %v", seen)
	}
}

// A PROC IS STOPPED BY THE CLOSE, the tree, and only while its pid is the process recorded.
func TestCloseStopsAProcessTheCardOwns(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	card := cardIn(t, oh.srv.st, t.TempDir())
	child := longChild(t)
	rec := post(t, oh.h, "/v1/tasks/"+card.ID+"/own", map[string]any{"kind": "proc", "ref": strconv.Itoa(child.Process.Pid)})
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := post(t, oh.h, "/v1/tasks/"+card.ID+"/own", map[string]any{"kind": "proc", "ref": strconv.Itoa(os.Getpid())}); rec.Code != 400 {
		t.Errorf("atrium's own pid: %d", rec.Code)
	}
	code, out := closeCall(t, oh, card.ID, map[string]any{"confirm": true})
	if code != 200 || out.Left != 0 {
		t.Fatalf("%d %+v", code, out)
	}
	if !gone(child.Process.Pid) {
		t.Error("the process is still running")
	}
}

// A CLOSE ENDS WHAT A DEAD RECORDED PROCESS LEFT BEHIND, and only that: a bystander in the same folder is not the card's.
func TestCloseStopsAChildOfARecordedProcessThatDied(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("elsewhere an orphan loses its parent, and StopTree ends the process group")
	}
	oh := newOpenHarness(t, &fakeForge{})
	wt := t.TempDir()
	card := cardIn(t, oh.srv.st, wt)
	idFile := filepath.Join(t.TempDir(), "child.pid")
	parent := exec.Command("powershell", "-NoProfile", "-Command",
		"(Start-Process ping -ArgumentList '-n','60','127.0.0.1' -WorkingDirectory '"+wt+"' -PassThru -WindowStyle Hidden).Id | Set-Content '"+idFile+"'; Start-Sleep 2")
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = parent.Wait() }()
	at, err := cardproc.StartTime(parent.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oh.srv.st.AddResource(card.ID, store.ResProc, strconv.Itoa(parent.Process.Pid), at); err != nil {
		t.Fatal(err)
	}
	bystander := exec.Command("ping", "-n", "60", "127.0.0.1")
	bystander.Dir = wt
	if err := bystander.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = bystander.Wait() }()
	t.Cleanup(func() { _ = bystander.Process.Kill() })
	// wait: powershell can take seconds to start, so its exit is timed from when it has written the child pid
	testwait.Poll(30*time.Second, func() bool { b, err := os.ReadFile(idFile); return err == nil && len(b) > 0 })
	if !gone(parent.Process.Pid) {
		t.Fatal("the parent did not exit")
	}
	raw, err := os.ReadFile(idFile)
	orphan, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || orphan == 0 {
		t.Fatalf("no child pid: %v %q", err, raw)
	}
	t.Cleanup(func() { _ = cardproc.StopTree(orphan) })
	closeCall(t, oh, card.ID, map[string]any{"confirm": true})
	if !gone(orphan) {
		t.Error("the child of the dead recorded process is still running")
	}
	if _, err := cardproc.StartTime(bystander.Process.Pid); err != nil {
		t.Errorf("a process the card never started was stopped: %v", err)
	}
}

// A CLOSE ENDS A PROCESS THAT CARRIES THE CARD'S ID, though nothing recorded is its parent: a background shell of an
// earlier runner of the card. One carrying another card's id is left alone.
func TestCloseStopsAProcessWithTheCardsIDInItsEnvironment(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("StopCard reads the environment on Windows only")
	}
	oh := newOpenHarness(t, &fakeForge{})
	card := cardIn(t, oh.srv.st, t.TempDir())
	withID := func(id string) *exec.Cmd {
		cmd := exec.Command("ping", "-n", "60", "127.0.0.1")
		cmd.Env = append(os.Environ(), "ATRIUM_TASK_ID="+id)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd
	}
	stray := withID(card.ID)
	other := withID(card.ID + "-other")
	closeCall(t, oh, card.ID, map[string]any{"confirm": true})
	if !gone(stray.Process.Pid) {
		t.Error("the process with the card's id is still running")
	}
	if _, err := cardproc.StartTime(other.Process.Pid); err != nil {
		t.Errorf("a process of another card was stopped: %v", err)
	}
}

// The sweep marks a proc row freed once its process exited.
func TestSweepFreesAProcessThatExited(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	card := cardIn(t, oh.srv.st, t.TempDir())
	child := longChild(t)
	if rec := post(t, oh.h, "/v1/tasks/"+card.ID+"/own", map[string]any{"kind": "proc", "ref": strconv.Itoa(child.Process.Pid)}); rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	_ = child.Process.Kill()
	if !gone(child.Process.Pid) {
		t.Fatal("the child did not exit")
	}
	rep := sweepNow(t, oh)
	if len(rep.Freed) != 1 || rep.Freed[0].Kind != store.ResProc {
		t.Fatalf("freed %+v", rep.Freed)
	}
}

// A card owns only folders inside its own worktree (or the scratch folder), and not the worktree itself.
func TestOwnTakesADirOnlyInsideTheCardsWorktree(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	wt := t.TempDir()
	card := cardIn(t, oh.srv.st, wt)
	inside := filepath.Join(wt, "build")
	mkDir(t, inside)
	for _, c := range []struct {
		ref  string
		want int
	}{{inside, 201}, {wt, 400}, {t.TempDir(), 400}, {"relative", 400}} {
		if rec := post(t, oh.h, "/v1/tasks/"+card.ID+"/own", map[string]any{"kind": "dir", "ref": c.ref}); rec.Code != c.want {
			t.Errorf("%s: %d %s", c.ref, rec.Code, rec.Body.String())
		}
	}
	if rec := post(t, oh.h, "/v1/tasks/"+card.ID+"/own", map[string]any{"kind": "worktree", "ref": wt}); rec.Code != 400 {
		t.Errorf("a worktree by hand: %d", rec.Code)
	}
}

func TestParseRangeRefusesNonsense(t *testing.T) {
	for _, bad := range []string{"", "5", "100-200", "3000-2000", "1024-70000", "a-b"} {
		if _, err := cardproc.ParseRange(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	if r, err := cardproc.ParseRange(" 41000 - 41199 "); err != nil || r.Lo != 41000 || r.Hi != 41199 {
		t.Errorf("%v %v", r, err)
	}
}

// A CARD'S PARENT CHANGES BY ITS ROUTE: the new parent takes `spawned_by`, the old `report_to` goes, a card cannot nest
// under one it launched, and the change is an event on the card.
func TestChangeParentNestsRefusesACycleAndRecordsIt(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	st := oh.srv.st
	reg := func(name string) *store.Task {
		task, _, err := st.Register(store.Observed{WireName: name, Worktree: filepath.ToSlash(t.TempDir()), Runner: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	orch, hook, kid := reg("orch"), reg("hook"), reg("kid")
	if err := st.SetLauncher(kid.ID, hook.WireName, hook.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetReportTo(hook.ID, "orch"); err != nil {
		t.Fatal(err)
	}
	if rec := post(t, oh.h, "/v1/tasks/"+hook.ID+"/parent", map[string]any{"parent": hook.ID}); rec.Code != 409 {
		t.Fatalf("under itself: %d %s", rec.Code, rec.Body)
	}
	if rec := post(t, oh.h, "/v1/tasks/"+hook.ID+"/parent", map[string]any{"parent": kid.WireName}); rec.Code != 409 {
		t.Fatalf("under its own child: %d %s", rec.Code, rec.Body)
	}
	if rec := post(t, oh.h, "/v1/tasks/"+hook.ID+"/parent", map[string]any{"parent": "nobody"}); rec.Code != 404 {
		t.Fatalf("an unknown parent: %d %s", rec.Code, rec.Body)
	}
	if rec := post(t, oh.h, "/v1/tasks/"+hook.ID+"/parent", map[string]any{"parent": orch.WireName}); rec.Code != 200 {
		t.Fatalf("the change: %d %s", rec.Code, rec.Body)
	}
	got, _ := st.Get(hook.ID)
	if got.SpawnedByID != orch.ID || got.SpawnedBy != orch.WireName || st.ReportTo(hook.ID) != "" {
		t.Fatalf("after the change: %+v report_to %q", got, st.ReportTo(hook.ID))
	}
	evs, _ := st.Events(hook.ID, 50)
	found := false
	for _, e := range evs {
		found = found || (e.Kind == store.EventNotified && strings.Contains(string(e.Payload), ParentChanged))
	}
	if !found {
		t.Errorf("no parent-changed event: %+v", evs)
	}
	if rec := post(t, oh.h, "/v1/tasks/"+hook.ID+"/parent", map[string]any{"parent": ""}); rec.Code != 200 {
		t.Fatalf("the clear: %d %s", rec.Code, rec.Body)
	}
	if got, _ = st.Get(hook.ID); got.SpawnedByID != "" || got.SpawnedBy != store.HumanLauncher {
		t.Errorf("after the clear: %+v", got)
	}
	for _, top := range []string{"top", "atrium"} {
		if rec := post(t, oh.h, "/v1/tasks/"+kid.ID+"/parent", map[string]any{"parent": orch.WireName}); rec.Code != 200 {
			t.Fatalf("nest: %d %s", rec.Code, rec.Body)
		}
		if rec := post(t, oh.h, "/v1/tasks/"+kid.ID+"/parent", map[string]any{"parent": top}); rec.Code != 200 {
			t.Fatalf("%s: %d %s", top, rec.Code, rec.Body)
		}
		if got, _ = st.Get(kid.ID); got.SpawnedByID != "" || got.SpawnedBy != store.HumanLauncher {
			t.Errorf("after %s: %+v", top, got)
		}
	}
}

// A CARD LAUNCHED TOP-LEVEL NESTS UNDER ITS NEW PARENT: the tag that keeps it a top row goes with the change.
func TestChangeParentDropsTheTopLevelTag(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	st := oh.srv.st
	reg := func(name string) *store.Task {
		task, _, err := st.Register(store.Observed{WireName: name, Worktree: filepath.ToSlash(t.TempDir()), Runner: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	orch, kid := reg("orch"), reg("kid")
	if err := st.SetTags(kid.ID, []string{"atrium:top-level", "keep"}); err != nil {
		t.Fatal(err)
	}
	if rec := post(t, oh.h, "/v1/tasks/"+kid.ID+"/parent", map[string]any{"parent": orch.WireName}); rec.Code != 200 {
		t.Fatalf("the change: %d %s", rec.Code, rec.Body)
	}
	if got, _ := st.Get(kid.ID); strings.Join(got.Tags, ",") != "keep" {
		t.Errorf("tags after the change: %v", got.Tags)
	}
}

// A PARENT ON ANOTHER ROOM IS TAKEN BY ITS HANDLE, name@room, and recorded as `spawned_by` the way a cross-room
// launch records it. A handle naming this room still has to be a card here.
func TestChangeParentTakesAParentOnAnotherRoom(t *testing.T) {
	oh := newOpenHarness(t, &fakeForge{})
	oh.srv.Room = "sg3"
	st := oh.srv.st
	kid, _, err := st.Register(store.Observed{WireName: "kid", Worktree: filepath.ToSlash(t.TempDir()), Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := post(t, oh.h, "/v1/tasks/"+kid.ID+"/parent", map[string]any{"parent": "nobody@SG3"}); rec.Code != 404 {
		t.Fatalf("a handle on this room that is no card: %d %s", rec.Code, rec.Body)
	}
	orch := "orchestrator-sg4-control@sg4-control"
	if rec := post(t, oh.h, "/v1/tasks/"+kid.ID+"/parent", map[string]any{"parent": orch}); rec.Code != 200 {
		t.Fatalf("the change: %d %s", rec.Code, rec.Body)
	}
	if got, _ := st.Get(kid.ID); got.SpawnedBy != orch || got.SpawnedByID != "" {
		t.Fatalf("after the change: %+v", got)
	}
}

func TestProcPIDTakesOnlyAPidThatFitsWindows(t *testing.T) {
	if pid, err := procPID("4242"); err != nil || pid != 4242 {
		t.Fatalf("procPID(4242) = %d, %v", pid, err)
	}
	for _, bad := range []string{"", "x", "-5", "2147483648"} {
		if pid, err := procPID(bad); err == nil {
			t.Errorf("procPID(%q) = %d, want an error", bad, pid)
		}
	}
}
