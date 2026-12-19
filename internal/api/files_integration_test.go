//go:build integration

package api

import (
	"bytes"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

func fileServer(t *testing.T) (*Server, *store.Store, string) {
	t.Helper()
	st := openMigrated(t)

	work := t.TempDir()
	real, err := safepath.Real(work)
	if err != nil {
		t.Fatal(err)
	}
	s := New(st)
	// A loaded merge room runs git in a tiny repo past the 10s production budget.
	s.walkWait = 60 * time.Second
	return s, st, real
}

func cardIn(t *testing.T, st *store.Store, dir string) *store.Task {
	t.Helper()
	task, _, err := st.Register(store.Observed{
		WireName: "files", Worktree: filepath.ToSlash(dir), Runner: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func uploadReq(t *testing.T, id string, names []string, body []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, n := range names {
		part, err := mw.CreateFormFile("file", n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/v1/tasks/"+id+"/files", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.SetPathValue("id", id)
	return r
}

func TestAnUploadLandsUnderTheCardsDirectory(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID, []string{"screenshot.png"}, []byte("bytes")))
	if w.Code != http.StatusOK {
		t.Fatalf("upload answered %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), ".atrium/incoming") {
		t.Fatalf("the answer does not name where it went: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "screenshot.png") {
		t.Fatalf("the file lost its name: %s", w.Body.String())
	}

	// Under the card's directory, in the incoming folder, and nowhere else.
	// Not the directory root: a repository does not want a screenshot in its
	// root turning up in `git status`.
	entries, err := os.ReadDir(filepath.Join(work, ".atrium", "incoming"))
	if err != nil {
		t.Fatalf("nothing landed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d files landed", len(entries))
	}
	if !strings.HasSuffix(entries[0].Name(), "screenshot.png") {
		t.Fatalf("it landed as %q", entries[0].Name())
	}
}

func TestAnUploadForABusySessionAnswersAtOnce(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		// A busy session emits an event every few tens of ms in a bounded burst, not 1ms forever on the one db connection.
		for i := 0; i < 100; i++ {
			select {
			case <-stop:
				return
			default:
				_ = st.AppendEvent(task.ID, store.EventNotified, map[string]any{"by": "busy"})
				time.Sleep(20 * time.Millisecond) // wait: realistic event pacing for a busy session
			}
		}
	}()
	defer func() { close(stop); <-done }()

	start := time.Now()
	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID, []string{"pasted.png", "pasted.png", "pasted.png"}, bytes.Repeat([]byte("x"), 1<<20)))
	took := time.Since(start)
	if w.Code != http.StatusOK {
		t.Fatalf("upload answered %d: %s", w.Code, w.Body.String())
	}
	if took > 5*time.Second {
		t.Fatalf("three 1MB pasted images took %s to land with the session busy, phases: %s", took, w.Header().Get("Server-Timing"))
	}
}

// The destination is computed, so a caller trying to name one has nothing to
// name it with. This is the whole security argument for the first version, and
// it is worth a test that says so.
func TestAnUploadCannotChooseWhereItLands(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID,
		[]string{`../../../../evil.txt`, `C:\windows\system32\also-evil.dll`}, []byte("x")))
	if w.Code != http.StatusOK {
		t.Fatalf("upload answered %d: %s", w.Code, w.Body.String())
	}

	dir := filepath.Join(work, ".atrium", "incoming")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("%d files landed", len(entries))
	}
	for _, e := range entries {
		if strings.ContainsAny(e.Name(), `/\`) {
			t.Fatalf("a separator survived into the name: %q", e.Name())
		}
		if strings.Contains(e.Name(), "..") {
			t.Fatalf("a traversal survived into the name: %q", e.Name())
		}
	}
	// And nothing escaped upward.
	if _, err := os.Stat(filepath.Join(work, "evil.txt")); err == nil {
		t.Fatal("a file escaped the incoming directory")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(work), "evil.txt")); err == nil {
		t.Fatal("a file escaped the card's directory entirely")
	}
}

// Several files in one paste do not overwrite each other, even landing in the
// same second under the same name.
func TestTwoFilesInOnePasteBothSurvive(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID, []string{"a.png", "a.png"}, []byte("x")))
	if w.Code != http.StatusOK {
		t.Fatalf("upload answered %d: %s", w.Code, w.Body.String())
	}
	entries, err := os.ReadDir(filepath.Join(work, ".atrium", "incoming"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("two files with one name produced %d", len(entries))
	}
}

// A card with no directory has nowhere to put anything, and saying so is
// better than inventing somewhere.
func TestUploadingToACardWithNoDirectoryIsRefused(t *testing.T) {
	t.Parallel()
	s, st, _ := fileServer(t)
	task, _, err := st.Register(store.Observed{WireName: "nodir", Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID, []string{"a.png"}, []byte("x")))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("answered %d", w.Code)
	}
}

// Uploading into the working directory of a session that ended is almost
// always a mistake about which card is which.
func TestUploadingToAnArchivedCardIsRefused(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := st.SetStatus(task.ID, store.StatusDead); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Archive(0, store.StatusDead); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID, []string{"a.png"}, []byte("x")))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("answered %d: %s", w.Code, w.Body.String())
	}
}

// Mercurius round two, C3. The upload path is computed and has no caller input
// in it, which is what makes the rest of this safe, and that is not enough on
// its own: if `.atrium` already exists as a symlink pointing elsewhere, then
// creating `incoming` under it makes a directory outside the card BEFORE
// anything has refused anything.
//
// The order is the whole fix. Resolve first, create second.
func TestUploadRefusesAnIncomingDirectoryThatEscapes(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(work, ".atrium")); err != nil {
		t.Skipf("cannot create a symlink on this machine: %v", err)
	}

	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID, []string{"a.png"}, []byte("x")))
	if w.Code == http.StatusOK {
		t.Fatalf("an upload through an escaping symlink was accepted: %s", w.Body.String())
	}

	// And nothing was created out there on the way to refusing.
	if _, err := os.Stat(filepath.Join(outside, "incoming")); err == nil {
		t.Fatal("a directory was created outside the card before the upload was refused")
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%d things were written outside the card", len(entries))
	}
}

func downloadReq(id, path string) *http.Request {
	r := httptest.NewRequest("GET", "/v1/tasks/"+id+"/files?path="+path, nil)
	r.SetPathValue("id", id)
	return r
}

func TestDownloadingAFileInsideWorks(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "notes.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	s.downloadFile(w, downloadReq(task.ID, filepath.ToSlash(filepath.Join(work, "notes.txt"))))
	if w.Code != http.StatusOK {
		t.Fatalf("answered %d: %s", w.Code, w.Body.String())
	}
	if w.Body.String() != "hello" {
		t.Fatalf("served %q", w.Body.String())
	}
}

// A delay-rendered clipboard image can arrive as zero bytes. Saving it would hand the agent a path to an empty
// file with nobody the wiser.
func TestUploadRefusesAnEmptyFileAndWritesNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID, []string{"pasted.png"}, nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("an empty upload answered %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "an empty file was sent, nothing was saved") {
		t.Fatalf("the refusal does not say why: %s", w.Body.String())
	}
	if entries, err := os.ReadDir(filepath.Join(work, ".atrium", "incoming")); err == nil && len(entries) != 0 {
		t.Fatalf("%d files landed", len(entries))
	}
}

// Every pasted image is named pasted.png, so two pastes in one second used to collide on the exclusive create and
// answer 500. Both seconds an upload can land in are taken first, so the collision does not depend on timing.
func TestTwoPastesInOneSecondBothLand(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	in := filepath.Join(work, ".atrium", "incoming")
	if err := os.MkdirAll(in, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, at := range []time.Time{now, now.Add(time.Second)} {
		if err := os.WriteFile(filepath.Join(in, at.Format("20060102-150405")+"-pasted.png"), []byte("first"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	w := httptest.NewRecorder()
	s.uploadFiles(w, uploadReq(t, task.ID, []string{"pasted.png"}, []byte("second")))
	if w.Code != http.StatusOK {
		t.Fatalf("a second paste in the same second answered %d: %s", w.Code, w.Body.String())
	}
	entries, err := os.ReadDir(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("%d files in incoming, want the two placed and the new one", len(entries))
	}
}

// Everything is an attachment and nothing is sniffed. Serving an HTML file
// from a working directory inline would be serving attacker-authored script on
// the board's own origin, and the board holds the settings and every card.
func TestEverythingIsServedAsAnAttachment(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, "page.html"),
		[]byte("<script>alert(1)</script>"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	s.downloadFile(w, downloadReq(task.ID, filepath.ToSlash(filepath.Join(work, "page.html"))))
	if w.Code != http.StatusOK {
		t.Fatalf("answered %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("served html as %q", ct)
	}
	if !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("html was served inline")
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("the browser is allowed to sniff the type")
	}
}

func TestDownloadingOutsideTheCardIsRefused(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{
		filepath.ToSlash(secret),
		"../../etc/passwd",
		"..%2F..%2Fsecret.txt",
	} {
		w := httptest.NewRecorder()
		s.downloadFile(w, downloadReq(task.ID, p))
		if w.Code == http.StatusOK {
			t.Fatalf("%q was served: %s", p, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "nope") {
			t.Fatalf("%q leaked its contents", p)
		}
	}
}

// One status for "outside" and for "does not exist", so this cannot be used to
// find out what is on the machine outside the card.
func TestOutsideAndMissingAnswerTheSame(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	outside := t.TempDir()
	real := filepath.Join(outside, "exists.txt")
	if err := os.WriteFile(real, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	existing := httptest.NewRecorder()
	s.downloadFile(existing, downloadReq(task.ID, filepath.ToSlash(real)))
	missing := httptest.NewRecorder()
	s.downloadFile(missing, downloadReq(task.ID,
		filepath.ToSlash(filepath.Join(outside, "does-not-exist.txt"))))

	if existing.Code != missing.Code {
		t.Fatalf("an existence oracle: %d for a real file, %d for a missing one",
			existing.Code, missing.Code)
	}
}

// A directory is refused rather than zipped. A zip stream is a second
// mechanism with its own bounds, and the case that comes up is one file.
func TestDownloadingADirectoryIsRefused(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	w := httptest.NewRecorder()
	s.downloadFile(w, downloadReq(task.ID, filepath.ToSlash(work)))
	if w.Code == http.StatusOK {
		t.Fatal("a directory was served")
	}
}

func TestDownloadingNeedsAPath(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	w := httptest.NewRecorder()
	s.downloadFile(w, downloadReq(task.ID, ""))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("answered %d", w.Code)
	}
}

// THE DOWNLOAD SAYS WHAT THE PATH RESOLVED TO, so the hub can refuse a link `notes.md -> .env` by
// the name of the file that is really being read.
func TestDownloadSaysWhatItResolvedTo(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	if err := os.WriteFile(filepath.Join(work, ".env"), []byte("TOKEN=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "sub dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "sub dir", "r.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".env", filepath.Join(work, "notes.md")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	for ask, want := range map[string]string{"notes.md": ".env", "sub%20dir/r.md": "sub dir/r.md", ".env": ".env"} {
		w := httptest.NewRecorder()
		s.downloadFile(w, downloadReq(task.ID, ask))
		if w.Code != http.StatusOK {
			t.Fatalf("%s answered %d: %s", ask, w.Code, w.Body.String())
		}
		got, err := url.PathUnescape(w.Header().Get(RealPathHeader))
		if err != nil || got != want {
			t.Errorf("%s resolved to %q (%v), want %q", ask, got, err, want)
		}
	}
}

func TestDownloadingOutsideTheWorktreeSendsTheResolvedPath(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)
	_, _, home := fileServer(t)
	if err := os.WriteFile(filepath.Join(home, "doc.md"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(SettingOpenPaths, filepath.ToSlash(home)); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	target := filepath.ToSlash(filepath.Join(home, "doc.md"))
	s.downloadFile(w, downloadReq(task.ID, target))
	if w.Code != http.StatusOK {
		t.Fatalf("answered %d: %s", w.Code, w.Body.String())
	}
	if got, err := url.PathUnescape(w.Header().Get(RealPathHeader)); err != nil || got != target {
		t.Errorf("resolved to %q (%v), want %q", got, err, target)
	}
}

func TestAnUploadSaysWhereItsTimeWent(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	r := uploadReq(t, task.ID, []string{"pasted.png"}, []byte("bytes"))
	r.Header.Set("X-Atrium-Upload", "abc123")
	w := httptest.NewRecorder()
	s.uploadFiles(w, r)
	got := w.Header().Get("Server-Timing")
	for _, step := range []string{"room-read", "room-write", "room-event"} {
		if !strings.Contains(got, step) {
			t.Fatalf("Server-Timing %q has no %s", got, step)
		}
	}
}

func TestAnUploadSentAgainWithTheSameIdSavesOnce(t *testing.T) {
	t.Parallel()
	s, st, work := fileServer(t)
	task := cardIn(t, st, work)

	var bodies []string
	for range 2 {
		r := uploadReq(t, task.ID, []string{"pasted.png"}, []byte("bytes"))
		r.Header.Set("X-Atrium-Upload", "retry-1")
		w := httptest.NewRecorder()
		s.uploadFiles(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("upload answered %d: %s", w.Code, w.Body.String())
		}
		bodies = append(bodies, w.Body.String())
	}
	if bodies[0] != bodies[1] {
		t.Fatalf("the repeat answered %s, the first %s", bodies[1], bodies[0])
	}
	entries, err := os.ReadDir(filepath.Join(work, ".atrium", "incoming"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("%d files landed for one upload id: %v", len(entries), err)
	}
}
