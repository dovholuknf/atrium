package daemon

import (
	"strings"
	"testing"
)

func TestABoardFileLinkInASayGetsTheFetchOnceAndTheTextStays(t *testing.T) {
	doc := "http://atrium.ziti/d/three-patches"
	page := "http://atrium.ziti/room/sg4/01a2/files/out/0002.patch"
	text := "patches at " + doc + ", and the second at " + page + ". the board is http://atrium.ziti/#card=x&walk=/a " +
		"and again " + doc
	got := withBoardLinkHints(text)
	if !strings.HasPrefix(got, text) {
		t.Fatalf("the text changed: %q", got)
	}
	for _, want := range []string{"atrium drop get '" + doc + "'", "atrium drop get '" + page + "'"} {
		if strings.Count(got, want) != 1 {
			t.Fatalf("want %q once in %q", want, got)
		}
	}
	if strings.Contains(got, "drop get 'http://atrium.ziti/#") {
		t.Fatalf("a walk link got a fetch: %q", got)
	}
	if again := withBoardLinkHints(got); again != got {
		t.Fatalf("a second pass changed it: %q", again)
	}
	for _, plain := range []string{"no links here", "see https://github.com/x/y/pull/3", "http://atrium.ziti/d/"} {
		if withBoardLinkHints(plain) != plain {
			t.Fatalf("%q gained a fetch", plain)
		}
	}
	if withFetchLine(withFetchLine("task")) != "task\n\n"+fetchLine {
		t.Fatal("the fetch line is not added once")
	}
}
