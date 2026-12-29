//go:build integration

package api

import (
	"os"
	"path/filepath"
	"testing"
)

// Point 24: claude keeps its conversations in CLAUDE_CONFIG_DIR when that is set.
func TestSessionExistsHonorsClaudeConfigDir(t *testing.T) {
	conf := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", conf)
	dir := filepath.Join(conf, "projects", "D--atrium-home-agents-test-agent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "conv.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{"D:/atrium/home/agents/test-agent", `d:\atrium\home\agents\test-agent`} {
		if !SessionExists(cwd, "conv") {
			t.Errorf("%s: the conversation was not found", cwd)
		}
	}
}
