package shared

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestHasDotGitRefusesAPathThatEscapes(t *testing.T) {
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !HasDotGit(filepath.ToSlash(d)) {
		t.Error("a checkout was not seen")
	}
	if HasDotGit(filepath.ToSlash(d) + "/sub/..") {
		t.Error("an escaping path was followed")
	}
}

func TestSamePathFoldsCaseOnlyWhereTheMachineDoes(t *testing.T) {
	folds := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if got := SamePath("C:/Work/x", "c:/work/X"); got != folds {
		t.Errorf("SamePath of two spellings = %v, this machine folds case = %v", got, folds)
	}
}
