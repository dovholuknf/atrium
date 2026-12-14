//go:build integration

package apilog

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lines(t *testing.T, p string) []Entry {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var out []Entry
	for _, s := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e Entry
		if err := json.Unmarshal([]byte(s), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func TestARequestIsOneLineWithItsRouteCardStatusAndBytes(t *testing.T) {
	dir := t.TempDir()
	rec := New("room", dir, "api.log", 0, func() string { return "sg4" })
	t.Cleanup(rec.Close)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/tasks/{id}/say", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("hello"))
	})
	srv := httptest.NewServer(rec.Wrap(mux))
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest("POST", srv.URL+"/v1/tasks/c1/say", nil)
	req.Header.Set("X-Atrium-Room", "m1mini")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	got := lines(t, filepath.Join(dir, "api.log"))
	if len(got) != 1 {
		t.Fatalf("lines = %+v", got)
	}
	e := got[0]
	if e.Route != "/v1/tasks/{id}/say" || e.Method != "POST" || e.Card != "c1" || e.CallerRoom != "m1mini" ||
		e.Status != 418 || e.Bytes != 5 || e.Time.IsZero() {
		t.Fatalf("entry = %+v", e)
	}
}

func TestAnUnmatchedPathCollapsesItsIds(t *testing.T) {
	got := normalize("/v1/room/abc123def/files/01a26553-51df-7864")
	if got != "/v1/room/{id}/files/{id}" {
		t.Fatalf("normalize = %q", got)
	}
	if normalize("/v1/health") != "/v1/health" {
		t.Fatal("a plain route changed")
	}
}

func TestMetricsCountPercentilesAndWindows(t *testing.T) {
	rec := New("hub", "", "", 0, nil)
	now := time.Now()
	for i := 1; i <= 100; i++ {
		rec.Record(Entry{Time: now.Add(-10 * time.Second), Route: "/v1/a", Ms: float64(i)}, false)
	}
	rec.Record(Entry{Time: now.Add(-10 * time.Minute), Route: "/v1/a", Ms: 900}, false)
	rec.Record(Entry{Time: now.Add(-30 * time.Minute), Route: "/v1/b", Ms: 5}, false)
	rec.Record(Entry{Time: now, Route: "/v1/events", Ms: 3600000}, true)
	m := rec.Metrics(now)
	if m.Role != "hub" || len(m.Windows) != 3 {
		t.Fatalf("metrics = %+v", m)
	}
	one := m.Windows[0].Routes
	if len(one) != 1 || one[0].Route != "/v1/a" || one[0].Count != 100 || one[0].P50 != 50 || one[0].P95 != 95 || one[0].Max != 100 {
		t.Fatalf("1m = %+v", one)
	}
	if c := m.Windows[1].Routes[0]; c.Count != 101 || c.Max != 900 {
		t.Fatalf("15m = %+v", m.Windows[1].Routes)
	}
	if len(m.Windows[2].Routes) != 2 {
		t.Fatalf("1h = %+v", m.Windows[2].Routes)
	}
}

func TestTheMetricsEndpointAnswersJSON(t *testing.T) {
	rec := New("room", t.TempDir(), "api.log", 0, func() string { return "sg4" })
	t.Cleanup(rec.Close)
	srv := httptest.NewServer(rec.Wrap(http.NotFoundHandler()))
	t.Cleanup(srv.Close)
	_, _ = http.Get(srv.URL + "/v1/nothing")
	res, err := http.Get(srv.URL + MetricsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var m Metrics
	if err := json.NewDecoder(res.Body).Decode(&m); err != nil || m.Room != "sg4" || len(m.Windows) != 3 ||
		len(m.Windows[0].Routes) != 1 || m.Windows[0].Routes[0].Route != "/v1/nothing" {
		t.Fatalf("metrics = %+v err %v", m, err)
	}
}

func TestTheLogRotatesAndAnUnwritableDirFailsNothing(t *testing.T) {
	dir := t.TempDir()
	rec := New("room", dir, "api.log", 200, nil)
	t.Cleanup(rec.Close)
	for i := 0; i < 20; i++ {
		rec.Record(Entry{Time: time.Now(), Route: "/v1/x", Method: "GET", Status: 200}, false)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.log.1")); err != nil {
		t.Fatalf("no rotated file: %v", err)
	}
	blocked := filepath.Join(dir, "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := New("room", filepath.Join(blocked, "sub"), "api.log", 0, nil)
	srv := httptest.NewServer(bad.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })))
	t.Cleanup(srv.Close)
	res, err := http.Get(srv.URL + "/v1/x")
	if err != nil || res.StatusCode != 204 {
		t.Fatalf("a failing log failed the call: %v %v", res, err)
	}
	res.Body.Close()
	if bad.Metrics(time.Now()).Windows[0].Routes[0].Count != 1 {
		t.Fatal("the window lost the request")
	}
}
