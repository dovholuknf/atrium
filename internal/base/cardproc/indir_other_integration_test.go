//go:build integration && !windows

package cardproc

import (
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestInDirFindsAProcessThatLeftItsParentInsideTheDir(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("sleep", "300")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	found := InDir(dir)
	if _, ok := found[cmd.Process.Pid]; !ok {
		t.Fatalf("InDir missed %d", cmd.Process.Pid)
	}
	_ = cmd.Process.Kill()
	if left := WaitGone(found, 5*time.Second); len(left) > 0 {
		t.Fatalf("still running: %v", left)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("sleep outlived the kill")
	}
	if len(InDir(dir)) != 0 {
		t.Errorf("still found: %v", InDir(dir))
	}
}
