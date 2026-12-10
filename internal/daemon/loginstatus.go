package daemon

import (
	"net/http"
)

// handleLoginStatus is `GET /v1/login-status`: preflight's claude check, as in, out or unknown.
func (d *Daemon) handleLoginStatus(w http.ResponseWriter, r *http.Request) {
	exe := "claude"
	if h, err := d.st.Harness(exe); err == nil && h != nil {
		exe = h.Exe()
	}
	state := d.claudeLoginState(exe)
	writeJSONBody(w, map[string]string{"state": state})
}
