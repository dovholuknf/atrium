//go:build integration

package cli

import (
	"strings"
	"testing"
)

func TestCIAsksTheHubThroughTheRoomAndSplitsTheRepo(t *testing.T) {
	b := &gitBoard{}
	gitSession(t, b)
	if _, err := runHuman(t, "ci", "runs", "git.corp.example/o/r", "--branch", "claude/x", "--limit", "3"); err != nil {
		t.Fatal(err)
	}
	if a := b.ci[0]; a["host"] != "git.corp.example" || a["org"] != "o" || a["repo"] != "r" || a["branch"] != "claude/x" ||
		a["limit"] != float64(3) {
		t.Errorf("asked = %v", a)
	}
}

func TestCIAnswersTheHubsSentenceAndAnOlderRoom(t *testing.T) {
	b := &gitBoard{ciErr: "gh is not logged in on the hub for github.com: run `gh auth login --hostname github.com` on the hub"}
	gitSession(t, b)
	if _, err := runHuman(t, "ci", "runs", "o/r"); err == nil || !strings.Contains(err.Error(), "gh auth login --hostname github.com` on the hub") {
		t.Errorf("err = %v", err)
	}
	b.old = true
	if _, err := runHuman(t, "ci", "runs", "o/r"); err == nil || !strings.Contains(err.Error(), "predates atrium ci") {
		t.Errorf("err = %v", err)
	}
}
