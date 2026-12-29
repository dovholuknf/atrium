package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexRolloutReadsPromptsAndRepliesOnly(t *testing.T) {
	t.Parallel()
	f, err := os.Open("testdata/codex-rollout.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	rs, ps, err := parseCodexRollout(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].Text != "READY" {
		t.Fatalf("replies %+v, want the one READY (tool calls and the empty final are not replies)", rs)
	}
	if len(ps) != 1 || !strings.HasPrefix(ps[0].Text, "Reply READY") || ps[0].Kind != PromptOperator {
		t.Fatalf("prompts %+v, want the one operator prompt and not the environment context", ps)
	}
	if !ps[0].At.Before(rs[0].At) {
		t.Fatalf("prompt %v is not before reply %v", ps[0].At, rs[0].At)
	}
}

func TestCodexRolloutFoundByItsSessionID(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "11", "25")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "rollout-2026-11-25T09-16-27-01a21310-a347.jsonl")
	if err := os.WriteFile(want, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := codexRollout(home, "01a21310-a347"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := codexRollout(home, "01a21310-ffff"); got != "" {
		t.Fatalf("another session got %q", got)
	}
}

func TestCodexRolloutKeepsAPeerPromptApart(t *testing.T) {
	t.Parallel()
	line := `{"timestamp":"2026-11-25T14:16:30.467Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"[atrium] hi"}]}}}`
	_, p, ok := codexLine([]byte(line))
	if !ok || p == nil || p.Kind != PromptPeer {
		t.Fatalf("got %+v %v", p, ok)
	}
}
