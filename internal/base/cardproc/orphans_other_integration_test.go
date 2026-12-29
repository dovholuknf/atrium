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

// orphanGroup starts a group whose leader is killed and reaped, and answers the leader's pid, the pid of its child that
// ignores SIGTERM, and that child's start time.
func orphanGroup(t *testing.T) (int, int, string) {
	t.Helper()
	cmd := exec.Command("sh", "-c", `sh -c 'trap "" TERM; echo $$; exec sleep 60' & wait`)
	OwnGroup(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	root := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-root, syscall.SIGKILL) })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	started, err := StartTime(child)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	return root, child, started
}

func TestStopOrphansEndsTheGroupOfAReapedLeader(t *testing.T) {
	root, child, started := orphanGroup(t)
	if got := StopOrphans(root, ""); got[child] != started {
		t.Errorf("StopOrphans answered %v, want child %d started %s", got, child, started)
	}
	if left := WaitGone(map[int]string{child: started}, 5*time.Second); len(left) > 0 {
		t.Errorf("child %d still runs", child)
	}
}

func TestStopTreeEndsTheGroupOfAReapedLeader(t *testing.T) {
	root, child, started := orphanGroup(t)
	if err := StopTree(root); err != nil {
		t.Fatal(err)
	}
	if left := WaitGone(map[int]string{child: started}, 5*time.Second); len(left) > 0 {
		t.Errorf("child %d still runs", child)
	}
}

func TestStopOrphansLeavesAPidThatLedNoGroup(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if got := StopOrphans(pid, ""); len(got) > 0 {
		t.Errorf("StopOrphans of a running pid answered %v", got)
	}
	// Reaped by this SIGKILL and nothing earlier, or StopOrphans ended it.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || ws.Signal() != syscall.SIGKILL {
		t.Errorf("StopOrphans ended a running pid: %v", cmd.ProcessState)
	}
	for _, p := range []int{pid, 1, 0, -1} {
		if got := StopOrphans(p, ""); len(got) > 0 {
			t.Errorf("StopOrphans(%d) answered %v, want nothing", p, got)
		}
	}
}

// A pid that runs again as someone else's group leader is not an orphan's root.
func TestStopOrphansLeavesARunningLeader(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	OwnGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if got := StopOrphans(cmd.Process.Pid, ""); len(got) > 0 {
		t.Errorf("StopOrphans of a running leader answered %v", got)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || ws.Signal() != syscall.SIGKILL {
		t.Errorf("StopOrphans ended a running leader: %v", cmd.ProcessState)
	}
}
