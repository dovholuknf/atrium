//go:build integration && !windows

package cardproc

import (
	"bufio"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Report: pass 2 example 3, "StopTree on Linux and mac can leave children running and report success".
func TestReproStopTreeLeavesChild(t *testing.T) {
	// The child ignores SIGTERM, says its pid once it does, and becomes a sleep that still ignores it.
	cmd := exec.Command("sh", "-c", `sh -c 'trap "" TERM; echo $$; exec sleep 60' & wait`)
	OwnGroup(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	// Reaped, as the room reaps its runner, so StopTree sees the leader go.
	go func() { _ = cmd.Wait() }()
	started, err := StartTime(child)
	if err != nil {
		t.Fatal(err)
	}
	if err := StopTree(cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if left := WaitGone(map[int]string{child: started}, 5*time.Second); len(left) > 0 {
		t.Errorf("StopTree answered no error, but child %d still runs 5s later", child)
	}
}
