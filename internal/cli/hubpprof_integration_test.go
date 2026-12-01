//go:build integration

package cli

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

// r-031: the hub's loopback board answered /debug/pprof/ with the room picker, so a slow hub could not be profiled.
func TestTheHubsLoopbackBoardServesAHeapProfile(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "pick a room first", http.StatusConflict)
	})
	srv := &http.Server{Handler: hubBoardHandler(ln.Addr().String(), proxy, ln)}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	get := func(path string) (int, string) {
		resp, err := http.Get("http://" + ln.Addr().String() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := get("/debug/pprof/heap?debug=1"); code != http.StatusOK || !strings.Contains(body, "heap profile:") {
		t.Fatalf("the hub's loopback board did not serve a heap profile: %d %.200q", code, body)
	}
	if code, body := get("/v1/cards"); code != http.StatusConflict || !strings.Contains(body, "pick a room first") {
		t.Fatalf("everything else stopped reaching the proxy: %d %.200q", code, body)
	}
}
