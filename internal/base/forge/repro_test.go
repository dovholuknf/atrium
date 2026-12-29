package forge

import (
	"context"
	"testing"
)

// Report: pass 2, "Pull request diffs stay in a room's memory".
func TestReproRemoteKeepsDiffs(t *testing.T) {
	diff := make([]byte, 1<<20)
	r := NewRemote((&hubFake{pr: HubPR{Kind: "github", PR: &PR{}, Diff: diff}}).call)
	for n := 1; n <= 5; n++ {
		if _, err := r.Diff(context.Background(), Ref{Host: "github.com", Org: "o", Repo: "r", Number: n}); err != nil {
			t.Fatal(err)
		}
	}
	held := 0
	for _, v := range r.seen {
		held += len(v.Diff)
	}
	if held != 0 {
		t.Errorf("5 diffs were read and handed back, and the Remote still holds %d bytes of them", held)
	}
}
