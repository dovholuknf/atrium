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

func TestReplyTimeLandsInTheLogAsOneLine(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	s := &Server{}
	post := func(body string) int {
		r := httptest.NewRequest(http.MethodPost, "/v1/tasks/c1/replytime", strings.NewReader(body))
		r.SetPathValue("id", "c1")
		w := httptest.NewRecorder()
		s.cardReplyTime(w, r)
		return w.Code
	}
	if c := post("{\"out\": \"x\",\n \"steps\": []}"); c != http.StatusNoContent {
		t.Fatalf("a good body answered %d", c)
	}
	if got := out.String(); !strings.Contains(got, `[replytime] card=c1 {"out":"x","steps":[]}`) || strings.Count(got, "\n") != 1 {
		t.Fatalf("log holds %q", got)
	}
	if c := post("nope"); c != http.StatusBadRequest {
		t.Fatalf("a bad body answered %d", c)
	}
}
