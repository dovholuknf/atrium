package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/roomspec"
)

func TestTheSetupCheckListsNoUsageLine(t *testing.T) {
	rec := httptest.NewRecorder()
	(&Server{}).setupCheck(rec, httptest.NewRequest("GET", "/v1/setup-check", nil))
	var out struct {
		Issues []checkIssue `json:"issues"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, i := range out.Issues {
		if i.ID == "usage" {
			t.Fatalf("the setup check listed %+v", i)
		}
	}
}

func TestTheSetupCheckFlagsAClaudeMDThatIsMissingOrDiffersFromThePack(t *testing.T) {
	home := t.TempDir()
	claude := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	none := func(string) string { return "" }
	if got := claudeMDIssue(home, none); got != "" {
		t.Fatalf("a room with no pack record is flagged: %q", got)
	}
	rec := `{"repo":"o/a","branch":"main","commit":"abcdef1234567890","files":{"CLAUDE.md":"` + roomspec.Sha([]byte("rules")) + `"}}`
	if err := os.WriteFile(filepath.Join(claude, roomspec.RecordFile), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := claudeMDIssue(home, none); !strings.Contains(got, "CLAUDE.md is missing, the agent pack at abcdef123 has one") {
		t.Fatalf("missing: %q", got)
	}
	if err := os.WriteFile(filepath.Join(claude, "CLAUDE.md"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := claudeMDIssue(home, none); !strings.Contains(got, "differs from the agent pack at abcdef123") {
		t.Fatalf("differs: %q", got)
	}
	if err := os.WriteFile(filepath.Join(claude, "CLAUDE.md"), []byte("rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := claudeMDIssue(home, none); got != "" {
		t.Fatalf("the pack's own file is flagged: %q", got)
	}
}

func TestTheSetupCheckReportsEachInstalledPacksCommit(t *testing.T) {
	home := t.TempDir()
	none := func(string) string { return "" }
	if got := installedPacks(home, none); got == nil || len(got) != 0 {
		t.Fatalf("a room with no pack reported %#v", got)
	}
	claude := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	rec := `{"repo":"o/a","branch":"main","commit":"abcdef1234567890","files":{}}`
	if err := os.WriteFile(filepath.Join(claude, roomspec.RecordFile), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	got := installedPacks(home, none)
	if len(got) != 1 || got[0].Runner != "claude" || got[0].Commit != "abcdef1234567890" || got[0].Repo != "o/a" {
		t.Fatalf("got %+v", got)
	}
}

func TestAMissingToolchainIsOnTheSetupCheck(t *testing.T) {
	s := &Server{ToolchainMissing: func() map[string]any { return map[string]any{"tools": []string{"go", "make"}} }}
	rec := httptest.NewRecorder()
	s.setupCheck(rec, httptest.NewRequest("GET", "/v1/setup-check", nil))
	var out struct {
		Issues []checkIssue `json:"issues"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, i := range out.Issues {
		found = found || i.ID == "toolchain" && strings.Contains(i.Text, "go and make")
	}
	if !found {
		t.Errorf("the missing tools are not listed: %+v", out.Issues)
	}
}

func TestAFailedPackApplyIsOnTheSetupCheckAndThePackSyncRouteStartsOne(t *testing.T) {
	started := 0
	why := "agent pack apply failed: could not get the pack o/a"
	s := &Server{PackSync: func() { started++ }, PackSyncFailed: func() string { return why }}
	rec := httptest.NewRecorder()
	s.setupCheck(rec, httptest.NewRequest("GET", "/v1/setup-check", nil))
	var out struct {
		Issues []checkIssue `json:"issues"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, i := range out.Issues {
		found = found || i.ID == "packsync" && i.Text == why
	}
	if !found {
		t.Errorf("the failed apply is not listed: %+v", out.Issues)
	}
	why = ""
	rec = httptest.NewRecorder()
	s.setupCheck(rec, httptest.NewRequest("GET", "/v1/setup-check", nil))
	if strings.Contains(rec.Body.String(), "packsync") {
		t.Error("a clean apply is still listed")
	}
	rec = httptest.NewRecorder()
	s.packSync(rec, httptest.NewRequest("POST", "/v1/pack-sync", nil))
	if rec.Code != 202 || started != 1 {
		t.Errorf("pack-sync = %d, started %d", rec.Code, started)
	}
	rec = httptest.NewRecorder()
	(&Server{}).packSync(rec, httptest.NewRequest("POST", "/v1/pack-sync", nil))
	if rec.Code != 404 {
		t.Errorf("a room that does not follow = %d", rec.Code)
	}
}

func TestAClaudeSettingsIssueIsOnTheSetupCheck(t *testing.T) {
	s := &Server{ClaudeSettingsIssues: func(string) []string { return []string{"autoCompactWindow is not set"} }}
	rec := httptest.NewRecorder()
	s.setupCheck(rec, httptest.NewRequest("GET", "/v1/setup-check", nil))
	if !strings.Contains(rec.Body.String(), `"id":"claudesettings"`) {
		t.Errorf("not listed: %s", rec.Body.String())
	}
}
