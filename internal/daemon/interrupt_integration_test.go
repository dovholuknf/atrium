//go:build integration

package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func postInterrupt(d *Daemon, id string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks/"+id+"/interrupt", nil)
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	d.handleInterrupt(rec, req)
	return rec
}

func TestInterruptSendsOneEscMidTurn(t *testing.T) {
	t.Parallel()
	d, task, _, f := forceClearCard(t, string(idleFrameWithText("")))
	d.act.set(task.ID, ActivityTool, "Bash")
	rec := postInterrupt(d, task.ID)
	if rec.Code != http.StatusOK || f.written() != "\x1b" {
		t.Fatalf("status %d, wrote %q", rec.Code, f.written())
	}
}

func TestInterruptRefusesAnIdleCard(t *testing.T) {
	t.Parallel()
	d, task, _, f := forceClearCard(t, string(idleFrameWithText("")))
	rec := postInterrupt(d, task.ID)
	if rec.Code != http.StatusConflict || f.written() != "" {
		t.Fatalf("status %d, wrote %q", rec.Code, f.written())
	}
}

func TestInterruptOnACardWithNoTerminalIs404(t *testing.T) {
	t.Parallel()
	if rec := postInterrupt(testDaemon(t), "nobody"); rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
}
