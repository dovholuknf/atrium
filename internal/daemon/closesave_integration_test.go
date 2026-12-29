//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAKeptHomeNamesTheFullPathOfItsCheckout(t *testing.T) {
	for _, sub := range []string{"", "work/repo"} {
		dir := t.TempDir()
		checkout := filepath.Join(dir, filepath.FromSlash(sub))
		if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		files, why := homeLooseFiles(dir)
		if len(files) != 0 || !strings.HasSuffix(why, " "+filepath.ToSlash(checkout)) {
			t.Errorf("checkout at %q: files %v, why %q, want it to end in %s", sub, files, why, filepath.ToSlash(checkout))
		}
	}
}
