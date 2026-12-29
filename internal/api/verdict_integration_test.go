//go:build integration

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

type verdictRig struct {
	t    *testing.T
	s    *Server
	st   *store.Store
	id   string
	said []string
	code int
	out  string
}

func newVerdictRig(t *testing.T) *verdictRig {
	t.Helper()
	s, st, work := fileServer(t)
	x := &verdictRig{t: t, s: s, st: st, id: cardIn(t, st, work).ID, code: http.StatusOK, out: `{"delivered":"terminal"}`}
	s.Message = func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text, From string }
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &in)
		if in.From != "" {
			t.Errorf("the answer was said as %q, not as the operator", in.From)
		}
		x.said = append(x.said, in.Text)
		w.WriteHeader(x.code)
		_, _ = w.Write([]byte(x.out))
	}
	if err := os.WriteFile(filepath.Join(work, "p.html"), []byte("<p>x</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *verdictRig) post(body string, hdr map[string]string) (int, verdictView) {
	x.t.Helper()
	r := httptest.NewRequest("POST", "/v1/tasks/"+x.id+"/verdict", strings.NewReader(body))
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	x.s.Handler().ServeHTTP(w, r)
	var v verdictView
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v
}

func TestAVerdictIsSaidToTheCardAndKeptAndSettlesItsGate(t *testing.T) {
	t.Parallel()
	x := newVerdictRig(t)
	human := map[string]string{"Origin": "http://example.com"}
	if err := x.st.SetTags(x.id, []string{"atrium:item:g-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.st.AddGate(x.id, "Approve this: the header p.html", "", "approve", ""); err != nil {
		t.Fatal(err)
	}
	code, v := x.post(`{"path":"p.html","verdict":"changes","note":"smaller gap","marks":"Marks on p.html (1)."}`, human)
	if code != 200 || v.Item != "g-1" || v.Delivered != "terminal" || v.Ask != nil || v.Verdict == nil ||
		v.Verdict.Verdict != "changes" || v.Verdict.Note != "smaller gap" {
		t.Fatalf("changes: %d %+v", code, v)
	}
	if len(x.said) != 1 || x.said[0] != "Changes requested on p.html:\nsmaller gap\nMarks on p.html (1)." {
		t.Fatalf("the card got %q", x.said)
	}
	if code, v = x.post(`{"path":"p.html","verdict":"approve"}`, human); code != 200 || v.Verdict.Verdict != "approve" || v.Verdict.Note != "" {
		t.Fatalf("approve: %d %+v", code, v)
	}
	if x.said[1] != "Approved p.html." {
		t.Fatalf("the card got %q", x.said[1])
	}
	w := httptest.NewRecorder()
	x.s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/v1/tasks/"+x.id+"/verdict?path=p.html", nil))
	if !strings.Contains(w.Body.String(), `"verdict":"approve"`) {
		t.Fatalf("read back: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	x.s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/v1/tasks", nil))
	if !strings.Contains(w.Body.String(), `"verdict":{"path":"p.html","verdict":"approve"`) {
		t.Fatalf("the card's row has no verdict: %s", w.Body)
	}
	// A newer ask takes the answer off the row.
	if _, err := x.st.AddGate(x.id, "Approve this: again", "", "approve", ""); err != nil {
		t.Fatal(err)
	}
	task, err := x.st.Get(x.id)
	if err != nil {
		t.Fatal(err)
	}
	if got := x.s.taskEvent(task).Verdict; got != nil {
		t.Fatalf("a newer ask left %+v", got)
	}
}

func TestAVerdictIsRefusedToAnAgentOrWithNothingToSayOrOutsideTheCard(t *testing.T) {
	t.Parallel()
	x := newVerdictRig(t)
	human := map[string]string{"Origin": "http://example.com"}
	ok := `{"path":"p.html","verdict":"approve"}`
	for _, c := range []struct {
		body string
		hdr  map[string]string
		want int
	}{
		{ok, nil, 403},
		{ok, map[string]string{"Origin": "null"}, 403},
		{ok, map[string]string{"Origin": "http://example.com", "X-Atrium-Agent": "a"}, 403},
		{`{"path":"p.html","verdict":"changes","note":"  "}`, human, 400},
		{`{"path":"p.html","verdict":"maybe"}`, human, 400},
		{`{"path":"../p.html","verdict":"approve"}`, human, 400},
		{`{"path":"/etc/p.html","verdict":"approve"}`, human, 400},
		{`{"path":"none.html","verdict":"approve"}`, human, 400},
		{`{"path":"p.txt","verdict":"approve"}`, human, 400},
	} {
		if code, _ := x.post(c.body, c.hdr); code != c.want {
			t.Errorf("%s %v answered %d, not %d", c.body, c.hdr, code, c.want)
		}
	}
	if len(x.said) != 0 {
		t.Fatalf("a refused answer reached the card: %q", x.said)
	}
	x.code, x.out = http.StatusConflict, `{"error":"no"}`
	if code, _ := x.post(ok, human); code != http.StatusConflict {
		t.Fatalf("a message that failed answered %d", code)
	}
	if v, err := x.st.Verdict(x.id, "p.html"); err != nil || v != nil {
		t.Fatalf("an answer that never arrived was kept: %+v %v", v, err)
	}
}
