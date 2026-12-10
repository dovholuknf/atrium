package daemon

import (
	"encoding/json"
	"testing"

	"github.com/dovholuknf/atrium/internal/store"
)

const guardTestCmd = "/x/atrium hook --event subagents"

// subagentsPre is the command of the Agent|Task PreToolUse entry in a launch's settings, or empty.
func subagentsPre(t *testing.T, raw string) string {
	t.Helper()
	var doc struct {
		Hooks struct {
			PreToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	for _, e := range doc.Hooks.PreToolUse {
		if e.Matcher == "Agent|Task" && len(e.Hooks) == 1 {
			return e.Hooks[0].Command
		}
	}
	return ""
}

func TestUserRunsGuard(t *testing.T) {
	const fold = `"hooks":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":"/b/atrium hook --event pre-tool-all"}]}]}`
	const own = `"hooks":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":"/b/atrium hook --event pre-tool-use"}]}]}`
	cases := []struct {
		user, room string
		want       bool
	}{
		{``, "on", false},
		{`not json`, "on", false},
		{`{` + fold + `}`, "", false},
		{`{` + fold + `}`, "on", true},
		{`{` + own + `,"env":{"ATRIUM_GUARD":"1"}}`, "", true},
		{`{` + own + `,"env":{"ATRIUM_GUARD":"off"}}`, "on", false},
		{`{"env":{"ATRIUM_GUARD":"on"}}`, "on", false},
		{`{"hooks":{"PreToolUse":[{"hooks":[{"command":"/b/atrium hook --event permission"}]}]}}`, "on", false},
	}
	for _, c := range cases {
		if got := userRunsGuard([]byte(c.user), c.room); got != c.want {
			t.Errorf("%s with room ATRIUM_GUARD=%q: %v, want %v", c.user, c.room, got, c.want)
		}
	}
}

func TestSubagentsHookCommandStepsAsideForTheUsersGuard(t *testing.T) {
	t.Setenv("ATRIUM_GUARD", "")
	if got := subagentsHookCommand(nil); got == "" {
		t.Fatal("no settings.json, no guard hook")
	}
	user := `{"env":{"ATRIUM_GUARD":"on"},"hooks":{"PreToolUse":[{"hooks":[{"command":"/b/atrium hook --event pre-tool-all"}]}]}}`
	if got := subagentsHookCommand([]byte(user)); got != "" {
		t.Fatalf("the user's own guard runs, and it still added %q", got)
	}
}

func TestEveryClaudeLaunchGetsTheSubagentsHook(t *testing.T) {
	claude := &store.Harness{ID: "claude", Cmd: "claude"}
	got := withLaunchHooks(claude, []string{"-p"}, "", guardTestCmd)
	if len(got) != 3 || got[0] != "--settings" || subagentsPre(t, got[1]) != guardTestCmd {
		t.Fatalf("non-lean launch got %q", got)
	}
	got = withLaunchHooks(claude, []string{"-p"}, "/x/atrium turn --event end", guardTestCmd)
	if subagentsPre(t, got[1]) != guardTestCmd {
		t.Fatalf("with the Stop hook too, got %q", got)
	}
	if got := withLaunchHooks(&store.Harness{ID: "gemini", Cmd: "gemini"}, []string{"-p"}, "", guardTestCmd); len(got) != 1 {
		t.Fatalf("a gemini launch got %q", got)
	}

	hk := testHooks()
	hk.subagentsHookCommand = func([]byte) string { return guardTestCmd }
	raw, err := leanSettings(nil, "", nil, hk)
	if err != nil || subagentsPre(t, raw) != guardTestCmd {
		t.Fatalf("lean launch: %s %v", raw, err)
	}
	hk.subagentsHookCommand = func([]byte) string { return "" }
	raw, err = leanSettings(nil, "", nil, hk)
	if err != nil || subagentsPre(t, raw) != "" {
		t.Fatalf("the user's guard runs, and lean added one: %s %v", raw, err)
	}
}

// lean_agents lifts the subagent rule for its named reviewers, with the hook in place.
func TestLeanAgentsStillLiftTheSubagentsHook(t *testing.T) {
	hk := testHooks()
	hk.subagentsHookCommand = func([]byte) string { return guardTestCmd }
	raw, err := leanSettings(nil, "", []string{"reviewer"}, hk)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Env map[string]string `json:"env"`
	}
	_ = json.Unmarshal([]byte(raw), &doc)
	if doc.Env["ATRIUM_ONLY_SUBAGENTS"] != "0" || subagentsPre(t, raw) == "" {
		t.Fatalf("lean_agents: %s", raw)
	}
}
