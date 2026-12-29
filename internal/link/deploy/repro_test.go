package deploy

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/link/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reproSettings struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *reproSettings) HubSetting(n string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[n], nil
}

func (s *reproSettings) SetHubSetting(n, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[n] = v
	return nil
}

// slowRoomCaller answers every room at once except `slow`, whose hold call waits for release.
type slowRoomCaller struct {
	slow    string
	entered chan struct{}
	release chan struct{}
}

func (c *slowRoomCaller) Ask(ctx context.Context, method, path, room string, body, out any) error {
	if room == c.slow && method == http.MethodPost {
		close(c.entered)
		<-c.release
	}
	return nil
}
func (c *slowRoomCaller) ResolvePeer(context.Context, string, string) (string, string, error) {
	return "id", "owner", nil
}
func (c *slowRoomCaller) ResolveCard(context.Context, string, string) (string, string, string, error) {
	return "", "", "", nil
}
func (c *slowRoomCaller) Relay(context.Context, string, wire.RelayRequest) wire.RelayAnswer {
	return wire.RelayAnswer{}
}
func (c *slowRoomCaller) DeliverAs(context.Context, string, string, string, string, string, string, bool, bool) wire.RelayAnswer {
	return wire.RelayAnswer{}
}
func (c *slowRoomCaller) LaunchOnRoom(context.Context, ctl.LaunchInput, string, string, string, string, string, string) (ctl.LaunchOutput, error) {
	return ctl.LaunchOutput{}, nil
}
func (c *slowRoomCaller) Audit(string, string, string) {}

// Quality audit, pass 2 bug 17: one slow room does not stop a deploy start on another room.
func TestReproASlowRoomDoesNotBlockDeploysOnOtherRooms(t *testing.T) {
	caller := &slowRoomCaller{slow: "sg3", entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() { close(caller.release) })
	st := &reproSettings{m: map[string]string{}}
	c := &MCP{Caller: caller, Settings: func() Settings { return st }, Mu: &sync.Mutex{}}
	req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: http.Header{
		"X-Atrium-Agent": {"owner"}, "X-Atrium-Room": {"sg3"}}}}
	start := func(room string) <-chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _, _ = c.deployStart(context.Background(), req, DeployInput{}, DeployOutput{Room: room, Owner: "owner"})
		}()
		return done
	}
	start("sg3")
	select {
	case <-caller.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the slow room was never asked")
	}
	select {
	case <-start("sg4"):
	case <-time.After(2 * time.Second):
		t.Fatal("a deploy start on sg4 waits for the call to sg3")
	}
}

func TestTwoDeploysOnOneRoomSerializeAcrossMCPs(t *testing.T) {
	caller := &slowRoomCaller{slow: "sg3", entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(caller.release) })
	t.Cleanup(release)
	st := &reproSettings{m: map[string]string{}}
	mu := &sync.Mutex{}
	newMCP := func() *MCP { return &MCP{Caller: caller, Settings: func() Settings { return st }, Mu: mu} }
	req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: http.Header{
		"X-Atrium-Agent": {"owner"}, "X-Atrium-Room": {"sg3"}}}}
	first := make(chan struct{})
	go func() {
		defer close(first)
		_, _, _ = newMCP().deployStart(context.Background(), req, DeployInput{}, DeployOutput{Room: "sg3", Owner: "owner"})
	}()
	select {
	case <-caller.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the slow room was never asked")
	}
	if newMCP().roomLock("SG3").TryLock() {
		t.Fatal("a deploy start on sg3 does not hold the room's lock")
	}
	second := make(chan struct{})
	go func() {
		defer close(second)
		_, _, _ = newMCP().deployStatus(context.Background(), DeployOutput{Room: "SG3"})
	}()
	select {
	case <-second:
		t.Fatal("a second call on sg3 ran beside the first")
	case <-time.After(3 * time.Millisecond):
	}
	release()
	for _, done := range []chan struct{}{first, second} {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("a call on sg3 never finished")
		}
	}
}
