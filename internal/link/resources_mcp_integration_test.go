//go:build integration

package link

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/resources"
)

func getResources(t *testing.T, x *backlogRig) resourcesOutput {
	t.Helper()
	code, body := x.send("GET", "/_hub/resources", "", loopAddr)
	if code != http.StatusOK {
		t.Fatalf("GET /_hub/resources: %d %s", code, body)
	}
	var out resourcesOutput
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("%v %s", err, body)
	}
	return out
}

func TestTheHubAnswersTheInventoryOverItsBoard(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(resources.Path(dir), []byte("## room-a\nssh room-a. macOS arm64.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	x := newBacklogRig(t)
	x.p.SetResourcesDir(dir)
	out := getResources(t, x)
	if !out.Exists || !strings.Contains(out.File, "ssh room-a") || !strings.Contains(out.Text, "## room-a") ||
		!strings.Contains(out.Text, "rooms:\n") {
		t.Fatalf("file not returned: %+v", out)
	}
	if code, _ := x.send("POST", "/_hub/resources", "{}", loopAddr); code != http.StatusMethodNotAllowed {
		t.Fatalf("a POST was answered: %d", code)
	}
}

func TestNoResourcesFileSaysHowToMakeOne(t *testing.T) {
	x := newBacklogRig(t)
	x.p.SetResourcesDir(t.TempDir())
	out := getResources(t, x)
	if out.Exists || out.File != "" || !strings.Contains(out.Text, "atrium resources init") {
		t.Fatalf("missing file not explained: %+v", out)
	}
}
