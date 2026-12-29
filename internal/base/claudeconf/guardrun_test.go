package claudeconf

import "testing"

func TestUserRunsGuard(t *testing.T) {
	const fold = `"hooks":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":"/b/atrium hook --event pre-tool-all"}]}]}`
	cases := []struct {
		user, room string
		want       bool
	}{
		{``, "on", false},
		{`not json`, "on", false},
		{`{` + fold + `}`, "", false},
		{`{` + fold + `}`, "on", true},
		{`{` + fold + `,"env":{"ATRIUM_GUARD":"off"}}`, "on", false},
		{`{"env":{"ATRIUM_GUARD":"on"}}`, "on", false},
	}
	for _, c := range cases {
		if got := UserRunsGuard([]byte(c.user), c.room); got != c.want {
			t.Errorf("%s with room ATRIUM_GUARD=%q: %v, want %v", c.user, c.room, got, c.want)
		}
	}
}
