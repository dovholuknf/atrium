package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/claudeconf"
	"github.com/dovholuknf/atrium/internal/link/wire"
	"github.com/dovholuknf/atrium/internal/roomspec"
	"github.com/dovholuknf/atrium/internal/runnersetup"
)

// The room's setup checklist, which the hub reads beside `/v1/hooks` and puts in the rooms pill's tooltip. Only what
// failed is listed, one line each. See internal/link/setupwatch.go.

// checkIssue is one failed item. Fix says atrium can fix it itself, with `POST /v1/setup-check/fix`.
type checkIssue struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Fix  bool   `json:"fix,omitempty"`
}

func (s *Server) setupCheck(w http.ResponseWriter, r *http.Request) {
	issues := []checkIssue{}
	if home, err := os.UserHomeDir(); err == nil {
		if text := claudeMDIssue(home, os.Getenv); text != "" {
			issues = append(issues, checkIssue{ID: "claudemd", Text: text})
		}
		if s.ClaudeSettingsIssues != nil {
			for _, text := range s.ClaudeSettingsIssues(home) {
				issues = append(issues, checkIssue{ID: "claudesettings", Text: text})
			}
		}
		if exe, err := atriumExe(); err == nil {
			for _, text := range claudeconf.StatusLineIssues(home, exe) {
				issues = append(issues, checkIssue{ID: "statusline", Text: text, Fix: true})
			}
		}
	}
	if s.PackSyncFailed != nil {
		if text := s.PackSyncFailed(); text != "" {
			issues = append(issues, checkIssue{ID: "packsync", Text: text})
		}
	}
	if s.ToolchainMissing != nil {
		if tc := s.ToolchainMissing(); tc != nil {
			tools, _ := tc["tools"].([]string)
			issues = append(issues, checkIssue{ID: "toolchain", Text: "agents launched here without " + strings.Join(tools, " and ") +
				" on their PATH, and this work needs it. install it, or put it on the PATH the room starts with"})
		}
	}
	if _, err := exec.LookPath("git"); err != nil {
		issues = append(issues, checkIssue{ID: "git", Text: "git is not on the room's PATH"})
	}
	packs := []wire.PackVersion{}
	if home, err := os.UserHomeDir(); err == nil {
		packs = installedPacks(home, os.Getenv)
	}
	writeJSON(w, http.StatusOK, map[string]any{"issues": issues, "packs": packs})
}

// installedPacks is each runner's recorded agent pack. The hub compares them with its mirror, so the room only reports.
func installedPacks(home string, getenv func(string) string) []wire.PackVersion {
	out := []wire.PackVersion{}
	for _, id := range []string{"claude", "gemini", "codex"} {
		l, ok := runnersetup.PackLayoutFor(id, runnersetup.Env{Home: home, Getenv: getenv})
		if !ok {
			continue
		}
		if rec := roomspec.ReadRecord(roomspec.OSFS{}, l.Dir); rec != nil {
			out = append(out, wire.PackVersion{Runner: id, Repo: rec.Repo, Branch: rec.Branch, Commit: rec.Commit})
		} else if co, ok := roomspec.LinkedCheckout(l.Dir); ok {
			// run live from a checkout of the pack: installed at its HEAD, and the hub compares that with its tip
			out = append(out, wire.PackVersion{Runner: id, Repo: co.Repo, Branch: co.Branch, Commit: co.Commit})
		}
	}
	return out
}

// claudeMDIssue is what the agent pack's record says is wrong with the account's CLAUDE.md, "" when nothing is. No fix: the
// pack is installed by `atrium room setup --apply`, which fetches from the hub.
func claudeMDIssue(home string, getenv func(string) string) string {
	l, ok := runnersetup.PackLayoutFor("claude", runnersetup.Env{Home: home, Getenv: getenv})
	if !ok {
		return ""
	}
	return roomspec.ClaudeMDIssue(roomspec.OSFS{}, l.Dir)
}

// packSync is `POST /v1/pack-sync`: the hub saying its agent pack moved. The apply runs on its own and this answers at once.
func (s *Server) packSync(w http.ResponseWriter, r *http.Request) {
	if s.PackSync == nil {
		writeErr(w, http.StatusNotFound, errors.New("this room does not follow the hub's agent pack"))
		return
	}
	s.PackSync()
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

// setupFix is `POST /v1/setup-check/fix` with {"id": "..."}: fixes the one item it names, and only an item that says it
// can be fixed.
func (s *Server) setupFix(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	if body.ID != "statusline" {
		writeErr(w, http.StatusBadRequest, errors.New("atrium cannot fix "+body.ID+" itself"))
		return
	}
	home, err := os.UserHomeDir()
	if err == nil {
		var exe string
		if exe, err = atriumExe(); err == nil {
			var backup string
			if backup, err = claudeconf.InstallStatusLine(home, exe); err == nil {
				writeJSON(w, http.StatusOK, map[string]any{"backup": backup})
				return
			}
		}
	}
	writeErr(w, http.StatusConflict, err)
}
