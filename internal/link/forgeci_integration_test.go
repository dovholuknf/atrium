//go:build integration

package link

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/forge"
)

type ciHub struct {
	p    *Proxy
	cmds []forge.Cmd
	err  error
	logs string
	dir  string
}

func newCIHub(t *testing.T) *ciHub {
	t.Helper()
	x := &ciHub{p: NewProxy(NewHub(Timings{}), nil, "", nil), dir: t.TempDir()}
	run := func(_ context.Context, c forge.Cmd) ([]byte, error) {
		x.cmds = append(x.cmds, c)
		if x.err != nil {
			return nil, x.err
		}
		a := strings.Join(c.Args, " ")
		switch {
		case strings.HasPrefix(a, "run list"):
			return []byte(`[{"databaseId":7,"workflowName":"ci","status":"completed","conclusion":"failure","headSha":"abc"}]`), nil
		case strings.HasPrefix(a, "run view") && strings.Contains(a, "--json"):
			return []byte(`{"databaseId":7,"jobs":[{"databaseId":8,"name":"win","steps":[{"number":1,"name":"t","conclusion":"failure"}]}]}`), nil
		case strings.HasPrefix(a, "run view"):
			w := &forge.TailWriter{Lines: c.Tail, Bytes: c.Limit}
			_, _ = w.Write([]byte(x.logs))
			text, _, _ := w.Result()
			return []byte(text), nil
		case strings.HasSuffix(a, "/zip"):
			var b bytes.Buffer
			zw := zip.NewWriter(&b)
			f, _ := zw.Create("out.txt")
			_, _ = f.Write([]byte("one\ntwo\n"))
			_ = zw.Close()
			_, err := c.Sink.Write(b.Bytes())
			return nil, err
		case strings.HasPrefix(a, "api"):
			return []byte(`{"artifacts":[{"id":1,"name":"ci","size_in_bytes":5}]}`), nil
		}
		return nil, errors.New("unexpected " + a)
	}
	x.p.SetForge(&memSettings{m: map[string]string{}}, run)
	x.p.SetCIDir(x.dir)
	return x
}

func (x *ciHub) room(a forge.HubCIAsk) (int, string) {
	raw, _ := json.Marshal(a)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://hub"+forge.HubCIPath, strings.NewReader(string(raw)))
	req.Header.Set(ForgeRoomHeader, "alpha")
	x.p.forgeService().ServeForge(rec, req)
	return rec.Code, rec.Body.String()
}

func ci(action string) forge.HubCIAsk {
	return forge.HubCIAsk{Host: "github.com", Org: "o", Repo: "r", Action: action}
}

func TestTheHubAnswersEveryCIActionForARoom(t *testing.T) {
	x := newCIHub(t)
	x.logs = strings.Repeat("l\n", 5000) + "last\n"
	for _, c := range []struct {
		ask  forge.HubCIAsk
		want string
	}{
		{forge.HubCIAsk{Host: "github.com", Org: "o", Repo: "r", Action: "runs", Branch: "b"}, `"workflow":"ci"`},
		{forge.HubCIAsk{Host: "github.com", Org: "o", Repo: "r", Action: "run", RunID: 7}, `"name":"win"`},
		{forge.HubCIAsk{Host: "github.com", Org: "o", Repo: "r", Action: "log", RunID: 7, Tail: 20}, `"truncated":true`},
		{forge.HubCIAsk{Host: "github.com", Org: "o", Repo: "r", Action: "artifacts", RunID: 7}, `"size_bytes":5`},
		{forge.HubCIAsk{Host: "github.com", Org: "o", Repo: "r", Action: "artifact", RunID: 7, Name: "ci", File: "out.txt"}, `"text":"one\ntwo\n"`},
	} {
		code, body := x.room(c.ask)
		if code != 200 || !strings.Contains(body, c.want) || !strings.Contains(body, `"kind":"github"`) {
			t.Errorf("%s: %d %s", c.ask.Action, code, body)
		}
	}
	// A run's log is read failed-only, and the tail is the one asked for.
	var log forge.Cmd
	for _, c := range x.cmds {
		if strings.Contains(strings.Join(c.Args, " "), "--log") {
			log = c
		}
	}
	if !strings.Contains(strings.Join(log.Args, " "), "--log-failed") || log.Tail != 20 {
		t.Errorf("log cmd = %+v", log)
	}
	// The artifact is on the hub's disk under its folder.
	if _, err := os.Stat(filepath.Join(x.dir, "github.com", "o", "r", "7", "ci", "out.txt")); err != nil {
		t.Error(err)
	}
}

func TestACIQuestionIsChecked(t *testing.T) {
	x := newCIHub(t)
	for _, a := range []forge.HubCIAsk{
		ci("runs-and-more"), ci("run"), ci("log"), ci("artifact"),
		{Host: "github.com", Org: "../x", Repo: "r", Action: "runs"},
		{Host: "", Org: "o", Repo: "r", Action: "runs"},
	} {
		if code, body := x.room(a); code != 400 {
			t.Errorf("%+v: %d %s", a, code, body)
		}
	}
	if len(x.cmds) != 0 {
		t.Errorf("ran %v for a bad question", x.cmds)
	}
}

func TestAMissingHubLoginAnswersTheCommandToRunOnTheHub(t *testing.T) {
	x := newCIHub(t)
	x.err = errors.New("gh run list: To get started with GitHub CLI, please run:  gh auth login")
	a := ci("runs")
	code, body := x.room(a)
	if code != http.StatusBadGateway || !strings.Contains(body, `"code":"access"`) ||
		!strings.Contains(body, "gh auth login --hostname github.com` on the hub") {
		t.Errorf("%d %s", code, body)
	}
	x.err = &exec.Error{Name: "gh", Err: exec.ErrNotFound}
	if code, body = x.room(a); code != http.StatusBadGateway || !strings.Contains(body, "not installed on the hub") {
		t.Errorf("%d %s", code, body)
	}
}

func TestCIOnBitbucketSaysNotSupported(t *testing.T) {
	x := newCIHub(t)
	a := ci("runs")
	a.Host = "bitbucket.org"
	code, body := x.room(a)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "not supported on bitbucket") ||
		!strings.Contains(body, `"code":"not_supported"`) || len(x.cmds) != 0 {
		t.Errorf("%d %s %v", code, body, x.cmds)
	}
}

func TestCIRepoNames(t *testing.T) {
	for in, want := range map[string]string{"o/r": "github.com o r", "github.com/o/r": "github.com o r",
		"https://git.x.io/o/r.git": "git.x.io o r"} {
		h, o, r, err := ciRepo(in)
		if err != nil || h+" "+o+" "+r != want {
			t.Errorf("%s: %s %s %s %v", in, h, o, r, err)
		}
	}
	if _, _, _, err := ciRepo("atrium"); err == nil {
		t.Error("a bare name")
	}
}
