//go:build integration

package daemon

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheRoomLogsAndCountsEveryRequestOnItsBoard(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WORKTREE_ROOT", root)
	d := testDaemon(t)
	t.Cleanup(d.apiRec().Close)
	srv := httptest.NewServer(d.BoardHandler())
	t.Cleanup(srv.Close)
	res, err := http.Get(srv.URL + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	m, err := http.Get(srv.URL + "/v1/metrics")
	if err != nil {
		t.Fatal(err)
	}
	m.Body.Close()
	if m.StatusCode != 200 {
		t.Fatalf("metrics answered %d", m.StatusCode)
	}
	b, err := os.ReadFile(filepath.Join(root, "hub", "room-api.log"))
	if err != nil || !strings.Contains(string(b), `"route":"/v1/health"`) {
		t.Fatalf("log = %q err %v", b, err)
	}
}
