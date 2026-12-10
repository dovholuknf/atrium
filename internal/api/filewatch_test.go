package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A WATCH NEVER HOLDS THE FILE OR ITS FOLDERS: the file, then the folder, then its parent are deleted while a preview
// watches, and the watcher stops with its last subscriber.
func TestAWatchDoesNotBlockDeletingTheFileItsFolderOrItsParent(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	dir := filepath.Join(parent, "dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "a.md")
	if err := os.WriteFile(file, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fw fileWatches
	ch, cancel, err := fw.subscribe(file)
	if err != nil {
		t.Fatal(err)
	}
	next := func() string {
		t.Helper()
		select {
		case v := <-ch:
			return v
		case <-time.After(10 * time.Second):
			t.Fatal("the watch said nothing")
			return ""
		}
	}
	if next() == "gone" {
		t.Fatal("a file that is there was gone")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if v := next(); v != "gone" {
		t.Fatalf("a deleted file pushed %q", v)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("a watch blocked deleting its folder: %v", err)
	}
	if err := os.RemoveAll(parent); err != nil {
		t.Fatalf("a watch blocked deleting its folder's parent: %v", err)
	}
	cancel()
	fw.mu.Lock()
	n := len(fw.by)
	fw.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d watchers still run with no subscriber", n)
	}
}
