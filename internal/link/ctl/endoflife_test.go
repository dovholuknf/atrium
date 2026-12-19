package ctl

import (
	"strings"
	"testing"
)

func TestALaunchByAnAgentMustSayHowTheWorkEnds(t *testing.T) {
	why := EndOfLifeRefusal("orchestrator", false, false, false, []string{"pr"})
	if !strings.Contains(why, "close_when_done") || !strings.Contains(why, "stay_open") {
		t.Fatalf("refusal = %q, want it to name both choices", why)
	}
}

func TestALaunchThatSaysHowTheWorkEndsIsNotRefused(t *testing.T) {
	cases := map[string]func() string{
		"close_when_done": func() string { return EndOfLifeRefusal("a", true, false, false, nil) },
		"stay_open":       func() string { return EndOfLifeRefusal("a", false, true, false, nil) },
		"resident":        func() string { return EndOfLifeRefusal("a", false, false, true, nil) },
		"keep-open tag":   func() string { return EndOfLifeRefusal("a", false, false, false, []string{"atrium:keep-open"}) },
		"investigation":   func() string { return EndOfLifeRefusal("a", false, false, false, []string{"atrium:investigation"}) },
		"a human":         func() string { return EndOfLifeRefusal("", false, false, false, nil) },
	}
	for name, f := range cases {
		if why := f(); why != "" {
			t.Errorf("%s was refused: %s", name, why)
		}
	}
}
