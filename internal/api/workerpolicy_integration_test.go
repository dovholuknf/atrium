//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/rules"
)

func settingsWith(t *testing.T, srv *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/settings", strings.NewReader(body)))
	return rec
}

func policyRead(t *testing.T, srv *Server) rules.WorkerPolicy {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/settings", nil))
	var got struct {
		WorkerPolicy rules.WorkerPolicy `json:"worker_policy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got.WorkerPolicy
}

// Both worker settings are off on a fresh room, saved and read back, and a bad one is refused.
func TestTheWorkerSettingsAreOffThenSavedAndChecked(t *testing.T) {
	t.Parallel()
	srv, st, _ := fileServer(t)
	if p := policyRead(t, srv); p != (rules.WorkerPolicy{}) {
		t.Fatalf("a fresh room has %+v, want both off", p)
	}
	if rec := settingsWith(t, srv, `{"worker_policy":{"model":"sonnet","budget_usd":15}}`); rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if p := policyRead(t, srv); p.Model != "sonnet" || p.BudgetUSD != 15 || st.WorkerPolicy() != p {
		t.Fatalf("read back %+v", p)
	}
	for _, bad := range []string{`{"budget_usd":-1}`, `{"model":"not a model"}`} {
		if rec := settingsWith(t, srv, `{"worker_policy":`+bad+`}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s gave %d, want 400", bad, rec.Code)
		}
	}
	if p := policyRead(t, srv); p.BudgetUSD != 15 {
		t.Fatalf("a refused write changed it to %+v", p)
	}
	if rec := settingsWith(t, srv, `{"worker_policy":{"model":"","budget_usd":0}}`); rec.Code != http.StatusOK {
		t.Fatalf("off: %d %s", rec.Code, rec.Body)
	}
	if p := policyRead(t, srv); p != (rules.WorkerPolicy{}) {
		t.Fatalf("off left %+v", p)
	}
}

// The usage pause is off on a fresh room, one named value leaves the others, and a bad percent is refused.
func TestTheUsagePauseSettingsAreOffThenSavedAndChecked(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)
	read := func() string {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/settings", nil))
		var got struct {
			On     bool   `json:"usage_pause"`
			Weekly string `json:"usage_limit_weekly"`
			Five   string `json:"usage_limit_five_hour"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%v|%s|%s", got.On, got.Weekly, got.Five)
	}
	for _, c := range []struct {
		write string
		code  int
		want  string
	}{
		{`{}`, http.StatusOK, "false||"},
		{`{"usage_pause":true,"usage_limit_weekly":"90"}`, http.StatusOK, "true|90|"},
		{`{"usage_limit_five_hour":"80"}`, http.StatusOK, "true|90|80"},
		{`{"usage_limit_weekly":"101"}`, http.StatusBadRequest, "true|90|80"},
		{`{"usage_limit_weekly":""}`, http.StatusOK, "true||80"},
	} {
		if rec := settingsWith(t, srv, c.write); rec.Code != c.code {
			t.Fatalf("%s gave %d, want %d: %s", c.write, rec.Code, c.code, rec.Body)
		}
		if got := read(); got != c.want {
			t.Fatalf("after %s the room reads %s, want %s", c.write, got, c.want)
		}
	}
}
