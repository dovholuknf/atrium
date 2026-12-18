package deployready

import (
	"context"
	"errors"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

type missingGit struct{ calls int }

func (g *missingGit) Git(context.Context, string, gitexec.Op) (string, error) {
	g.calls++
	return "", errors.New("exit status 128")
}

func (g *missingGit) GitInput(ctx context.Context, dir string, _ []byte, op gitexec.Op) (string, error) {
	return g.Git(ctx, dir, op)
}

// g-013: a verdict naming a range the checkout lacks was read again by git on every pass, a rev-list exiting 128 each time.
func TestARangeTheCheckoutLacksIsAskedOnce(t *testing.T) {
	g := &missingGit{}
	c := &Checker{Git: g, Branch: "claude/main"}
	spec := "deadbeef..cafebabe"
	for i := 0; i < 3; i++ {
		if _, _, err := c.cover(context.Background(), spec); err == nil {
			t.Fatal("a range the checkout lacks answered no error")
		}
	}
	if g.calls != 1 {
		t.Fatalf("git was asked %d times for one missing range", g.calls)
	}
	c.covers[spec] = coverResult{err: errors.New("x")}
	if _, _, _ = c.cover(context.Background(), spec); g.calls != 2 {
		t.Fatalf("an expired failure was not read again: %d calls", g.calls)
	}
}
