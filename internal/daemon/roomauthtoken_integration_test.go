//go:build integration

package daemon

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheBoardSetsAndClearsTheClaudeTokenWithoutItEverLeaving(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WORKTREE_ROOT", root)
	home := t.TempDir()
	d := testDaemon(t)
	d.login.home = home
	t.Cleanup(d.apiRec().Close)
	srv := httptest.NewServer(d.BoardHandler())
	t.Cleanup(srv.Close)

	envPath := filepath.Join(home, ".atrium", "room-auth", "env")
	if err := os.MkdirAll(filepath.Dir(envPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("GEMINI_API_KEY=gk\r\nCLAUDE_CODE_OAUTH_TOKEN=old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const secret = "sk-ant-oat01-never-leaves"
	var seen []string
	do := func(method, body string) string {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/v1/room-auth", strings.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		seen = append(seen, string(b))
		if res.StatusCode != 200 {
			t.Fatalf("%s answered %d: %s", method, res.StatusCode, b)
		}
		return string(b)
	}

	if got := do(http.MethodPut, `{"token":"`+secret+`"}`); !strings.Contains(got, `"set":true`) {
		t.Fatalf("save answered %q", got)
	}
	raw, _ := os.ReadFile(envPath)
	if got := string(raw); !strings.Contains(got, "GEMINI_API_KEY=gk\n") || !strings.Contains(got, "CLAUDE_CODE_OAUTH_TOKEN="+secret+"\n") ||
		strings.Contains(got, "=old") {
		t.Fatalf("env file after save = %q", got)
	}
	do(http.MethodGet, "")
	if got := do(http.MethodDelete, ""); !strings.Contains(got, `"set":false`) {
		t.Fatalf("clear answered %q", got)
	}
	raw, _ = os.ReadFile(envPath)
	if got := string(raw); got != "GEMINI_API_KEY=gk\n" {
		t.Fatalf("env file after clear = %q", got)
	}

	for _, body := range seen {
		if strings.Contains(body, secret) {
			t.Fatalf("a response carried the token: %q", body)
		}
	}
	d.apiRec().Close()
	_ = filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), secret) {
				t.Errorf("%s holds the token", p)
			}
		}
		return nil
	})
}

func TestARoomWithNoClaudeRunnerRefusesTheToken(t *testing.T) {
	t.Setenv("WORKTREE_ROOT", t.TempDir())
	d := testDaemon(t)
	d.login.home = t.TempDir()
	t.Cleanup(d.apiRec().Close)
	hs, _ := d.st.Harnesses()
	for _, h := range hs {
		if h.Cmd == "claude" {
			_ = d.st.DeleteHarness(h.ID)
		}
	}
	srv := httptest.NewServer(d.BoardHandler())
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/v1/room-auth", strings.NewReader(`{"token":"x"}`))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("a room with no claude runner answered %d", res.StatusCode)
	}
}
