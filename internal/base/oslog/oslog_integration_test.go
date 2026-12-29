//go:build integration

package oslog

import (
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSetupWritesOneDayFileWithLevelsAndTailFilters(t *testing.T) {
	dir := t.TempDir()
	undo := Setup(dir, "room-sg4", "")
	Event("room", "start", 42, "boot", "launchd")
	log.Printf("[hub] up")
	log.Printf("[link] hub x: refused level=warn")
	slog.Debug("[link] not at info")
	undo()

	day := filepath.Join(dir, "room-sg4-"+time.Now().Format("2006-01-02")+".log")
	if _, err := os.Stat(day); err != nil {
		t.Fatalf("no day file: %v", err)
	}
	all, _ := Tail(dir, "", 0)
	if len(all) != 3 {
		t.Fatalf("lines = %q, want 3", all)
	}
	room, _ := Tail(dir, "room", 0)
	if len(room) != 1 || !strings.Contains(room[0], ` INFO [room] start pid=42 reason="boot" by="launchd" level=info`) {
		t.Fatalf("room lines = %q", room)
	}
	if last, _ := Tail(dir, "", 1); len(last) != 1 || !strings.HasSuffix(last[0], " WARN [link] hub x: refused level=warn") {
		t.Fatalf("last = %q", last)
	}
}

func TestDebugLevelKeepsDebugAndWarnLevelDropsInfo(t *testing.T) {
	dir := t.TempDir()
	undo := Setup(dir, "hub", "debug")
	slog.Debug("[x] fine", "n", 2)
	undo()
	t.Setenv(LevelEnv, "warn")
	undo = Setup(dir, "hub", "")
	log.Printf("[x] chatter")
	slog.Error("[x] broke")
	undo()

	all, _ := Tail(dir, "", 0)
	if len(all) != 2 || !strings.HasSuffix(all[0], " DEBUG [x] fine n=2") || !strings.HasSuffix(all[1], " ERROR [x] broke") {
		t.Fatalf("lines = %q", all)
	}
}

func TestDayFileRollsAtMidnightSplitsPastMaxAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 4, 23, 59, 0, 0, time.Local)
	for _, n := range []string{"hub-2026-11-20.log", "hub-2026-12-01.log", "room-a-2026-11-01.log", "atrium.log", "atrium.log.1"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := &dayFile{dir: dir, name: "hub", now: func() time.Time { return now }, max: 10, total: 30}
	d.write([]byte("12345678\n"))
	d.write([]byte("12345678\n"))
	now = now.Add(2 * time.Minute)
	d.write([]byte("next day\n"))
	d.close()

	var got []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		got = append(got, e.Name())
	}
	want := "atrium.log atrium.log.1 hub-2026-12-04.1.log hub-2026-12-04.log hub-2026-12-05.log room-a-2026-11-01.log"
	if strings.Join(got, " ") != want {
		t.Fatalf("files = %v, want %s", got, want)
	}
}

func TestAWriteThatCannotLandIsDropped(t *testing.T) {
	file := filepath.Join(t.TempDir(), "taken")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d := &dayFile{dir: file, name: "hub", now: time.Now, max: dayMax, total: totalMax}
	d.write([]byte("x\n"))
	if d.f != nil {
		t.Fatal("a file opened under a regular file")
	}
}

func TestAppendKeptMarksEachStartAndMovesABigFileAside(t *testing.T) {
	p := filepath.Join(t.TempDir(), "room.err")
	if err := os.WriteFile(p, []byte("panic: before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := AppendKept(p)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if b, _ := os.ReadFile(p); !strings.HasPrefix(string(b), "panic: before\n=== ") || !strings.Contains(string(b), " start pid=") {
		t.Fatalf("room.err = %q", b)
	}
	if err := os.Truncate(p, keptMax+1); err != nil {
		t.Fatal(err)
	}
	f, err = AppendKept(p)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if fi, err := os.Stat(p + ".1"); err != nil || fi.Size() != keptMax+1 {
		t.Fatalf("room.err.1: %v", err)
	}
	if fi, _ := os.Stat(p); fi.Size() > 100 {
		t.Fatalf("room.err kept %d bytes", fi.Size())
	}
}

func TestLevelReadsTheLevelFieldAndDefaultsToInfo(t *testing.T) {
	if Level("[a] x level=warn") != "warn" || Level("[a] plain") != "info" || Level("level=bogus") != "info" {
		t.Fatal("level parse")
	}
}

func TestAChildLogsAStartAndAnExitLineWithItsOpPidCodeAndMs(t *testing.T) {
	if _, err := Output(exec.Command(os.Args[0], "-test.run=^$", "child"), "quiet", false); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	undo := Setup(dir, "room-a", "")
	cmd := exec.Command(os.Args[0], "-test.run=^$", "child")
	_, err := Output(cmd, "t", false)
	_, bad := Output(exec.Command(os.Args[0], "-test.bogus"), "t", false)
	undo()
	if err != nil {
		t.Fatal(err)
	}
	var ee *exec.ExitError
	if !errors.As(bad, &ee) || !strings.Contains(string(ee.Stderr), "flag provided but not defined") {
		t.Fatalf("a failed child's stderr was not kept: %v", bad)
	}
	all, _ := Tail(dir, "proc", 0)
	pid := cmd.Process.Pid
	if len(all) != 4 || !strings.HasSuffix(all[0], fmt.Sprintf(`[proc] start exe=oslog.test op="child" pid=%d by=t`, pid)) ||
		!strings.Contains(all[1], fmt.Sprintf(`[proc] exit exe=oslog.test op="child" pid=%d code=0 ms=`, pid)) ||
		!strings.Contains(all[3], " code=2 ms=") {
		t.Fatalf("lines = %q", all)
	}
}

func TestTailReadsTheOldAtriumLogUntilADayFileExists(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "atrium.log.1"), []byte("2026/12/03 10:00:00 [hub] older\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "atrium.log"), []byte("2026/12/04 10:00:00 [room] newer\n"), 0o600)
	if got, _ := Tail(dir, "", 0); strings.Join(got, "|") != "2026/12/03 10:00:00 [hub] older|2026/12/04 10:00:00 [room] newer" {
		t.Fatalf("before a day file = %q", got)
	}
	undo := Setup(dir, "hub", "")
	log.Printf("[hub] new")
	undo()
	if got, _ := Tail(dir, "", 0); len(got) != 1 || !strings.HasSuffix(got[0], " INFO [hub] new") {
		t.Fatalf("after a day file = %q", got)
	}
}

func TestAStderrFileGetsEveryLineUnlessAppendKeptOpenedIt(t *testing.T) {
	old := os.Stderr
	defer func() { os.Stderr = old }()
	dir := t.TempDir()
	launchd, err := os.Create(filepath.Join(dir, "room.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = launchd.Close() }()
	os.Stderr = launchd
	undo := Setup(dir, "room-a", "")
	log.Printf("[link] attached to hub h")
	undo()
	if b, _ := os.ReadFile(launchd.Name()); !strings.Contains(string(b), "[link] attached to hub h") {
		t.Fatalf("a launchd or --detach stderr file lost its lines: %q", b)
	}

	errf, err := AppendKept(filepath.Join(dir, "room.err"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = errf.Close() }()
	os.Stderr = errf
	undo = Setup(dir, "room-a", "")
	log.Printf("[link] attached again")
	undo()
	if b, _ := os.ReadFile(errf.Name()); strings.Contains(string(b), "attached again") {
		t.Fatalf("room.err got a log line: %q", b)
	}
}
