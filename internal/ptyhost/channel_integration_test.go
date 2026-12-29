//go:build integration

package ptyhost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testguard"
)

func TestAddressIsAHashOfTheStateDir(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if again := Address(a); Address(a) != again || Address(a) == Address(b) {
		t.Fatalf("the address is not a stable, distinct function of the state dir: %s %s", Address(a), Address(b))
	}
	// The fixed prefix is cut first: the temp dir may itself sit under a folder named atrium.
	name := strings.TrimPrefix(strings.TrimPrefix(filepath.Base(Address(a)), "atrium-"), "ptyhost-")
	for _, part := range strings.Split(filepath.ToSlash(a), "/") {
		if len(part) > 3 && strings.Contains(strings.ToLower(name), strings.ToLower(part)) {
			t.Fatalf("the address %q reveals the path segment %q", name, part)
		}
	}
	if rel, err := filepath.Rel(".", a); err == nil && Address(a) != Address(filepath.Join(".", rel)) {
		t.Fatal("a relative spelling of the same dir got a different address")
	}
}

func TestStartRunsADetachedHostFromACopy(t *testing.T) {
	exe, err := testguard.BuiltAtrium()
	if err != nil {
		t.Fatal(err)
	}
	state, copies := t.TempDir(), t.TempDir()
	since := time.Now()
	p, err := Start(state, StartOptions{Exe: exe, CopyDir: copies,
		Build: "test-host", IdleExit: 8 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _, _ = p.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = p.Kill()
		<-done
	})
	t.Logf("started after %s", time.Since(since))
	c, err := DialTimeout(Address(state), 20*time.Second)
	if err != nil {
		data, _ := os.ReadFile(filepath.Join(state, "ptyhost.log"))
		t.Fatalf("dial: %v\nhost log:\n%s", err, data)
	}
	t.Logf("dialed after %s", time.Since(since))
	defer func() { _ = c.Close() }()
	pr, err := c.Hello("test-client", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("probed after %s, in a job: %v", time.Since(since), pr.InJob)
	if pr.Pid != p.Pid || pr.Pid == os.Getpid() || pr.Build != "test-host" {
		t.Fatalf("probe %+v, started pid %d", pr, p.Pid)
	}
	matches, _ := filepath.Glob(filepath.Join(copies, "atrium-pty*"))
	if len(matches) != 1 {
		t.Fatalf("the copy: %v", matches)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the started host did not exit when idle")
	}
}
