package zitictx

import (
	"bytes"
	"errors"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openziti/sdk-golang/ziti"
)

type fakeCtx struct {
	ziti.Context
	closed atomic.Int32
	reauth atomic.Int32
}

func (f *fakeCtx) Close()                { f.closed.Add(1) }
func (f *fakeCtx) Reauthenticate() error { f.reauth.Add(1); return nil }

func fakeSDK(t *testing.T) *[]*fakeCtx {
	t.Helper()
	var built []*fakeCtx
	restore := SetSDK(
		func(string) (*ziti.Config, error) { return &ziti.Config{}, nil },
		func(*ziti.Config) (ziti.Context, error) {
			f := &fakeCtx{}
			built = append(built, f)
			return f, nil
		})
	t.Cleanup(func() { CloseAll(); restore() })
	return &built
}

func TestSharedFileBuildsOncePerIdentityFile(t *testing.T) {
	built := fakeSDK(t)
	for i := 0; i < 5; i++ {
		if _, err := SharedFile("test", "a.json"); err != nil {
			t.Fatal(err)
		}
	}
	if len(*built) != 1 || Live() != 1 {
		t.Fatalf("built %d, live %d, want 1 and 1", len(*built), Live())
	}
	if _, err := SharedFile("test", "b.json"); err != nil {
		t.Fatal(err)
	}
	if len(*built) != 2 || Live() != 2 {
		t.Fatalf("built %d, live %d, want 2 and 2", len(*built), Live())
	}
}

func TestConcurrentFirstCallersBuildOneContext(t *testing.T) {
	var built atomic.Int32
	gate := make(chan struct{})
	restore := SetSDK(
		func(string) (*ziti.Config, error) { return &ziti.Config{}, nil },
		func(*ziti.Config) (ziti.Context, error) {
			built.Add(1)
			<-gate
			return &fakeCtx{}, nil
		})
	t.Cleanup(func() { CloseAll(); restore() })
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := SharedFile("test", "a.json"); err != nil {
				t.Error(err)
			}
		}()
	}
	deadline := time.After(5 * time.Second)
	for built.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("no build started")
		default:
			runtime.Gosched()
		}
	}
	for i := 0; i < 100; i++ {
		runtime.Gosched()
	}
	close(gate)
	wg.Wait()
	if built.Load() != 1 || Live() != 1 {
		t.Fatalf("built %d, live %d, want 1 and 1", built.Load(), Live())
	}
}

func TestSharedHandleCloseKeepsTheContext(t *testing.T) {
	built := fakeSDK(t)
	h, _ := SharedFile("test", "a.json")
	h.Close()
	h.Close()
	if Live() != 1 || (*built)[0].closed.Load() != 0 {
		t.Fatalf("live %d, closed %d, want 1 and 0", Live(), (*built)[0].closed.Load())
	}
}

func TestReloginReauthenticatesWithoutBuilding(t *testing.T) {
	built := fakeSDK(t)
	h, _ := SharedFile("test", "a.json")
	if err := h.(interface{ Relogin() error }).Relogin(); err != nil {
		t.Fatal(err)
	}
	if err := Relogin("a.json"); err != nil {
		t.Fatal(err)
	}
	if len(*built) != 1 || (*built)[0].reauth.Load() != 2 {
		t.Fatalf("built %d, reauth %d, want 1 and 2", len(*built), (*built)[0].reauth.Load())
	}
}

func TestReloginOfAnIdentityNeverBuiltBuildsNothing(t *testing.T) {
	built := fakeSDK(t)
	if err := Relogin("a.json"); err != nil || len(*built) != 0 {
		t.Fatalf("err %v, built %d", err, len(*built))
	}
}

func TestNewRefusesASecondContextForOneKey(t *testing.T) {
	built := fakeSDK(t)
	if _, err := New("test", "k", &ziti.Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := New("test", "k", &ziti.Config{}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("got %v, want ErrDuplicate", err)
	}
	if Live() != 1 || len(*built) != 1 {
		t.Fatalf("live %d, built %d, want 1 and 1", Live(), len(*built))
	}
}

func TestCloseAllClosesAndFreesTheKey(t *testing.T) {
	built := fakeSDK(t)
	if _, err := SharedFile("test", "a.json"); err != nil {
		t.Fatal(err)
	}
	CloseAll()
	if Live() != 0 || (*built)[0].closed.Load() != 1 {
		t.Fatalf("live %d closed %d", Live(), (*built)[0].closed.Load())
	}
}

func TestSharedFileRaceSharesQuietly(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	var arrived sync.WaitGroup
	arrived.Add(2)
	restore := SetSDK(
		func(string) (*ziti.Config, error) { return &ziti.Config{}, nil },
		func(*ziti.Config) (ziti.Context, error) {
			arrived.Done()
			arrived.Wait()
			return &fakeCtx{}, nil
		})
	t.Cleanup(func() { CloseAll(); restore() })
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := SharedFile("link", "a.json"); err != nil {
			t.Error(err)
		}
	}()
	go func() {
		defer wg.Done()
		if _, err := build("native", keyOf("a.json"), &ziti.Config{}); err != nil && !errors.Is(err, ErrDuplicate) {
			t.Error(err)
		}
	}()
	wg.Wait()
	if Live() != 1 || strings.Contains(buf.String(), "BUG") {
		t.Fatalf("live %d, log %q, want 1 and no BUG", Live(), buf.String())
	}
}
