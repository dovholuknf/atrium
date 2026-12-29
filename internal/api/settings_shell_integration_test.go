//go:build integration

package api

import (
	"net/http"
	"testing"
)

func TestTheShellCommandCanBeSaved(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)

	if rec := settingsPost(t, srv, `{"shell_command":"pwsh -NoLogo"}`); rec.Code != http.StatusOK {
		t.Fatalf("saving a shell command answered %d: %s", rec.Code, rec.Body.String())
	}
	if got := settingsGet(t, srv)["shell_command"]; got != "pwsh -NoLogo" {
		t.Fatalf("the shell command read back as %v", got)
	}
}

func TestShellsCanBeSwitchedOffAndBackOn(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)

	if got := settingsGet(t, srv)["shell_command_ok"]; got != true {
		t.Fatalf("a machine with no setting reports no shell: %v", got)
	}

	if rec := settingsPost(t, srv, `{"shell_command":"off"}`); rec.Code != http.StatusOK {
		t.Fatalf("off answered %d: %s", rec.Code, rec.Body.String())
	}
	out := settingsGet(t, srv)
	if out["shell_command"] != "off" {
		t.Fatalf("off read back as %v", out["shell_command"])
	}
	// The board hides its `agent | shell` control on this.
	if out["shell_command_ok"] != false {
		t.Fatal("shells are off and the daemon still says one is available")
	}

	// And back on, or the switch is a trap.
	if rec := settingsPost(t, srv, `{"shell_command":""}`); rec.Code != http.StatusOK {
		t.Fatalf("clearing it answered %d: %s", rec.Code, rec.Body.String())
	}
	if got := settingsGet(t, srv)["shell_command_ok"]; got != true {
		t.Fatal("clearing the box did not turn shells back on")
	}
}

// The list's sort and grouping are kept by the daemon, and a grouping expression is refused whole.
func TestTheListViewIsKeptAndNeverHoldsAnExpression(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)

	if got, _ := settingsGet(t, srv)["list_view"].(map[string]any); len(got) != 0 {
		t.Fatalf("a daemon never asked holds %v", got)
	}
	ok := `{"list_view":{"atrium.termSort":"started","atrium.grouping.terms":{"on":true,"mode":"tag","picked":true}}}`
	if rec := settingsPost(t, srv, ok); rec.Code != http.StatusOK {
		t.Fatalf("saving the list view answered %d: %s", rec.Code, rec.Body.String())
	}
	got, _ := settingsGet(t, srv)["list_view"].(map[string]any)
	if got["atrium.termSort"] != "started" {
		t.Fatalf("the sort read back as %v", got)
	}
	for name, body := range map[string]string{
		"an expression":   `{"list_view":{"atrium.grouping.terms":{"mode":"code","by":"t => t.id"}}}`,
		"a stored order":  `{"list_view":{"atrium.grouping":{"order":"(a, b) => 0"}}}`,
		"an unknown key":  `{"list_view":{"atrium.other":"x"}}`,
		"one beside skin": `{"board_skin":"harbour","list_view":{"atrium.grouping":{"by":"x"}}}`,
	} {
		if rec := settingsPost(t, srv, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s answered %d, want 400: %s", name, rec.Code, rec.Body.String())
		}
	}
	if got, _ := settingsGet(t, srv)["list_view"].(map[string]any); got["atrium.termSort"] != "started" {
		t.Fatalf("a refused write changed what is stored: %v", got)
	}
}
