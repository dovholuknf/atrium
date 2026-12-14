package testguard

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestWholeRunIsAnyRunThatNamesNoTest(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"ptyhost", "--state-dir", "/s"}, true},
		{[]string{"hook", "--event", "tool-start"}, true},
		{[]string{"-test.v", "-test.count=1"}, true},
		{[]string{"-test.run=^TestHelper$"}, false},
		{[]string{"-test.run", "TestHelper"}, false},
		{[]string{"--test.run=x"}, false},
		{[]string{"-test.run=^$"}, false},
		{[]string{"-test.list", "."}, false},
		{[]string{"-test.runner=x"}, true},
	} {
		if got := WholeRun(c.args); got != c.want {
			t.Errorf("WholeRun(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

func TestRefusedChildFailsTheParentRun(t *testing.T) {
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestRefusedChildHelper$")
	child.Env = append(os.Environ(), marker+"="+dir)
	out, err := child.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "refused to run a test binary as Atrium") {
		t.Fatalf("child error %v, output %s", err, out)
	}
	if got := Result(dir, 0); got != 1 {
		t.Fatalf("parent status = %d, want 1", got)
	}
}

func TestRefusedChildHelper(t *testing.T) {
	if os.Getenv(marker) == "" {
		return
	}
	os.Args = []string{os.Args[0], "ptyhost"}
	Scrub()
	t.Fatal("Scrub accepted the Atrium subcommand")
}
