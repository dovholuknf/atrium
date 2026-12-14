//go:build integration && windows

package cli

import (
	"errors"
	flagpkg "flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func denyList(t *testing.T, dir string) {
	t.Helper()
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	who := "*" + u.User.Sid.String()
	if out, err := exec.Command("icacls", dir, "/deny", who+":(RD)").CombinedOutput(); err != nil {
		t.Fatalf("icacls /deny: %v %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("icacls", dir, "/remove:d", who).CombinedOutput(); err != nil {
			t.Errorf("icacls /remove:d: %v %s", err, out)
		}
	})
}

func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v %s", err, out)
	}
}

func TestAllowedSwapExeUnderAFolderThisUserCannotList(t *testing.T) {
	mid := filepath.Join(t.TempDir(), "mid")
	home, inst, elsewhere := filepath.Join(mid, "home"), filepath.Join(mid, "inst"), filepath.Join(mid, "elsewhere")
	for _, d := range []string{home, inst, elsewhere} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ok := filepath.Join(home, "atrium.new.exe")
	writeFile(t, ok, "x")
	writeFile(t, filepath.Join(inst, "atrium-zrok.new.exe"), "x")
	writeFile(t, filepath.Join(elsewhere, "atrium.new.exe"), "x")
	wants := map[string]string{}
	for _, p := range []string{ok, filepath.Join(inst, "atrium-zrok.new.exe")} {
		w, err := filepath.EvalSymlinks(p) // long form, resolved before the folder is unlistable
		if errors.Is(err, os.ErrPermission) {
			w, err = p, nil // an ancestor this user cannot list: t.TempDir is already the long form
		}
		if err != nil {
			t.Fatal(err)
		}
		wants[p] = w
	}
	denyList(t, mid)
	dirs := []string{home, inst}

	for p, want := range wants {
		got, err := allowedSwapExe(p, dirs)
		if err != nil {
			t.Errorf("%s refused under an unlistable folder: %v", p, err)
		} else if !strings.EqualFold(got, want) {
			t.Errorf("%s resolved to %s, want %s", p, got, want)
		}
	}
	if _, err := allowedSwapExe(filepath.Join(elsewhere, "atrium.new.exe"), dirs); err == nil {
		t.Error("a build outside home and the install dir allowed under an unlistable folder")
	}
}

func TestAllowedSwapExeRefusesAJunctionOutOfHome(t *testing.T) {
	home, elsewhere := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(elsewhere, "atrium.new.exe"), 0o700); err != nil {
		t.Fatal(err)
	}
	junction(t, filepath.Join(home, "atrium.new.exe"), filepath.Join(elsewhere, "atrium.new.exe"))
	writeFile(t, filepath.Join(elsewhere, "atrium-zrok.new.exe"), "x")
	escapes := []string{filepath.Join(home, "atrium.new.exe")}
	if os.Symlink(filepath.Join(elsewhere, "atrium-zrok.new.exe"), filepath.Join(home, "atrium-zrok.new.exe")) == nil {
		escapes = append(escapes, filepath.Join(home, "atrium-zrok.new.exe"))
	}
	for _, p := range escapes {
		if _, err := allowedSwapExe(p, []string{home}); err == nil {
			t.Errorf("%s allowed through a link out of home", p)
		}
	}

	inst := filepath.Join(t.TempDir(), "inst")
	junction(t, inst, elsewhere)
	if _, err := os.Stat(filepath.Join(inst, "atrium-zrok.new.exe")); err != nil {
		t.Skipf("this process may not follow a junction (redirection guard): %v", err)
	}
	if _, err := allowedSwapExe(escapes[0], []string{home}); err == nil || !strings.Contains(err.Error(), "not in the home folder") {
		t.Errorf("a junction out of home refused for the wrong reason: %v", err)
	}
	if _, err := allowedSwapExe(filepath.Join(inst, "atrium-zrok.new.exe"), []string{inst}); err != nil {
		t.Errorf("an install dir reached through a junction refused: %v", err)
	}
}

// A room detach started through WMI runs under cmd's `>>`, which holds room.log for reading only. Each generation
// restarts into the next as sg4 does: the room spawns its restarter, exits, and the restarter starts the next room
// under cmd into room.log. Two restarts in a row is the case that failed. cmd is started directly, since WMI is
// refused to some users and the share mode is cmd's.
func TestRestartIntoTwiceFromARoomUnderCmd(t *testing.T) {
	dir := t.TempDir()
	roomLog, chain := filepath.Join(dir, "room.log"), filepath.Join(dir, "chain.txt")
	t.Cleanup(func() {
		for _, line := range strings.Split(readChain(chain), "\n") {
			if f := strings.Fields(line); len(f) == 3 && f[0] == "PID" {
				if pid, err := strconv.Atoi(f[2]); err == nil {
					if p, err := os.FindProcess(pid); err == nil {
						_ = p.Kill()
					}
				}
			}
		}
	})
	if err := startUnderCmd(chainArgs("room", dir, 1, 0), roomLog, cmdLog(dir, 1)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(120 * time.Second)
	for {
		got := readChain(chain)
		if strings.Contains(got, "FAIL") {
			t.Fatalf("the chain failed:\n%s\nroom.log:\n%s", got, readChain(roomLog))
		}
		if strings.Contains(got, "UP 3") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("room 3 never came up:\n%s\nroom.log:\n%s\nrestart.log:\n%s\ncmd 2:\n%s\ncmd 3:\n%s", got, readChain(roomLog), readChain(filepath.Join(dir, restartLogName)), readChain(cmdLog(dir, 2)), readChain(cmdLog(dir, 3)))
		}
		time.Sleep(100 * time.Millisecond) // wait: poll the chain file, which the detached helpers write
	}
	log := readChain(roomLog)
	for _, want := range []string{"room 1 up", "room 2 up", "room 3 up"} {
		if !strings.Contains(log, want) {
			t.Errorf("room.log lacks %q:\n%s", want, log)
		}
	}
}

func chainArgs(role, dir string, gen, old int) []string {
	return []string{"-test.run=^TestRestartChainHelper$", role, dir, strconv.Itoa(gen), strconv.Itoa(old)}
}

// cmdLog is where cmd's own complaint goes when it cannot open the redirect, which it prints to a console nobody sees.
func cmdLog(dir string, gen int) string { return filepath.Join(dir, "cmd"+strconv.Itoa(gen)+".log") }

// CREATE_NO_WINDOW, a hidden console like the one WMI gives: a cmd with DETACHED_PROCESS drops its redirect.
func startUnderCmd(args []string, log, errLog string) error {
	line := `"` + os.Args[0] + `"`
	for _, a := range args {
		line += " " + syscall.EscapeArg(a)
	}
	c := exec.Command("cmd.exe")
	if f, err := os.OpenFile(errLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		defer f.Close()
		c.Stdout, c.Stderr = f, f
	}
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x08000000,
		CmdLine: `cmd.exe /c "` + line + ` >> "` + log + `" 2>&1"`}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

func readChain(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

func TestRestartChainHelper(t *testing.T) {
	a := flagpkg.Args()
	if len(a) != 4 {
		t.Skip("started by TestRestartIntoTwiceFromARoomUnderCmd")
	}
	role, dir := a[0], a[1]
	gen, _ := strconv.Atoi(a[2])
	old, _ := strconv.Atoi(a[3])
	note := func(format string, args ...any) {
		f, err := os.OpenFile(filepath.Join(dir, "chain.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, format+"\n", args...)
			_ = f.Close()
		}
	}
	note("PID %s %d", role, os.Getpid())
	switch role {
	case "room":
		fmt.Fprintf(os.Stderr, "room %d up\n", gen)
		if gen == 3 {
			note("UP 3")
			return
		}
		p, err := startDetached(os.Args[0], chainArgs("restarter", dir, gen+1, os.Getpid()), restarterLog(dir))
		if err != nil {
			note("FAIL room %d could not start its restarter: %v", gen, err)
			return
		}
		_ = p.Release()
	case "restarter":
		for deadline := time.Now().Add(30 * time.Second); pidAlive(old); {
			if time.Now().After(deadline) {
				note("FAIL room %d never exited", gen-1)
				return
			}
			time.Sleep(50 * time.Millisecond) // wait: poll for the old room to exit, as the restarter does
		}
		// the old room's cmd lets go of room.log a moment after the room exits, and a cmd that cannot open its `>>`
		// runs nothing
		roomLog := filepath.Join(dir, "room.log")
		freed := time.Now()
		for !canAppend(roomLog) && time.Since(freed) < 20*time.Second {
			time.Sleep(50 * time.Millisecond) // wait: poll until the old cmd releases room.log
		}
		note("restarter %d: old room gone, room.log writable after %v", gen, time.Since(freed).Round(time.Millisecond))
		if err := startUnderCmd(chainArgs("room", dir, gen, 0), roomLog, cmdLog(dir, gen)); err != nil {
			note("FAIL restarter %d could not start room %d: %v", gen, gen, err)
		} else {
			note("restarter %d: cmd for room %d started", gen, gen)
		}
	}
	// The outer test owns cleanup because each successor waits for its helper parent to exit.
	os.Exit(0)
}
