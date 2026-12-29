//go:build integration

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shortSum hashes one file.
func shortSum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func TestEveryScriptThePageLoadsIsServed(t *testing.T) {
	t.Parallel()
	h := webHandler("")

	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	// `/` rather than `/index.html`: the file server redirects the explicit
	// name to the directory, which is what a browser asks for anyway.
	if rec := get("/"); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Errorf("/ answered %d with %d bytes. it is part of the board and has to "+
			"be embedded and served", rec.Code, rec.Body.Len())
	}

	// Read from the page, so a new stylesheet cannot be missed.
	for _, f := range styleFiles(t) {
		rec := get("/css/" + f.name)
		if rec.Code != http.StatusOK {
			t.Errorf("the page links /css/%s and the handler answers %d", f.name, rec.Code)
			continue
		}
		if rec.Body.String() != f.body {
			t.Errorf("/css/%s is served as something other than the file on disk", f.name)
		}
	}

	for _, f := range scriptFiles(t) {
		rec := get("/js/" + f.name)
		if rec.Code != http.StatusOK {
			t.Errorf("the page loads /js/%s and the handler answers %d", f.name, rec.Code)
			continue
		}
		if rec.Body.String() != f.body {
			t.Errorf("/js/%s is served as something other than the file on disk", f.name)
		}
	}
}

// A cached script after a rebuild gives half an old board. `no-cache` asks every time, and the ETag makes it a 304.
func TestTheSplitBoardIsNotCached(t *testing.T) {
	t.Parallel()
	h := webHandler("")
	paths := []string{"/", "/js/core.js"}
	for _, f := range styleFiles(t) {
		paths = append(paths, "/css/"+f.name)
	}
	for _, path := range paths {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		cc := rec.Header().Get("Cache-Control")
		if !strings.Contains(cc, "no-cache") && !strings.Contains(cc, "no-store") {
			t.Errorf("%s is served as cacheable: %q", path, cc)
		}
		tag := rec.Header().Get("ETag")
		if tag == "" {
			t.Errorf("%s has no ETag, so a reload downloads it again", path)
			continue
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("If-None-Match", tag)
		again := httptest.NewRecorder()
		h.ServeHTTP(again, req)
		if again.Code != http.StatusNotModified {
			t.Errorf("%s revalidated with its own ETag answers %d, not 304", path, again.Code)
		}
	}
}

// A hash of `index.html` alone would not move when a script does, and open pages would not reload.
func TestTheBuildIDCoversMoreThanThePage(t *testing.T) {
	t.Parallel()
	if BuildID == "" {
		t.Fatal("there is no build id, so a board and a daemon can never be told apart")
	}

	raw, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	// Hashing the page alone is what this replaced. If the two ever agree
	// again, somebody has put it back.
	if BuildID == shortSum(raw) {
		t.Error("the build id is a hash of index.html alone. it has to cover every " +
			"file under web/, or it stops changing when a script does")
	}
}
