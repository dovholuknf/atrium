//go:build integration

package api

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestBoardStallLandsInTheLogAsOneLine(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	s := &Server{}
	post := func(body string) int {
		w := httptest.NewRecorder()
		s.boardStall(w, httptest.NewRequest(http.MethodPost, "/v1/board/stall", strings.NewReader(body)))
		return w.Code
	}
	body := `{"kind":"frozen","gap_ms":3012.4,"src":"http://atrium.ziti/js/terminal.js?v=1","line":812,"col":5,` +
		`"fn":"paint\nrows","invoker":"TimerHandler:setTimeout","script_ms":2990,"frame_ms":3001,` +
		"\"recent\":[[12, \"sse\", \"task 40\"],\n [3, \"fetch\", \"GET /v1/tasks 200 9ms\"]]}"
	if c := post(body); c != http.StatusNoContent {
		t.Fatalf("a good report answered %d", c)
	}
	want := `[stall] kind=frozen gap=3012ms at=/js/terminal.js:812:5 fn="paint\nrows" invoker="TimerHandler:setTimeout" ` +
		`script=2990ms frame=3001ms recent=[[12,"sse","task 40"],[3,"fetch","GET /v1/tasks 200 9ms"]]`
	if got := out.String(); !strings.Contains(got, want) || strings.Count(got, "\n") != 1 {
		t.Fatalf("log holds %q", got)
	}
	out.Reset()
	if c := post(`{"kind":"lost","gap_ms":61000}`); c != http.StatusNoContent || !strings.Contains(out.String(), "kind=lost gap=61000ms at=? ") {
		t.Fatalf("a report with no script answered %d and logged %q", c, out.String())
	}
	for _, bad := range []string{"nope", `{"kind":"a b"}`, `{"gap_ms":1}`} {
		if c := post(bad); c != http.StatusBadRequest {
			t.Fatalf("%s answered %d", bad, c)
		}
	}
}
