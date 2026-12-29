//go:build integration

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTheLaunchFolderAndModeSaveAndReadBack(t *testing.T) {
	t.Parallel()
	srv, _, _ := fileServer(t)

	// The host's own separators: backslashes on a Windows host, slashes elsewhere, where a backslash is no separator.
	body, _ := json.Marshal(map[string]string{"launch_folder": filepath.FromSlash("C:/git/projects/"), "launch_mode": "Place"})
	if rec := settingsPost(t, srv, string(body)); rec.Code != http.StatusOK {
		t.Fatalf("saving answered %d: %s", rec.Code, rec.Body.String())
	}
	out := settingsGet(t, srv)
	if out["launch_folder"] != "C:/git/projects" || out["launch_mode"] != "place" {
		t.Fatalf("read back as %v and %v", out["launch_folder"], out["launch_mode"])
	}
	if rec := settingsPost(t, srv, `{"launch_mode":"copy","open_paths":"d:\\"}`); rec.Code != http.StatusOK {
		t.Fatalf("a post that left the folder out answered %d", rec.Code)
	}
	if out := settingsGet(t, srv); out["launch_folder"] != "C:/git/projects" || out["open_paths"] != "D:/" {
		t.Fatalf("a post that left the folder out read back %v, open_paths %v", out["launch_folder"], out["open_paths"])
	}
	if rec := settingsPost(t, srv, `{"launch_mode":"worktree"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown mode answered %d", rec.Code)
	}
	if rec := settingsPost(t, srv, `{"launch_folder":"","launch_mode":""}`); rec.Code != http.StatusOK {
		t.Fatalf("clearing answered %d: %s", rec.Code, rec.Body.String())
	}
	if out := settingsGet(t, srv); out["launch_folder"] != "" || out["launch_mode"] != "" {
		t.Fatalf("cleared, read back as %v and %v", out["launch_folder"], out["launch_mode"])
	}
}

func TestLaunchFolderOfKeepsADriveRoot(t *testing.T) {
	for in, want := range map[string]string{"d:/": "d:/", "/": "/", " /home/me/git/ ": "/home/me/git", "": ""} {
		if got := launchFolderOf(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestADriveRootIsSavedAsARootAndNeverAsTheCurrentFolderOfTheDrive(t *testing.T) {
	for in, want := range map[string]string{
		`d:`:                     "D:/",
		`d:\`:                    "D:/",
		`D:/`:                    "D:/",
		"d:\\\nc:/x":             "D:/\nC:/x",
		`e:\work`:                `E:\work`,
		"/home/me":               "/home/me",
		"~/another/folder; /tmp": "~/another/folder\n/tmp",
	} {
		if got := normalizeOpenPaths(in); got != want {
			t.Errorf("normalizeOpenPaths(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestADriveRootCoversEverythingUnderItAndABareDriveCoversNothing(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("drive letters are Windows")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	card := t.TempDir()
	drive := filepath.VolumeName(dir)
	var m rootMemo
	if _, outside, err := containedOrOpen(card, file, func() []string { return m.resolve([]string{normalizeOpenPaths(drive)}) }); err != nil || !outside {
		t.Fatalf("a drive root did not cover %s: outside %v err %v", file, outside, err)
	}
	var bare rootMemo
	if roots := bare.resolve([]string{drive}); len(roots) != 0 {
		t.Fatalf("a bare drive %q resolved to %v, which widens access to the drive's current folder", drive, roots)
	}
	if _, _, err := containedOrOpen(card, file, func() []string { return bare.resolve([]string{drive}) }); err == nil {
		t.Fatal("a bare drive let a file through")
	}
}
