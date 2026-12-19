package runnersetup

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
)

//go:embed pi/atrium.js
var piExtension []byte

// Pi, measured against pi 1.6.0 by reading docs/extensions.md in its package.
//
//   - It loads every `*.js` in `<agent dir>/extensions/`, global to every project. PI_CODING_AGENT_DIR moves the
//     agent dir, which is `~/.pi/agent` otherwise.
//   - It has hooks only as an extension, so atrium writes one at launch and keeps it current. The extension does
//     nothing without ATRIUM_RUNNER, so a pi started by hand is left alone.
//   - A session resumes by `--session <id>`, the id the extension reports from its session manager.
var Pi = &Adapter{
	ID: "pi", Label: "pi", Cmds: []string{"pi"}, Package: "@earendil-works/pi-coding-agent",
	Launch: piLaunch,
}

func piExtensionPath(env Env) string {
	dir := env.lookup("PI_CODING_AGENT_DIR")
	if dir == "" {
		dir = filepath.Join(env.Home, ".pi", "agent")
	}
	return filepath.Join(dir, "extensions", "atrium.js")
}

func piLaunch(env Env, _ string) (string, error) {
	p := piExtensionPath(env)
	if cur, err := os.ReadFile(p); err == nil && bytes.Equal(cur, piExtension) {
		return "", nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, piExtension, 0o644); err != nil {
		return "", err
	}
	return "wrote atrium's pi extension to " + filepath.ToSlash(p), nil
}
