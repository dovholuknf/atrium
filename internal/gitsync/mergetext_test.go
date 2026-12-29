package gitsync

import (
	"strings"
	"testing"
)

func TestMergeCutKeepsTheHeadAndTheTail(t *testing.T) {
	long := "first line\n" + strings.Repeat("x\n", MergeOutputMax) + "--- FAIL: TestLast\n"
	got := MergeCut(long)
	if len(got) > MergeOutputMax || !strings.HasPrefix(got, "first line\n") || !strings.HasSuffix(got, "--- FAIL: TestLast\n") ||
		!strings.Contains(got, "bytes cut") {
		t.Fatalf("cut: %d bytes, head %q, tail %q", len(got), got[:20], got[len(got)-30:])
	}
	if MergeCut("short") != "short" {
		t.Fatal("a short output must be kept as it is")
	}
}

func TestMergeCleanLeavesOneLineOfText(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31mTestA\x1b[0m":     "TestA",
		"TestB\r":                  "TestB",
		"a\x00b\x07c":              "abc",
		"\x1b]0;title\x07TestC":    "TestC",
		"two\nlines":               "two lines",
		"plain (internal/link) ok": "plain (internal/link) ok",
	} {
		if got := MergeClean(in); got != want {
			t.Errorf("MergeClean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedKnownPassesOnlyAKnownFailure(t *testing.T) {
	known := "# Known failing\n\n- `TestRealSessionsKeepTheirText` flakes on a busy machine\n"
	if !RedKnown("--- FAIL: TestRealSessionsKeepTheirText (2s)\nFAIL\n", known) {
		t.Fatal("a known failure is red")
	}
	if RedKnown("--- FAIL: TestRealSessionsKeepTheirText (2s)\n--- FAIL: TestOther (0s)\n", known) {
		t.Fatal("an unknown failure beside a known one passed")
	}
	red := "--- FAIL: TestRealSessionsKeepTheirText (2s)\nFAIL\n"
	if !RedKnown(red+"FAILED go test (tags integration) ./internal/daemon\n", known) {
		t.Fatal("the go test step of a known failure is red")
	}
	if RedKnown(red+"panic: test timed out after 10m0s\nFAILED go test ./internal/daemon\n", known) {
		t.Fatal("a test timeout beside a known failure passed")
	}
	if RedKnown("FAILED node scripts/x.js\n", known) {
		t.Fatal("a red with no test named passed")
	}
	if !RedRerun("TestX took 31ms, over the 20ms unit budget") || RedRerun("--- FAIL: TestX") {
		t.Fatal("budget miss")
	}
}
