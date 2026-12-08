package link

import "testing"

func TestHubAskPath(t *testing.T) {
	for _, c := range []struct {
		path string
		want bool
	}{
		{"/_hub/backlog", true},
		{"/_hub/backlog?status=open", true},
		{"/_hub/backlog/r-001", true},
		{"/_hub/backlog/r-001/status", true},
		{"/_hub/reports", true},
		{"/_hub/reports?limit=5", true},
		{"/_hub/reports/r-001", true},
		{"/_hub/backlog?q=a%20b", true},
		{"/_hub/items", true},
		{"/_hub/items?state=blocked", true},
		{"/_hub/items/it-1", true},
		{"/_hub/items/sync", true},
		{"/_hub/items/%2e%2e/rooms", false},
		{"/_hub/itemsx", false},
		{"/_hub/merge", true},
		{"/_hub/merge?open=1", true},
		{"/_hub/merge/12/cancel", true},
		{"/_hub/merge/report", true},
		{"/_hub/merge/room", false},
		{"/_hub/merge/land", false},
		{"/_hub/merge/12", true},
		{"/_hub/merge/0", false},
		{"/_hub/merge/anything", false},
		{"/_hub/merge/12/other", false},
		{"/_hub/mergex", false},
		{"/_hub/move", true},
		{"/_hub/move/mv-0123abcd", true},
		{"/_hub/move/", false},
		{"/_hub/move/mv-1/x", false},
		{"/_hub/move/mv-1/undo", true},
		{"/_hub/move/mv-1/undo/x", false},
		{"/_hub/movex", false},
		{"/_hub/flow/items/f-x", true},
		{"/_hub/flow/roles?role=orchestrator", true},
		{"/_hub/flowx", false},
		{"/_hub/backlog/follow", false},
		{"/_hub/backlog/follow/", false},
		{"/_hub/backlog/follow?x=1", false},
		{"/_hub/backlog/%2e%2e/rooms", false},
		{"/_hub/backlog/%2E%2E/rooms", false},
		{"/_hub/backlog/..%2frooms", false},
		{"/_hub/backlog/../rooms", false},
		{"/_hub/backlog/./r-001", false},
		{"/_hub/backlog//r-001", false},
		{"//_hub/backlog", false},
		{"/_hub/backlog/", false},
		{"/_hub/backlog\\r-001", false},
		{"/_hub/rooms", false},
		{"/_hub/backlogs", false},
		{"/v1/tasks", false},
		{"", false},
	} {
		if got := hubAskPath(c.path); got != c.want {
			t.Errorf("hubAskPath(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

func TestFlowAskWriteKeepsRolesRepoMockStagesAndEpochOnTheHub(t *testing.T) {
	for path, want := range map[string]bool{
		"/_hub/flow/items/f-x": true, "/_hub/flow/mock-reviews/f-x": true, "/_hub/flow/checks": true,
		"/_hub/flow/deploys": true, "/_hub/flow/roles": false, "/_hub/flow/repo": false, "/_hub/flow/mock-stages": false,
		"/_hub/flow/epoch": false, "/_hub/flow": false, "/_hub/backlog": true,
	} {
		if got := flowAskWrite(path); got != want {
			t.Errorf("flowAskWrite(%q) = %v, want %v", path, got, want)
		}
	}
}
