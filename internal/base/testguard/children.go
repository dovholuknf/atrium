package testguard

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/cardproc"
	"github.com/dovholuknf/atrium/internal/base/testwait"
)

// Children is every running process under this one, pid to start time.
func Children() map[int]string {
	self := os.Getpid()
	tree := cardproc.Tree(self)
	delete(tree, self)
	for pid := range tree {
		if zombie(pid) {
			delete(tree, pid)
		}
	}
	return tree
}

// NoLeftovers fails t when a process started during t still runs after t's other cleanups, and stops it. Call it
// before anything that starts one, so its cleanup runs last. On sg3 a test's pty hosts piled up to hundreds.
func NoLeftovers(t testing.TB) {
	t.Helper()
	before := Children()
	t.Cleanup(func() {
		if left := Leftovers(before, 5*time.Second); len(left) > 0 {
			t.Errorf("processes this test started outlived it, now stopped: %s", left)
		}
	})
}

// Leftovers waits up to within for every child not in before to exit, stops the ones that did not, and describes
// them. Empty when none was left.
func Leftovers(before map[int]string, within time.Duration) string {
	var left []int
	testwait.Poll(within, func() bool {
		left = left[:0]
		for pid, at := range Children() {
			if before[pid] != at {
				left = append(left, pid)
			}
		}
		return len(left) == 0
	})
	if len(left) == 0 {
		return ""
	}
	sort.Ints(left)
	var out []string
	for _, pid := range left {
		out = append(out, describe(pid))
	}
	for _, pid := range left {
		_ = cardproc.StopTree(pid)
	}
	return strings.Join(out, ", ")
}

func describe(pid int) string {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(raw) == 0 {
		return strconv.Itoa(pid)
	}
	cmd := strings.TrimSpace(strings.ReplaceAll(string(raw), "\x00", " "))
	if len(cmd) > 200 {
		cmd = cmd[:200]
	}
	return fmt.Sprintf("%d (%s)", pid, cmd)
}

// zombie is a child that exited and was never waited for, which still has a pid and a start time on Linux.
func zombie(pid int) bool {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(raw)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return false
	}
	f := strings.Fields(s[i+1:])
	return len(f) > 0 && f[0] == "Z"
}
