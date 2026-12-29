package api

import "testing"

func TestOnlyAFolderUnderTheCardRootIsInsideIt(t *testing.T) {
	for _, c := range []struct {
		goos, root, p string
		want          bool
	}{
		{"linux", "/w/cards", "/w/cards/agent2", true},
		{"linux", "/w/cards", "/w/cards", false},
		{"linux", "/w/cards", "/w/cards2/agent2", false},
		{"linux", "/w/cards", "/w/Cards/agent2", false},
		{"windows", `D:\Work\Cards`, "d:/work/cards/agent2", true},
		{"windows", `D:\Work\Cards`, `d:\WORK\cards\`, false},
		{"windows", `D:\Work\Cards`, "d:/work/cards2/agent2", false},
		{"windows", `D:\Work\Cards`, "e:/work/cards/agent2", false},
	} {
		if got := insideOn(c.goos, c.root, c.p); got != c.want {
			t.Errorf("%s: %s inside %s = %v, want %v", c.goos, c.p, c.root, got, c.want)
		}
	}
}
