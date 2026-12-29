package api

import (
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

// Opening a card's directory in a real terminal window, on the daemon's machine. An action and not a runner: `wt.exe`
// makes its own window and exits at once, which a supervisor would call dead. Off until configured, never through a
// shell, and the path is the card's own directory.

// SettingTerminal names the command that opens a directory in a terminal window. Empty means off.
const SettingTerminal = "terminal_command"

func (s *Server) openTerminal(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if strings.TrimSpace(task.Worktree) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}

	tmpl, err := s.st.Setting(SettingTerminal)
	if err != nil {
		s.fail(w, err)
		return
	}
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == "" {
		writeErr(w, http.StatusBadRequest, errors.New(
			"no terminal is configured. set `terminal_command` in settings, for example "+
				"`wt.exe -d {path}`, and remember the window opens on the machine atrium "+
				"is on"))
		return
	}

	// Resolved, so a deleted or replaced worktree fails here and not in the terminal.
	dir, err := safepath.Contained(filepath.FromSlash(task.Worktree), ".")
	if err != nil {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		writeErr(w, http.StatusBadRequest, errors.New(
			"this card's directory is not there any more"))
		return
	}

	name, args := editorCommand(tmpl, dir)
	if name == "" {
		writeErr(w, http.StatusBadRequest, errors.New("the terminal setting names no program before {path}"))
		return
	}
	cmd := exec.Command(name, args...)
	// Started IN the directory as well as pointed at it, so a terminal command
	// with no placeholder at all still opens in the right place.
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New(
			"could not run "+name+": "+err.Error()))
		return
	}
	oslog.Started(cmd, "terminal open")
	// Not waited on: the window outlives this request. Wait only reaps it.
	go func() { _ = cmd.Wait() }()

	// Recorded, and a failure to record is not a failure to open: the window
	// is already up.
	if err := s.st.AppendEvent(task.ID, store.EventNotified, map[string]any{
		"what": "opened this card's directory in a terminal", "path": dir, "with": name,
	}); err != nil {
		log.Printf("[atrium api] could not record the terminal open of %s: %v", dir, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "opened": dir})
}
