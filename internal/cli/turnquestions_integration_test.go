//go:build integration

package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

// The shape the orchestrator is told to end a turn with, which went unread.
const orchestratorTurn = `Batch two is merged on claude/main.

Open Questions:

---

1. Should sa21 land before sa25?
2. Do you want the tray built now,
   or after the chip has been used for a day?
3. Is 3 seconds the right dwell?
`

func TestOpenQuestionsReadsTheOrchestratorsBlock(t *testing.T) {
	got, block := openQuestions(orchestratorTurn)
	if !block {
		t.Fatal("the block was not found")
	}
	want := []string{
		"Should sa21 land before sa25?",
		"Do you want the tray built now, or after the chip has been used for a day?",
		"Is 3 seconds the right dwell?",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestOpenQuestionsShapes(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		want  []string
		block bool
	}{
		{"no block at all", "done. nothing to ask.", nil, false},
		{"bold heading, parens", "**Open Questions:**\n1) one\n2) two", []string{"one", "two"}, true},
		{"markdown heading", "## Open questions\n\n1. one", []string{"one"}, true},
		{"prose after the list ends it", "Open Questions:\n1. one\n\nI will wait.", []string{"one"}, true},
		{"the last block wins",
			"Open Questions:\n1. old\n\nquoted above. now:\n\nOpen Questions:\n1. new", []string{"new"}, true},
		{"a heading with nothing readable", "Open Questions:\n\nnone that I can phrase yet", nil, true},
		{"crlf line ends", "Open Questions:\r\n\r\n---\r\n\r\n1. one\r\n2. two\r\n", []string{"one", "two"}, true},
		{"numbered sub-items are not questions",
			"Open Questions:\n1. one\n   1. detail a\n   2. detail b\n2. two\n  1) more\n3. three",
			[]string{"one 1. detail a 2. detail b", "two 1) more", "three"}, true},
		{"the words mid-sentence are not a heading", "I have open questions: see below.\n1. no", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, block := openQuestions(c.text)
			if block != c.block || strings.Join(got, "|") != strings.Join(c.want, "|") {
				t.Fatalf("got %q block=%v, want %q block=%v", got, block, c.want, c.block)
			}
		})
	}
}

// Six questions with four numbered sub-items among them is six, and numbers outside the block do not count.
func TestOpenQuestionsCountSixNotTen(t *testing.T) {
	text := "Findings:\n1. a finding\n2. another\n\nOpen Questions:\n\n" +
		"1. first?\n2. second?\n   1. option a\n   2. option b\n3. third?\n4. fourth?\n" +
		"   1. option c\n   2. option d\n5. fifth?\n6. sixth?\n"
	got, block := openQuestions(text)
	if !block || len(got) != 6 {
		t.Fatalf("got %d %q block=%v, want 6", len(got), got, block)
	}
}

// A reply that lists 18 questions keeps all 18, so the card's count matches it.
func TestOpenQuestionsKeepsEighteen(t *testing.T) {
	var b strings.Builder
	b.WriteString("Open Questions:\n\n---\n\n")
	for i := 1; i <= 18; i++ {
		fmt.Fprintf(&b, "%d. question %d?\n", i, i)
	}
	got, block := openQuestions(b.String())
	if !block || len(got) != 18 || got[17] != "question 18?" {
		t.Fatalf("got %d %q block=%v, want 18", len(got), got, block)
	}
}

func TestOpenQuestionsAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("Open Questions:\n")
	for i := 0; i < store.MaxTurnQuestions+5; i++ {
		b.WriteString("1. " + strings.Repeat("é", store.MaxQuestion) + "\n")
	}
	got, _ := openQuestions(b.String())
	if len(got) != store.MaxTurnQuestions {
		t.Fatalf("kept %d, want %d", len(got), store.MaxTurnQuestions)
	}
	for _, q := range got {
		if len(q) > store.MaxQuestion+3 {
			t.Fatalf("a question of %d bytes", len(q))
		}
		if !strings.HasSuffix(q, "é...") {
			t.Fatal("cut in the middle of a character")
		}
	}
}

// A tool result after the last assistant text does not hide it.
func TestLastAssistantTextReadsTheTranscriptTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.jsonl")
	entry := func(role string, content any) string {
		raw, _ := json.Marshal(map[string]any{"type": role, "message": map[string]any{"role": role, "content": content}})
		return string(raw)
	}
	lines := []string{
		strings.Repeat("x", transcriptTail), // pushes the start off the tail
		entry("user", "do it"),
		entry("assistant", []map[string]any{{"type": "text", "text": "old turn"}}),
		entry("assistant", []map[string]any{
			{"type": "thinking", "thinking": "hmm"},
			{"type": "text", "text": orchestratorTurn},
		}),
		entry("assistant", []map[string]any{{"type": "tool_use", "name": "Bash"}}),
		`not json at all`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := lastAssistantText(path)
	if !strings.Contains(got, "Should sa21 land") {
		t.Fatalf("got %q", got)
	}
	if lastAssistantText(filepath.Join(dir, "missing.jsonl")) != "" {
		t.Fatal("a missing transcript produced text")
	}
}

// The payload's own message wins over the transcript, and neither leaves the
// hook: only the questions are posted.
func TestTheStopHookPostsOnlyTheQuestions(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	payload, _ := json.Marshal(map[string]any{
		"cwd": "/w", "session_id": "s1", "hook_event_name": "Stop",
		"last_assistant_message": orchestratorTurn,
	})
	restore := withStdin(t, string(payload))
	defer restore()
	t.Setenv("ATRIUM_PERM_GATE", "")

	if got := turnEnded(srv.URL, "end", "orchestrator", ""); got != keepGoing {
		t.Fatalf("the hook printed %q", got)
	}
	qs, _ := body["questions"].([]any)
	if len(qs) != 3 || body["questions_block"] != true || body["questions_known"] != true {
		t.Fatalf("posted %v", body)
	}
	for k, v := range body {
		if s, ok := v.(string); ok && strings.Contains(s, "Batch two") {
			t.Fatalf("the message itself was posted under %q", k)
		}
	}
}

// No message and no transcript: the questions are unknown, and the turn still
// ends normally.
func TestTheStopHookSaysUnknownWithNoText(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	restore := withStdin(t, `{"cwd":"/w","hook_event_name":"Stop","transcript_path":"/nope/t.jsonl"}`)
	defer restore()
	t.Setenv("ATRIUM_PERM_GATE", "")

	if got := turnEnded(srv.URL, "end", "orchestrator", ""); got != keepGoing {
		t.Fatalf("the hook printed %q", got)
	}
	if body["questions_known"] != false {
		t.Fatalf("posted %v", body)
	}
}

// A turn started by Claude Code, a finished background shell, is its own and rings nobody. A human's prompt, a
// peer's say, a slash command, and a transcript that cannot be read are not.
func TestOwnTurnReadsTheLastRealPrompt(t *testing.T) {
	dir := t.TempDir()
	entry := func(role string, content any) string {
		raw, _ := json.Marshal(map[string]any{"type": role, "message": map[string]any{"role": role, "content": content}})
		return string(raw)
	}
	text := func(s string) []map[string]any { return []map[string]any{{"type": "text", "text": s}} }
	toolResult := []map[string]any{{"type": "tool_result", "content": "ok"}}
	cases := []struct {
		name  string
		lines []string
		want  bool
	}{
		{"task notification", []string{entry("user", "do it"), entry("assistant", text("waiting")),
			entry("user", "<task-notification>shell exited 0</task-notification>"), entry("assistant", text("done"))}, true},
		{"task notification in a block", []string{entry("user", text("<task-notification>x</task-notification>")),
			entry("assistant", text("done"))}, true},
		{"tool results inside the own turn do not hide it", []string{entry("user", "<task-notification>x</task-notification>"),
			entry("assistant", []map[string]any{{"type": "tool_use", "name": "Bash"}}), entry("user", toolResult),
			entry("assistant", text("done"))}, true},
		{"human prompt", []string{entry("user", "<task-notification>x</task-notification>"), entry("assistant", text("a")),
			entry("user", "now fix the test"), entry("assistant", text("done"))}, false},
		{"human prompt with a reminder beside it", []string{entry("user", []map[string]any{
			{"type": "text", "text": "<system-reminder>x</system-reminder>"}, {"type": "text", "text": "fix it"}}),
			entry("assistant", text("done"))}, false},
		{"peer say", []string{entry("user", "[atrium] room-e/doer: ready"), entry("assistant", text("done"))}, false},
		{"slash command", []string{entry("user", "<command-name>/clear</command-name>"), entry("assistant", text("done"))}, false},
		{"no prompt at all", []string{entry("assistant", text("done"))}, false},
	}
	for _, c := range cases {
		path := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "-")+".jsonl")
		if err := os.WriteFile(path, []byte(strings.Join(c.lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ownTurn(path); got != c.want {
			t.Errorf("%s: ownTurn = %v, want %v", c.name, got, c.want)
		}
	}
	if ownTurn(filepath.Join(dir, "missing.jsonl")) || ownTurn("") {
		t.Error("an unreadable transcript was taken for an own turn")
	}
}

// A question that carries its context is longer than an ask, and none of it is cut on the way to the card.
func TestALongQuestionIsKeptWhole(t *testing.T) {
	item := "Point your agent instructions at agent-ubuntu instead of agentwsl (recommended)? agent-ubuntu is the WSL room " +
		"inside sg4vm, and it runs on the current build. A yes changes `$DOTFILES\\claude\\agentwsl.md` and the agentwsl " +
		"line in your global CLAUDE.md. Some cleanup is left: about 89 scripts still name `/home/claude`, the NetBox and " +
		"ziti-webrtc containers must be recreated, the gh and Claude logins were not copied, and venvs and node_modules " +
		"need a reinstall. Report: `D:\\git\\github\\dovholuknf\\atrium\\.uncommitted\\agentwsl-survey-1230.md`"
	if len(item) <= store.MaxAsk {
		t.Fatalf("the item is %d bytes, too short to prove anything", len(item))
	}
	got, _ := openQuestions("Open Questions:\n\n---\n\n1. " + item + "\n")
	if len(got) != 1 || got[0] != item {
		t.Fatalf("got %q", got)
	}
}
