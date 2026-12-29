package daemon

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/dovholuknf/atrium/internal/runnersetup"
)

// handleRoomAuth is `/v1/room-auth`: GET says whether a claude sign-in token is stored, PUT stores the one in the
// body, DELETE removes it. The value is never echoed and never logged.
func (d *Daemon) handleRoomAuth(w http.ResponseWriter, r *http.Request) {
	if !d.hasClaudeRunner() {
		http.Error(w, "this room has no claude runner", http.StatusConflict)
		return
	}
	switch r.Method {
	case http.MethodPut:
		var body struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		tok := strings.TrimSpace(body.Token)
		if tok == "" || strings.ContainsAny(tok, "\r\n") {
			http.Error(w, "the token is empty or has a line break in it", http.StatusBadRequest)
			return
		}
		if !d.setRoomAuthToken(w, tok) {
			return
		}
	case http.MethodDelete:
		if !d.setRoomAuthToken(w, "") {
			return
		}
	}
	writeJSONBody(w, map[string]bool{"set": d.roomAuthSignedIn()})
}

func (d *Daemon) setRoomAuthToken(w http.ResponseWriter, tok string) bool {
	home, err := d.login.home, error(nil)
	if home == "" {
		home, err = os.UserHomeDir()
	}
	if err == nil {
		err = runnersetup.SetRoomAuthToken(home, tok)
	}
	if err != nil {
		http.Error(w, "the token could not be stored", http.StatusInternalServerError)
		return false
	}
	return true
}

// hasClaudeRunner is whether an enabled runner on this room is the one that owns the claude token, as roomAuthEnv decides.
func (d *Daemon) hasClaudeRunner() bool {
	hs, err := d.st.Harnesses()
	if err != nil {
		return false
	}
	for _, h := range hs {
		if a := runnersetup.For(h); h.Enabled && a != nil && a.ID == "claude" {
			return true
		}
	}
	return false
}
