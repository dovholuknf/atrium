//go:build integration

package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/apilog"
)

func resetHookTrace() { hookTrace.reset() }

func TestAHookLogsItsOwnStartSendAndAnswer(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WORKTREE_ROOT", root)
	t.Setenv("ATRIUM_TASK_ID", "card-7")
	resetHookTrace()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond) // wait: the answer needs a measurable duration
	}))
	t.Cleanup(srv.Close)

	done := traceHook("tool-start")
	res, err := hookClient(time.Second).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	done()

	b, err := os.ReadFile(filepath.Join(root, "hub", "hook-calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	var c hookCall
	if err := json.Unmarshal(bytes.TrimSpace(b), &c); err != nil {
		t.Fatal(err)
	}
	if c.Event != "tool-start" || c.Card != "card-7" || c.PID != os.Getpid() || c.Sent == nil || c.Answered == nil ||
		c.AnswerMs == nil || *c.AnswerMs < 20 || c.Sent.Before(c.Entered) || c.Answered.Before(*c.Sent) {
		t.Fatalf("line = %+v", c)
	}
	if c.ProcessStart != nil && c.ProcessStart.After(c.Entered) {
		t.Fatalf("process started after the hook ran: %+v", c)
	}
}

func TestAHookThatCannotLogStillFinishes(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WORKTREE_ROOT", blocked)
	resetHookTrace()
	traceHook("idle")()
}

func TestMetricsPrintOneTablePerWindow(t *testing.T) {
	m := apilog.Metrics{Role: "room", Room: "sg4", Windows: []apilog.Window{
		{Span: "1m", Routes: []apilog.RouteStats{{Route: "/v1/health", Count: 3, P50: 1, P95: 2, Max: 2.5}}},
		{Span: "15m", Routes: []apilog.RouteStats{}},
	}}
	var out bytes.Buffer
	if err := printMetrics(&out, m, ""); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"room sg4, last 1m", "/v1/health", "2.5", "last 15m", "no requests"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in\n%s", want, out.String())
		}
	}
	out.Reset()
	_ = printMetrics(&out, m, "15m")
	if strings.Contains(out.String(), "last 1m") {
		t.Fatalf("window filter ignored:\n%s", out.String())
	}
}
