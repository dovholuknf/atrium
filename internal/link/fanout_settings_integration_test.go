//go:build integration

package link

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// a settings save that falls through reaches the room whole, or is refused, never 502.
func TestReproSettingsSaveFallingThroughKeepsItsBody(t *testing.T) {
	got := make(chan string, 4)
	front, _, done := pair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{}`))
	}))
	defer done()
	front.Config.Handler.(*Proxy).SetInventory(&remembering{cards: map[string][]CardState{"gone": nil}})

	const sent = `{"editor_command":"vi"}`
	res, err := http.Post(front.URL+"/v1/settings", "application/json", strings.NewReader(sent))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusBadGateway {
		t.Fatalf("the save answered 502: the room was reached with a body that no longer matches its length")
	}
	select {
	case body := <-got:
		if body != sent {
			t.Fatalf("the room read %q, wanted %q", body, sent)
		}
	default:
	}
}
