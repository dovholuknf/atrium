//go:build integration

package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestAGroupingExpressionCannotBeStoredOnTheDaemon(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	srv, _, _ := fileServer(t)
	for _, field := range []string{"group_by", "group_order"} {
		rec := settingsPost(t, srv, `{"`+field+`":"return task.repo"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s was accepted with %d. read the comment in settings.go before "+
				"changing this: the expression runs in whichever browser loads the board",
				field, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "browser") {
			t.Errorf("the refusal for %s does not say why: %s", field, body)
		}
		if !strings.Contains(body, "backlog") {
			t.Errorf("the refusal for %s does not say where the argument is: %s", field, body)
		}
	}
}

// A request carrying both is refused whole, not half-applied.
func TestAGoodSettingBesideAGroupingExpressionIsStillRefused(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)

	rec := settingsPost(t, srv, `{"board_skin":"noir","group_by":"return task.repo"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("answered %d, wanted 400", rec.Code)
	}
	if got := settingsGet(t, srv)["board_skin"]; got == "noir" {
		t.Fatal("a refused request still applied the setting beside the refused field")
	}
}

// And it does not fire on anything else, which is the failure that would make
// somebody delete the guard rather than understand it.
func TestOrdinarySettingsAreUnaffected(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)

	if rec := settingsPost(t, srv, `{"board_skin":"moss","browse_roots":"/tmp"}`); rec.Code != http.StatusOK {
		t.Fatalf("an ordinary settings write answered %d: %s", rec.Code, rec.Body.String())
	}
}
