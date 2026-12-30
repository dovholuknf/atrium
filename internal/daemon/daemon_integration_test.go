//go:build integration

package daemon

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testdiag"
	"github.com/dovholuknf/atrium/internal/base/testwait"
)

// freePort asks the OS for a port nobody is using, so tests never collide with
// a real daemon.
func freePort(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

func noteEnd(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Logf("run ended: %v", err)
	}
}

func startDaemon(t *testing.T) (*Daemon, *safeBuf, context.CancelFunc, chan error) {
	t.Helper()
	return startDaemonWith(t, nil)
}

// closeAtCleanup closes d when the test ends and waits until its database files can be deleted, so the temp dir's
// own cleanup, which runs after this one, can remove them. Every helper that makes a daemon on a temp dir uses it.
//
// Closing is not enough on Windows. A connection a goroutine was still using when the store closed is let go only
// when its query ends, and until then the file cannot be deleted.
func closeAtCleanup(t testing.TB, d *Daemon) {
	t.Helper()
	t.Cleanup(func() {
		// Before the close, while whatever the test was waiting on is still there to see.
		if t.Failed() {
			testdiag.Dump(t, "the test failed")
		}
		// A runner is out of the supervisor before its exit is filed, so a runner that has left is not a store that
		// is quiet. Closing under that write holds the file until its fsync returns, which on a slow disk is long.
		exited := make(chan struct{})
		go func() { d.exits.Wait(); d.activity.Wait(); close(exited) }()
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			t.Logf("LEAK %s: a runner was still running or filing its exit 10s after the test ended", t.Name())
		}
		_ = d.Close()
		releaseDB(t, filepath.FromSlash(d.opts.DBPath))
		releaseDir(t, filepath.Dir(filepath.FromSlash(d.opts.DBPath)))
	})
}

// listLeft logs every file under dir, so a temp dir that will not delete names what is in it.
func listLeft(t testing.TB, dir string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err == nil && p != dir {
			t.Logf("left in %s at cleanup: %s", dir, p)
		}
		return nil
	})
}

// releaseDir deletes dir and all it holds as soon as nothing holds a file in it. The room's own files, such as
// .atrium/mcp.json, can be held a moment on Windows by a scanner or a handle still closing, and the temp dir's cleanup
// deletes once and fails the test on the first refusal.
func releaseDir(t testing.TB, dir string) {
	t.Helper()
	var err error
	if !testwait.PollEvery(50*time.Millisecond, 10*time.Second, func() bool {
		err = os.RemoveAll(dir)
		return err == nil
	}) {
		t.Errorf("%s is still held 10s after the daemon closed: %v", dir, err)
		listLeft(t, dir)
		testdiag.Dump(t, "the daemon's dir is still held after the daemon closed")
	}
}

// releaseDB waits until the database at path and its WAL files are gone, deleting each as soon as nothing holds it.
func releaseDB(t testing.TB, path string) {
	t.Helper()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		var err error
		if !testwait.PollEvery(50*time.Millisecond, 10*time.Second, func() bool {
			err = os.Remove(p)
			return err == nil || os.IsNotExist(err)
		}) {
			t.Errorf("%s is still held 10s after the daemon closed: %v", p, err)
			testdiag.Dump(t, filepath.Base(p)+" is still held after the daemon closed")
		}
	}
}

// runAtCleanup runs d until the test ends, then cancels it and waits for Run to return, so nothing Run started is
// still writing when the store closes. It is registered after closeAtCleanup and so runs before it.
func runAtCleanup(t *testing.T, d *Daemon) (context.CancelFunc, chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		errCh <- d.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Errorf("the daemon's Run had not returned 30s after it was cancelled")
			testdiag.Dump(t, "Run had not returned 30s after it was cancelled")
		}
	})
	return cancel, errCh
}

// Ctrl-C has to say what it is doing. Several seconds of silence while long
// polls drain reads as a hang, which is the whole complaint this addresses.
func TestShutdownIsNarrated(t *testing.T) {
	d, logs, cancel, errCh := startDaemon(t)

	if got := logs.String(); !strings.Contains(got, "ready. ctrl-c to stop") {
		t.Errorf("startup did not announce readiness:\n%s", got)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("clean shutdown returned an error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not stop")
	}

	out := logs.String()
	for _, want := range []string{
		"interrupt received, shutting down",
		"closing agent listener",
		"agent listener closed",
		"closing board listener",
		"board listener closed",
		"state is on disk at",
		"stopped in",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("shutdown log missing %q. full output:\n%s", want, out)
		}
	}
	// A clean stop is not a store failure. The address file used to be removed
	// after the store closed, and reading its setting then halted the store.
	if strings.Contains(out, "HALTED") {
		t.Errorf("a clean shutdown halted the store. full output:\n%s", out)
	}
	_ = d
}

// Shutting down must not hang waiting for a long poll to expire.
func TestShutdownIsPrompt(t *testing.T) {
	_, _, cancel, errCh := startDaemon(t)

	start := time.Now()
	cancel()
	select {
	case err := <-errCh:
		noteEnd(t, err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not stop")
	}
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Errorf("shutdown took %s, which is long enough to look broken", elapsed)
	}
}

// An open browser tab holds an SSE stream, and Shutdown waits for in-flight
// requests. Without releasing subscribers first, one tab makes every shutdown
// sit out the full grace period.
func TestShutdownWithAnOpenEventStream(t *testing.T) {
	d, _, cancel, errCh := startDaemon(t)

	streamed := make(chan struct{})
	heard := make(chan struct{})
	go func() {
		resp, err := http.Get("http://" + d.opts.HumanAddr + "/v1/events")
		if err != nil {
			close(streamed)
			return
		}
		defer resp.Body.Close()
		close(streamed)
		br := bufio.NewReader(resp.Body)
		if _, err := br.ReadString('\n'); err == nil {
			close(heard)
		}
		// Hold the stream open exactly as a browser would.
		_, _ = io.Copy(io.Discard, br)
	}()

	select {
	case <-streamed:
	case <-time.After(5 * time.Second):
		t.Fatal("event stream never opened")
	}
	testwait.EventuallyHTTP(t, 5*time.Second, "the event stream to subscribe", func() bool {
		d.ap.Broadcast("ping", nil)
		select {
		case <-heard:
			return true
		default:
			return false
		}
	})

	start := time.Now()
	cancel()
	select {
	case err := <-errCh:
		noteEnd(t, err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not stop with a stream attached")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("an open event stream held shutdown for %s", elapsed)
	}
}

// A database that cannot be opened is tier one: refuse to start rather than
// run without durable state.
func TestRefusesToStartOnBadDatabase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// A directory where the file should be makes the open fail.
	_, err := testNew(Options{
		AgentAddr: freePort(t),
		HumanAddr: freePort(t),
		DBPath:    filepath.ToSlash(dir),
	})
	if err == nil {
		t.Fatal("daemon started with an unusable database")
	}
}
