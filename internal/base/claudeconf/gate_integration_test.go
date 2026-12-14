//go:build integration

package claudeconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testExe = "C:/tools/atrium.exe"

const dotfilesGate = "pwsh -NoProfile -File C:/Users/claude/.claude/hooks/atrium-perm-hook.ps1"

func gateRow(t *testing.T, rep *HookReport) HookStatus {
	t.Helper()
	for _, h := range rep.Hooks {
		if h.Event == permissionEvent {
			return h
		}
	}
	t.Fatal("no permission row in the report")
	return HookStatus{}
}

// hooksOf digs the registered command maps for one hook name out of a written file.
func hooksOf(t *testing.T, path, hook string) []map[string]any {
	t.Helper()
	doc := readSettings(t, path)
	var out []map[string]any
	all, _ := doc["hooks"].(map[string]any)
	entries, _ := all[hook].([]any)
	for _, e := range entries {
		list, _ := e.(map[string]any)["hooks"].([]any)
		for _, h := range list {
			out = append(out, h.(map[string]any))
		}
	}
	return out
}

func timeoutFor(t *testing.T, path, hook, contains string) (float64, bool) {
	t.Helper()
	for _, h := range hooksOf(t, path, hook) {
		if s, _ := h["command"].(string); strings.Contains(s, contains) {
			n, ok := h["timeout"].(float64)
			return n, ok
		}
	}
	t.Fatalf("no %s command containing %q", hook, contains)
	return 0, false
}

func TestInstallAllWritesTheGateWithADayTimeout(t *testing.T) {
	path := withHome(t, "")
	rep, _, err := Install(testExe)
	if err != nil {
		t.Fatal(err)
	}
	g := gateRow(t, rep)
	if !g.Installed || g.TimeoutShort || g.Other != "" {
		t.Fatalf("gate row after install all: %+v", g)
	}
	if n, ok := timeoutFor(t, path, "PreToolUse", "--event "+foldedArg); !ok || n != 86400 {
		t.Fatalf("gate timeout is %v (present %v), wanted 86400", n, ok)
	}
	if rep.Missing != 0 {
		t.Fatalf("missing is %d after install all", rep.Missing)
	}
}

func TestEveryOtherHookGetsNoTimeout(t *testing.T) {
	path := withHome(t, "")
	if _, _, err := Install(testExe); err != nil {
		t.Fatal(err)
	}
	for _, w := range WantedHooks {
		if w.Event == permissionEvent || w.Optional {
			continue
		}
		if w.Timeout != 0 {
			t.Fatalf("%s has a wanted timeout of %d", w.Event, w.Timeout)
		}
		for _, h := range hooksOf(t, path, w.Hook) {
			if s, _ := h["command"].(string); strings.Contains(s, "--event "+w.Arg) {
				if _, has := h["timeout"]; has {
					t.Fatalf("%s was written with a timeout", w.Event)
				}
			}
		}
	}
}

func TestAShortGateTimeoutIsDriftAndInstallRaisesItKeepingTheMatcher(t *testing.T) {
	path := withHome(t, `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command",`+
		`"command":"`+testExe+` hook --event permission","timeout":60}]}]}}`)

	rep, err := Inspect(testExe)
	if err != nil {
		t.Fatal(err)
	}
	g := gateRow(t, rep)
	if !g.Installed || !g.TimeoutShort {
		t.Fatalf("a 60s gate should be installed and timeout_short: %+v", g)
	}
	// Every other row is missing too, so only check the gate adds one.
	if rep.Missing != wantedCount() {
		t.Fatalf("missing is %d, wanted %d", rep.Missing, wantedCount())
	}

	if _, res, err := InstallOnly(testExe, []string{permissionEvent}); err != nil || !res.Changed {
		t.Fatalf("install: changed=%v err=%v", res.Changed, err)
	}
	if n, _ := timeoutFor(t, path, "PreToolUse", "--event permission"); n != 86400 {
		t.Fatalf("timeout is %v after install, wanted 86400", n)
	}
	doc := readSettings(t, path)
	entry := doc["hooks"].(map[string]any)["PreToolUse"].([]any)[0].(map[string]any)
	if entry["matcher"] != "Bash" {
		t.Fatalf("the matcher was lost: %v", entry["matcher"])
	}
}

func TestAMissingGateTimeoutIsDrift(t *testing.T) {
	withHome(t, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command",`+
		`"command":"`+testExe+` hook --event permission"}]}]}}`)
	rep, _ := Inspect(testExe)
	if !gateRow(t, rep).TimeoutShort {
		t.Fatal("a gate with no timeout should be timeout_short")
	}
}

func TestALongerGateTimeoutIsLeftAloneAndWritesNothing(t *testing.T) {
	path := withHome(t, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command",`+
		`"command":"`+testExe+` hook --event permission","timeout":90000}]}]}}`)

	rep, _ := Inspect(testExe)
	if gateRow(t, rep).TimeoutShort {
		t.Fatal("90000 is longer than wanted and is not drift")
	}
	_, res, err := InstallOnly(testExe, []string{permissionEvent})
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || res.Backup != "" {
		t.Fatalf("an already right gate was rewritten: %+v", res)
	}
	if n, _ := timeoutFor(t, path, "PreToolUse", "--event permission"); n != 90000 {
		t.Fatalf("timeout became %v", n)
	}
}

// gateCommands is every PreToolUse command that gates permission, script or ours.
func gateCommands(t *testing.T, path string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, h := range hooksOf(t, path, "PreToolUse") {
		if s, _ := h["command"].(string); strings.Contains(s, "--event permission") ||
			strings.Contains(s, "--event "+foldedArg) || strings.Contains(s, dotfilesGateMarker) {
			out = append(out, h)
		}
	}
	return out
}

func TestTheDotfilesGateIsStaleAndInstallAllReplacesIt(t *testing.T) {
	path := withHome(t, `{"hooks":{"PreToolUse":[{"matcher":"","hooks":[`+
		`{"type":"command","command":"`+dotfilesGate+`","timeout":86400},`+
		`{"type":"command","command":"powershell.exe -File C:/x/pre-tool-use-hook.ps1","timeout":5}]}]}}`)

	rep, err := Inspect(testExe)
	if err != nil {
		t.Fatal(err)
	}
	g := gateRow(t, rep)
	if !g.Installed || !g.Stale || g.Found != dotfilesGate || g.Other == "" || g.TwoGates {
		t.Fatalf("gate row with the script registered: %+v", g)
	}
	if rep.Missing != wantedCount() {
		t.Fatalf("missing is %d, wanted %d: the script counts as drift", rep.Missing, wantedCount())
	}

	after, _, err := Install(testExe)
	if err != nil {
		t.Fatal(err)
	}
	if after.Missing != 0 || after.TwoGates {
		t.Fatalf("after install all: missing %d, two gates %v", after.Missing, after.TwoGates)
	}
	gates := gateCommands(t, path)
	if len(gates) != 1 || gates[0]["command"] != testExe+" hook --event "+foldedArg {
		t.Fatalf("wanted atrium's gate alone in place of the script, got %v", gates)
	}
	if gates[0]["timeout"] != float64(86400) {
		t.Fatalf("the script's timeout was not kept: %v", gates[0]["timeout"])
	}
	// Replaced in place: still first, and the operator's own hook beside it survives.
	first, _ := hooksOf(t, path, "PreToolUse")[0]["command"].(string)
	if !strings.Contains(first, "--event "+foldedArg) {
		t.Fatalf("the gate moved: first command is %q", first)
	}
	if _, ok := timeoutFor(t, path, "PreToolUse", "pre-tool-use-hook.ps1"); !ok {
		t.Fatal("the operator's own PreToolUse hook lost its timeout")
	}
}

func TestInstallingTheGateByNameReplacesTheScript(t *testing.T) {
	path := withHome(t, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"`+dotfilesGate+
		`","timeout":86400}]}]}}`)
	if _, res, err := InstallOnly(testExe, []string{permissionEvent}); err != nil || !res.Changed {
		t.Fatalf("install by name: changed=%v err=%v", res.Changed, err)
	}
	gates := gateCommands(t, path)
	if len(gates) != 1 || gates[0]["command"] != testExe+" hook --event permission" {
		t.Fatalf("wanted atrium's gate alone, got %v", gates)
	}
}

func TestBothGatesRegisteredIsReportedAndInstallDropsTheScript(t *testing.T) {
	path := withHome(t, `{"hooks":{"PreToolUse":[`+
		`{"matcher":"","hooks":[{"type":"command","command":"`+dotfilesGate+`","timeout":86400}]},`+
		`{"matcher":"","hooks":[{"type":"command","command":"`+testExe+` hook --event permission","timeout":86400}]}]}}`)
	rep, err := Inspect(testExe)
	if err != nil {
		t.Fatal(err)
	}
	g := gateRow(t, rep)
	if !rep.TwoGates || !g.TwoGates || g.Found != testExe+" hook --event permission" {
		t.Fatalf("two gates were not reported against atrium's row: %+v", g)
	}

	if _, res, err := InstallOnly(testExe, []string{permissionEvent}); err != nil || !res.Changed {
		t.Fatalf("install by name: changed=%v err=%v", res.Changed, err)
	}
	gates := gateCommands(t, path)
	if len(gates) != 1 || gates[0]["command"] != testExe+" hook --event permission" {
		t.Fatalf("wanted atrium's gate alone, got %v", gates)
	}
	// The entry the script sat alone in goes with it.
	if n := len(readSettings(t, path)["hooks"].(map[string]any)["PreToolUse"].([]any)); n != 1 {
		t.Fatalf("%d PreToolUse entries left, wanted 1", n)
	}
	if after, _ := Inspect(testExe); after.TwoGates || gateRow(t, after).TwoGates {
		t.Fatal("two gates still reported after install")
	}
}

func TestTheCodexTargetUsesNativeGate(t *testing.T) {
	w, ok := eventForTarget(Codex, permissionEvent)
	if !ok || w.Hook != "PermissionRequest" || w.Timeout != gateTimeout {
		t.Fatalf("codex native gate: %+v, found %v", w, ok)
	}
}

func preToolCommands(t *testing.T, path string) []string {
	t.Helper()
	var out []string
	for _, h := range hooksOf(t, path, "PreToolUse") {
		s, _ := h["command"].(string)
		out = append(out, s)
	}
	return out
}

func TestInstallFoldsTheGateToolStartAndTheGuardIntoOneHook(t *testing.T) {
	path := withHome(t, `{"hooks":{"PreToolUse":[{"matcher":"","hooks":[`+
		`{"type":"command","command":"`+testExe+` hook --event permission","timeout":86400},`+
		`{"type":"command","command":"`+testExe+` hook --event pre-tool-use"},`+
		`{"type":"command","command":"`+testExe+` hook --event tool-start"},`+
		`{"type":"command","command":"C:/x/mine.exe"}]}]}}`)

	rep, res, err := Install(testExe)
	if err != nil {
		t.Fatal(err)
	}
	got := preToolCommands(t, path)
	if len(got) != 2 || got[0] != testExe+" hook --event "+foldedArg || got[1] != "C:/x/mine.exe" {
		t.Fatalf("wanted the folded hook then the operator's own, got %q", got)
	}
	if n, ok := timeoutFor(t, path, "PreToolUse", "--event "+foldedArg); !ok || n != 86400 {
		t.Fatalf("the folded hook lost the gate's timeout: %v (present %v)", n, ok)
	}
	if !res.Changed || rep.Missing != 0 {
		t.Fatalf("changed %v, missing %d", res.Changed, rep.Missing)
	}
	for _, h := range rep.Hooks {
		if (h.Event == permissionEvent || h.Event == "tool-start") && (!h.Installed || h.Stale) {
			t.Fatalf("%s row after folding: %+v", h.Event, h)
		}
	}
	if _, again, err := Install(testExe); err != nil || again.Changed {
		t.Fatalf("a second install rewrote the folded hook: %+v, %v", again, err)
	}
}

func TestWatchOnlyLeavesToolStartUnfolded(t *testing.T) {
	path := withHome(t, "")
	if _, _, err := InstallOnly(testExe, []string{"tool-start"}); err != nil {
		t.Fatal(err)
	}
	if got := preToolCommands(t, path); len(got) != 1 || got[0] != testExe+" hook --event tool-start" {
		t.Fatalf("watch only wrote %q", got)
	}
}

func TestAGateUnderANarrowMatcherIsNotFolded(t *testing.T) {
	path := withHome(t, `{"hooks":{"PreToolUse":[`+
		`{"matcher":"Bash","hooks":[{"type":"command","command":"`+testExe+` hook --event permission","timeout":86400}]},`+
		`{"matcher":"","hooks":[{"type":"command","command":"`+testExe+` hook --event tool-start"}]}]}}`)
	if _, _, err := Install(testExe); err != nil {
		t.Fatal(err)
	}
	got := preToolCommands(t, path)
	if len(got) != 2 || got[0] != testExe+" hook --event permission" || got[1] != testExe+" hook --event tool-start" {
		t.Fatalf("a gate the operator narrowed was folded: %q", got)
	}
}

func TestCopilotFoldsItsPreToolUseIntoOneHookAndOldRowsUpgrade(t *testing.T) {
	withGitBash(t)
	home := t.TempDir()
	tg := CopilotAt(home)
	path := filepath.Join(home, "hooks", "atrium.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"hooks":{"PreToolUse":[{"matcher":"","hooks":[` +
		`{"type":"command","command":"` + testExe + ` hook --event permission --runner copilot","timeout":86400},` +
		`{"type":"command","command":"` + testExe + ` hook --event tool-start --runner copilot"}]}]}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, _, err := InstallOnlyTarget(tg, testExe, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := preToolCommands(t, path)
	if len(got) != 1 || !strings.Contains(got[0], "--event "+foldedArg+" --runner copilot") {
		t.Fatalf("wanted one folded copilot hook, got %q", got)
	}
	if rep.Missing != 0 {
		t.Fatalf("missing %d after the upgrade: %+v", rep.Missing, rep.Hooks)
	}
}

func TestSplitPreToolRowsReadStaleAndTheFixFoldsThem(t *testing.T) {
	path := withHome(t, `{"hooks":{"PreToolUse":[{"matcher":"","hooks":[`+
		`{"type":"command","command":"`+testExe+` hook --event permission","timeout":86400},`+
		`{"type":"command","command":"`+testExe+` hook --event pre-tool-use"},`+
		`{"type":"command","command":"`+testExe+` hook --event tool-start"}]}]}}`)
	withMachineRoom(t, "")

	rep, err := Inspect(testExe)
	if err != nil {
		t.Fatal(err)
	}
	stale := 0
	for _, h := range rep.Hooks {
		if h.Hook == "PreToolUse" && !h.Installed {
			t.Fatalf("%s row reads missing on split rows: %+v", h.Event, h)
		}
		if h.Event == permissionEvent || h.Event == "tool-start" {
			if !h.Stale {
				t.Fatalf("%s row reads current on split rows: %+v", h.Event, h)
			}
			stale++
		}
	}
	if stale != 2 {
		t.Fatalf("stale %d", stale)
	}
	for _, h := range rep.Hooks {
		if h.Stale && !h.Fold {
			t.Fatalf("%s row is stale for a reason other than the fold: %+v", h.Event, h)
		}
	}
	if len(rep.FoldRows) != 3 || rep.FoldRows[0] != testExe+" hook --event permission" || rep.FoldInto != testExe+" hook --event "+foldedArg {
		t.Fatalf("the report does not name the rows the fix replaces: %q into %q", rep.FoldRows, rep.FoldInto)
	}

	if _, _, err := Install(testExe); err != nil {
		t.Fatal(err)
	}
	if got := preToolCommands(t, path); len(got) != 1 || got[0] != testExe+" hook --event "+foldedArg {
		t.Fatalf("wanted the one folded row, got %q", got)
	}
	rep, err = Inspect(testExe)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rep.Hooks {
		if h.Hook == "PreToolUse" && (!h.Installed || h.Stale) {
			t.Fatalf("%s row after the fix: %+v", h.Event, h)
		}
	}
}

func TestSplitRowsSayWhyTheyAreStaleAndWhatTheFixLeaves(t *testing.T) {
	withHome(t, `{"hooks":{"PreToolUse":[{"matcher":"","hooks":[`+
		`{"type":"command","command":"`+testExe+` hook --event permission","timeout":86400},`+
		`{"type":"command","command":"`+testExe+` hook --event pre-tool-use"},`+
		`{"type":"command","command":"`+testExe+` hook --event tool-start"}]}]}}`)
	withMachineRoom(t, "")

	rep, err := Inspect(testExe)
	if err != nil {
		t.Fatal(err)
	}
	if rep.FoldWhy != foldReason(3) || !strings.Contains(rep.FoldWhy, "instead of 3") {
		t.Fatalf("fold reason %q", rep.FoldWhy)
	}
	for _, h := range rep.Hooks {
		if h.Fold && h.Reason != rep.FoldWhy {
			t.Fatalf("%s row says %q", h.Event, h.Reason)
		}
	}
	var out []string
	for _, r := range rep.Rows {
		if r.Hook == "PreToolUse" {
			if !r.Out || r.Reason != rep.FoldWhy {
				t.Fatalf("found row %+v", r)
			}
			out = append(out, r.Command)
		}
	}
	if len(out) != 3 {
		t.Fatalf("found PreToolUse rows %q", out)
	}
	var want []HookRow
	for _, r := range rep.Wants {
		if r.Hook == "PreToolUse" {
			want = append(want, r)
		}
	}
	if len(want) != 1 || !want[0].New || want[0].Command != rep.FoldInto {
		t.Fatalf("wanted PreToolUse rows %+v", want)
	}
}

func TestARowForAnotherBinarySaysSo(t *testing.T) {
	withHome(t, `{"hooks":{"PostToolUse":[{"matcher":"","hooks":[`+
		`{"type":"command","command":"C:/src/old/atrium.exe hook --event tool-end"}]}]}}`)
	withMachineRoom(t, "")

	rep, err := Inspect(testExe)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rep.Hooks {
		switch {
		case h.Event == "tool-end" && !strings.Contains(h.Reason, "another program"):
			t.Fatalf("tool-end says %q", h.Reason)
		case !h.Installed && !h.Optional && !strings.HasPrefix(h.Reason, "not in the file"):
			t.Fatalf("%s says %q", h.Event, h.Reason)
		}
	}
}

func TestAFixSaysWhatItChangedWithTheSameReasons(t *testing.T) {
	withHome(t, `{"hooks":{"PreToolUse":[{"matcher":"","hooks":[`+
		`{"type":"command","command":"`+testExe+` hook --event permission","timeout":86400},`+
		`{"type":"command","command":"`+testExe+` hook --event pre-tool-use"},`+
		`{"type":"command","command":"`+testExe+` hook --event tool-start"}]}],`+
		`"PostToolUse":[{"matcher":"","hooks":[`+
		`{"type":"command","command":"C:/src/old/atrium.exe hook --event tool-end"}]}]}}`)
	withMachineRoom(t, "")

	_, res, err := Install(testExe)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(res.Changes, "\n")
	if !strings.Contains(all, "3 old rows (permission, pre-tool-use, tool-start) became 1 row (pre-tool-all).") {
		t.Fatalf("changes %q", res.Changes)
	}
	if !strings.Contains(all, "Replaced the PostToolUse row for tool-end: it runs another program") {
		t.Fatalf("changes %q", res.Changes)
	}
	if !strings.Contains(all, "Added 8 missing rows (start, end, ") {
		t.Fatalf("changes %q", res.Changes)
	}
}
