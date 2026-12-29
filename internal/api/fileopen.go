package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/oslog"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/store"
)

// Opening a file in an editor, on the machine the daemon runs on. Off until configured, never through a shell, so
// nothing in a filename becomes a command, and the path is contained to the card. `{path}` in the command is where the
// file goes, else it is appended.

// SettingEditor names the command that opens a file. Empty means this endpoint
// is off, which is the default and is the state that requires no trust.
const SettingEditor = "editor_command"

type openFileRequest struct {
	Path string `json:"path"`
}

func (s *Server) openFile(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if strings.TrimSpace(task.Worktree) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}

	tmpl, err := s.st.Setting(SettingEditor)
	if err != nil {
		s.fail(w, err)
		return
	}
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == "" {
		writeErr(w, http.StatusBadRequest, errors.New(
			"no editor is configured. set one in settings, for example "+
				"`code -g {path}`, and remember it runs on the machine atrium is on"))
		return
	}

	var body openFileRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("could not read that request"))
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("no path"))
		return
	}

	// One answer for "not yours" and "not there", so this is no oracle for what is on the machine.
	full, err := safepath.Contained(filepath.FromSlash(task.Worktree), body.Path)
	if err != nil {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	if _, err := os.Stat(full); err != nil {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}

	name, args := editorCommand(tmpl, full)
	if name == "" {
		writeErr(w, http.StatusBadRequest, errors.New("the editor setting names no program before {path}"))
		return
	}
	cmd := exec.Command(safepath.NoNUL(name), args...)
	// Started from the card's directory, so an editor that opens a workspace
	// from its working directory opens the right one.
	cmd.Dir = filepath.FromSlash(task.Worktree)
	if err := cmd.Start(); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New(
			"could not run "+name+": "+err.Error()))
		return
	}
	oslog.Started(cmd, "file open")
	// Not waited on: the editor outlives this request. Wait only reaps it.
	go func() { _ = cmd.Wait() }()

	// A failure to record is not a failure to open: the editor is already up.
	if err := s.st.AppendEvent(task.ID, store.EventNotified, map[string]any{
		"what": "opened a file in the editor", "path": body.Path, "with": name,
	}); err != nil {
		log.Printf("[atrium api] could not record the open of %s: %v", logLine(body.Path), err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "opened": body.Path})
}

// editorCommand splits the configured string and puts the path in it. Not a shell, which would make every character in
// a filename live.
func editorCommand(tmpl, path string) (string, []string) {
	parts := splitArgs(tmpl)
	if len(parts) == 0 || strings.Contains(parts[0], "{path}") {
		return "", nil
	}
	name, args := parts[0], parts[1:]
	used := false
	for i, p := range args {
		if strings.Contains(p, "{path}") {
			args[i] = strings.ReplaceAll(p, "{path}", path)
			used = true
		}
	}
	// Appended when the placeholder was left out, which is the obvious
	// spelling: `code -g` and `notepad` both mean "and then the file".
	if !used {
		args = append(args, path)
	}
	return name, args
}

// splitArgs breaks a command line on spaces, keeping quoted runs whole. No globbing, variables or operators, so a
// filename stays data.
func splitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	quote := rune(0)
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote = r
		case quote == 0 && (r == ' ' || r == '\t'):
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}
