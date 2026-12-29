// Package apilog records every HTTP request a room or the hub serves: one line on disk, and a rolling window of
// latencies per route for the metrics endpoint.
package apilog

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Max is the size at which the live file becomes <file>.1. One old file is kept, so a log is bounded at twice this.
const Max = 8 << 20

// MetricsPath is served by Wrap itself, so a room and the hub answer it the same way.
const MetricsPath = "/v1/metrics"

const (
	keepFor    = time.Hour
	maxSamples = 200000
	maxRoutes  = 500
	otherRoute = "other"
)

// Entry is one request, as one line of the log.
type Entry struct {
	Time       time.Time `json:"time"`
	Route      string    `json:"route"`
	Method     string    `json:"method"`
	Card       string    `json:"card,omitempty"`
	CallerRoom string    `json:"caller_room,omitempty"`
	Status     int       `json:"status"`
	Bytes      int64     `json:"bytes"`
	Ms         float64   `json:"ms"`
}

type sample struct {
	at    time.Time
	route string
	ms    float64
}

// Recorder is the file and the window one process shares across its listeners. A nil *Recorder records nothing.
type Recorder struct {
	role string
	room func() string
	path string
	max  int64

	mu     sync.Mutex
	f      *os.File
	size   int64
	sample []sample
	routes map[string]bool
}

// New records to dir/file, rotating at max bytes (Max when it is not positive). role is "room" or "hub".
func New(role, dir, file string, max int64, room func() string) *Recorder {
	if max <= 0 {
		max = Max
	}
	return &Recorder{role: role, room: room, path: filepath.Join(dir, file), max: max, routes: map[string]bool{}}
}

// Close releases the file. A later line reopens it.
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f != nil {
		_ = r.f.Close()
		r.f = nil
	}
}

// Record keeps one request. It never panics and never reports a failure: a log must not fail a call.
func (r *Recorder) Record(e Entry, stream bool) {
	if r == nil {
		return
	}
	defer func() { _ = recover() }()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !stream {
		if !r.routes[e.Route] {
			if len(r.routes) >= maxRoutes {
				e.Route = otherRoute
			}
			r.routes[e.Route] = true
		}
		r.sample = append(r.sample, sample{e.Time, e.Route, e.Ms})
		r.prune(e.Time)
	}
	r.writeLocked(e)
}

func (r *Recorder) prune(now time.Time) {
	cut := 0
	for cut < len(r.sample) && now.Sub(r.sample[cut].at) > keepFor {
		cut++
	}
	if over := len(r.sample) - cut - maxSamples; over > 0 {
		cut += over
	}
	if cut > 0 {
		r.sample = append(r.sample[:0], r.sample[cut:]...)
	}
}

func (r *Recorder) writeLocked(e Entry) {
	if r.path == "" {
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	b = append(b, '\n')
	if r.f == nil {
		if os.MkdirAll(filepath.Dir(r.path), 0o700) != nil {
			return
		}
		f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		fi, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return
		}
		r.f, r.size = f, fi.Size()
	}
	if r.size >= r.max {
		_ = r.f.Close()
		r.f = nil
		_ = os.Remove(r.path + ".1")
		_ = os.Rename(r.path, r.path+".1")
		f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		r.f, r.size = f, 0
	}
	n, err := r.f.Write(b)
	r.size += int64(n)
	if err != nil {
		_ = r.f.Close()
		r.f = nil
	}
}

// RouteStats is one route's latency over one window.
type RouteStats struct {
	Route string  `json:"route"`
	Count int     `json:"count"`
	P50   float64 `json:"p50_ms"`
	P95   float64 `json:"p95_ms"`
	Max   float64 `json:"max_ms"`
}

// Window is every route seen in the last Span.
type Window struct {
	Span   string       `json:"window"`
	Routes []RouteStats `json:"routes"`
}

// Metrics is what MetricsPath answers.
type Metrics struct {
	Role    string    `json:"role"`
	Room    string    `json:"room,omitempty"`
	At      time.Time `json:"at"`
	Windows []Window  `json:"windows"`
}

var windows = []struct {
	name string
	d    time.Duration
}{{"1m", time.Minute}, {"15m", 15 * time.Minute}, {"1h", time.Hour}}

// Metrics is the per-route count and p50, p95 and max latency over 1 minute, 15 minutes and 1 hour before now.
// A request that was a stream or an upgrade is left out, because it ends when its client leaves.
func (r *Recorder) Metrics(now time.Time) Metrics {
	m := Metrics{At: now}
	if r == nil {
		return m
	}
	m.Role = r.role
	if r.room != nil {
		m.Room = r.room()
	}
	r.mu.Lock()
	snap := append([]sample(nil), r.sample...)
	r.mu.Unlock()
	for _, w := range windows {
		by := map[string][]float64{}
		for _, s := range snap {
			if now.Sub(s.at) <= w.d {
				by[s.route] = append(by[s.route], s.ms)
			}
		}
		out := Window{Span: w.name, Routes: []RouteStats{}}
		for route, ms := range by {
			sort.Float64s(ms)
			out.Routes = append(out.Routes, RouteStats{Route: route, Count: len(ms),
				P50: pick(ms, 0.50), P95: pick(ms, 0.95), Max: ms[len(ms)-1]})
		}
		sort.Slice(out.Routes, func(i, j int) bool {
			if out.Routes[i].Count != out.Routes[j].Count {
				return out.Routes[i].Count > out.Routes[j].Count
			}
			return out.Routes[i].Route < out.Routes[j].Route
		})
		m.Windows = append(m.Windows, out)
	}
	return m
}

// pick is the nearest-rank percentile of a sorted, non-empty slice.
func pick(sorted []float64, q float64) float64 {
	i := int(q*float64(len(sorted))+0.999999) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

// Wrap logs every request next serves and answers MetricsPath itself.
func (r *Recorder) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r == nil {
			next.ServeHTTP(w, req)
			return
		}
		if req.Method == http.MethodGet && req.URL.Path == MetricsPath {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(r.Metrics(time.Now()))
			return
		}
		start := time.Now()
		cw := &countWriter{ResponseWriter: w, body: w}
		defer func() {
			status := cw.status
			if status == 0 {
				status = http.StatusOK
			}
			stream := cw.hijacked || strings.HasPrefix(cw.Header().Get("Content-Type"), "text/event-stream")
			r.Record(Entry{
				Time:       start,
				Route:      routeOf(req),
				Method:     req.Method,
				Card:       cardOf(req),
				CallerRoom: req.Header.Get("X-Atrium-Room"),
				Status:     status,
				Bytes:      cw.bytes,
				Ms:         float64(time.Since(start).Microseconds()) / 1000,
			}, stream)
		}()
		next.ServeHTTP(cw, req)
	})
}

func routeOf(req *http.Request) string {
	if p := req.Pattern; p != "" {
		if _, path, ok := strings.Cut(p, " "); ok {
			return path
		}
		return p
	}
	return normalize(req.URL.Path)
}

// normalize turns the segments that look like an id into {id}, so one route is one row however many cards use it.
func normalize(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if idLike(s) {
			segs[i] = "{id}"
		}
	}
	return strings.Join(segs, "/")
}

func idLike(s string) bool {
	if strings.ContainsAny(s, "~@") && len(s) > 3 {
		return true
	}
	if len(s) < 6 {
		return false
	}
	for _, c := range s {
		if c >= '0' && c <= '9' {
			return true
		}
	}
	return false
}

func cardOf(req *http.Request) string {
	for _, v := range []string{req.PathValue("id"), req.Header.Get("X-Atrium-Card"), req.Header.Get("X-Atrium-Agent"),
		req.URL.Query().Get("card"), req.URL.Query().Get("agent")} {
		if v != "" {
			return v
		}
	}
	segs := strings.Split(req.URL.Path, "/")
	for i, s := range segs {
		if (s == "tasks" || s == "cards") && i+1 < len(segs) && segs[i+1] != "" {
			return segs[i+1]
		}
	}
	return ""
}

// countWriter passes every byte through untouched. body is the same writer seen as an io.Writer: this wrapper never
// shapes a response, so what a handler writes is not a value it produces.
type countWriter struct {
	http.ResponseWriter
	body     io.Writer
	status   int
	bytes    int64
	hijacked bool
}

func (c *countWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *countWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	n, err := c.body.Write(b)
	c.bytes += int64(n)
	return n, err
}

func (c *countWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *countWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := c.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijack not supported")
	}
	c.hijacked = true
	if c.status == 0 {
		c.status = http.StatusSwitchingProtocols
	}
	return h.Hijack()
}

func (c *countWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }
