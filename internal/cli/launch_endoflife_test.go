package cli

import "testing"

// A script that sends neither flag launches as it did before the flags existed, from an agent's shell or a human's.
func TestLaunchWithNoEndOfLifeFlagIsNeverRefused(t *testing.T) {
	for _, agent := range []string{"boss", ""} {
		t.Setenv("ATRIUM_AGENT_NAME", agent)
		o := launchOpts{reportTo: "boss"}
		launchEndOfLife(&o)
		if len(o.tags) != 0 {
			t.Errorf("agent %q: tags = %v, want none added", agent, o.tags)
		}
	}
}

func TestStayOpenBecomesTheKeepOpenTag(t *testing.T) {
	o := launchOpts{stayOpen: true}
	launchEndOfLife(&o)
	if len(o.tags) != 1 || o.tags[0] != "atrium:keep-open" {
		t.Errorf("--stay-open tags = %v, want the keep-open tag", o.tags)
	}
}
