//go:build integration

package link

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func themeRoom(themes string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/themes" {
			fmt.Fprintf(w, `{"themes":[%s],"slots":["black"]}`, themes)
			return
		}
		fmt.Fprint(w, `{}`)
	})
}

func TestBroughtThemesSurviveARoomThatSortsFirst(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub(Timings{Beat: 200 * time.Millisecond, Silence: 2 * time.Second, Warm: 2})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	defer func() { _ = ln.Close() }()
	go func() { _ = hub.Serve(ctx, ln) }()
	join := func(name string, h http.Handler) {
		r := &Room{Name: name, Dial: plain{addr: ln.Addr().String()}, Handler: h,
			T: Timings{Beat: 200 * time.Millisecond, Warm: 2, Backoff: 50 * time.Millisecond}}
		go func() { _ = r.Run(ctx) }()
		waitFor(t, 5*time.Second, func() bool { return hub.Has(name) })
	}
	front := httptest.NewServer(NewProxy(hub, nil, "", nil))
	defer front.Close()

	names := func() map[string]bool {
		res, err := http.Get(front.URL + "/v1/themes")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body struct {
			Themes []struct{ Name string } `json:"themes"`
		}
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, th := range body.Themes {
			got[th.Name] = true
		}
		return got
	}

	join("claude-sg4", themeRoom(`{"name":"clint-test"}`))
	if !names()["clint-test"] {
		t.Fatal("the brought theme is missing before any room joined")
	}
	join("agentsvm", themeRoom(`{"name":"vm-only"}`))
	got := names()
	if !got["clint-test"] {
		t.Errorf("a room sorting first took the brought theme away: %v", got)
	}
	if !got["vm-only"] {
		t.Errorf("the new room's theme is not merged: %v", got)
	}
	if first := (&Proxy{hub: hub}).firstRoom(); first != "claude-sg4" {
		t.Errorf("the borrowed room changed to %q when a room joined", first)
	}
}
