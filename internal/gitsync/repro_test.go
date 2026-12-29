package gitsync

import "testing"

// Quality audit, pass 2 example 1: a failed step beside one known failing test is not "only known failures".
func TestReproRedKnownRefusesAFailedStepBesideAKnownTest(t *testing.T) {
	known := "- `TestRealSessionsKeepTheirText` flakes\n"
	out := "--- FAIL: TestRealSessionsKeepTheirText (2s)\nFAIL\nFAILED go build ./...\n"
	if RedKnown(out, known) {
		t.Fatal("a failed build step beside a known failing test was judged known")
	}
	out = "# pkg\nvet: x\nFAIL\tgithub.com/x/y [build failed]\n--- FAIL: TestRealSessionsKeepTheirText (2s)\n"
	if RedKnown(out, known) {
		t.Fatal("a package that failed to build beside a known failing test was judged known")
	}
}
