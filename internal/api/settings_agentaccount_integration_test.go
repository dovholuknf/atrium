//go:build integration

package api

import (
	"net/http"
	"testing"
)

func TestTheAgentAccountAnswerSavesAndClears(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)

	if rec := settingsPost(t, srv, `{"agent_account":"1"}`); rec.Code != http.StatusOK {
		t.Fatalf("saving answered %d: %s", rec.Code, rec.Body.String())
	}
	if out := settingsGet(t, srv); out["agent_account"] != "1" {
		t.Fatalf("read back as %v", out["agent_account"])
	}
	if rec := settingsPost(t, srv, `{"agent_account":"yes please"}`); rec.Code != http.StatusOK {
		t.Fatalf("anything but 1 answered %d", rec.Code)
	}
	if out := settingsGet(t, srv); out["agent_account"] != "" {
		t.Fatalf("anything but 1 should clear it, read back as %v", out["agent_account"])
	}
}
