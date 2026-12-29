//go:build integration

package cli

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRedirectLogsWritesTheLogFilesWhenStderrIsAPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	oldOut, oldErr, oldLog := os.Stdout, os.Stderr, log.Writer()
	os.Stderr = w
	defer func() {
		_ = os.Stdout.Close()
		_ = os.Stderr.Close()
		os.Stdout, os.Stderr = oldOut, oldErr
		log.SetOutput(oldLog)
		setStderrHandle(oldErr)
		_ = w.Close()
	}()

	dir := filepath.Join(t.TempDir(), "logs")
	if err := redirectLogs(dir, "room"); err != nil {
		t.Fatal(err)
	}
	log.Print("from the log package")
	_, _ = os.Stdout.WriteString("to stdout")
	got, _ := os.ReadFile(filepath.Join(dir, "room.err"))
	if !strings.Contains(string(got), "from the log package") {
		t.Errorf("room.err is %q", got)
	}
	if out, _ := os.ReadFile(filepath.Join(dir, "room.out")); !strings.HasSuffix(string(out), " start pid="+strconv.Itoa(os.Getpid())+"\nto stdout") {
		t.Errorf("room.out is %q", out)
	}
}

func TestRedirectLogsLeavesAFileStderrAlone(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "handed"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	oldErr := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = oldErr }()

	dir := filepath.Join(t.TempDir(), "logs")
	if err := redirectLogs(dir, "room"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("a stderr that was already a file was redirected anyway")
	}
}

func TestTheLogFlagsAnOlderLaunchPassesAreStillAccepted(t *testing.T) {
	for _, c := range [][]string{
		{"run", "--log-dir", "d", "--log-level", "warn"},
		{"room", "--log-dir", "d", "--log-level", "debug", "--detach"},
		{"ptyhost", "--state-dir", "s", "--log", "s/ptyhost.log", "--build", "b", "--log-level", "info"},
	} {
		cmd, rest, err := newRoot().Find(c)
		if err != nil || cmd.Name() != c[0] {
			t.Fatalf("%v: %v", c, err)
		}
		if err := cmd.ParseFlags(rest); err != nil || !cmd.Flags().Changed("log-level") {
			t.Errorf("%v: %v", c, err)
		}
	}
}
