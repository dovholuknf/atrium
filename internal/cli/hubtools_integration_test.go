//go:build integration

package cli

import (
	"strings"
	"testing"
)

// restart, deploy and a session's restart-pty-host are asked of the hub through this room's link, naming the caller.
func TestRestartAndDeployGoThroughTheRoomsLink(t *testing.T) {
	t.Setenv("ATRIUM_AGENT_NAME", "sa1")
	got := fakeRoom(t, 200, `{"scheduled":true,"room":"beta","state":"quiet","note":"asked beta to restart.","path":"in/beta.txt","item":"beta-1","text":"for beta"}`)
	for _, tc := range []struct {
		args []string
		path string
	}{
		{[]string{"restart", "--why", "new build"}, "/_hub/restart"},
		{[]string{"restart-pty-host"}, "/_hub/restart-pty-host"},
		{[]string{"drop", "get", "x.txt"}, "/_hub/drop/get"},
		{[]string{"record", "--cmd", "go test", "--result", "pass"}, "/_hub/record"},
		{[]string{"prompt", "explainer"}, "/_hub/prompt"},
		{[]string{"deploy", "wait"}, "/_hub/deploy"},
	} {
		*got = nil
		out, err := runHuman(t, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if len(*got) != 1 || (*got)[0].path != "/v1/hub/ask" || (*got)[0].body["path"] != tc.path ||
			(*got)[0].body["from"] != "sa1" {
			t.Fatalf("%v asked %+v", tc.args, *got)
		}
		if !strings.Contains(out, "beta") {
			t.Fatalf("%v printed %q", tc.args, out)
		}
	}
	inner, _ := (*got)[0].body["body"].(map[string]any)
	if inner["action"] != "wait" || inner["max_seconds"] == nil {
		t.Fatalf("deploy wait asked %v", inner)
	}
}

// port, own, proc start and overlay ask this room under the caller's own card.
func TestCardVerbsAskUnderTheCallersOwnCard(t *testing.T) {
	t.Setenv("ATRIUM_TASK_ID", "c-1")
	got := fakeRoom(t, 200, `{"ports":[47001,47002]}`)
	for _, tc := range []struct {
		args []string
		path string
		key  string
	}{
		{[]string{"port", "2"}, "/v1/tasks/c-1/ports", "count"},
		{[]string{"own", "proc", "1234"}, "/v1/tasks/c-1/own", "ref"},
		{[]string{"proc", "start", "--name", "ctl", "--", "ziti", "edge", "quickstart"}, "/v1/tasks/c-1/proc", "argv"},
		{[]string{"overlay", "up", "--name", "o1"}, "/v1/tasks/c-1/overlay", "action"},
	} {
		*got = nil
		out, err := runHuman(t, tc.args...)
		if err != nil || len(*got) != 1 || (*got)[0].path != tc.path || (*got)[0].body[tc.key] == nil ||
			!strings.Contains(out, "47001") {
			t.Fatalf("%v: asked %+v, printed %q, %v", tc.args, *got, out, err)
		}
	}
	t.Setenv("ATRIUM_TASK_ID", "")
	if _, err := runHuman(t, "port"); err == nil || !strings.Contains(err.Error(), "no card") {
		t.Fatalf("no card: %v", err)
	}
}
