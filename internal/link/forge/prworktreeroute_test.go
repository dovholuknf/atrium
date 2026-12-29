package forge

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRefusalWriterTypesWhatItPassesOn(t *testing.T) {
	rec := httptest.NewRecorder()
	rw := &refusalWriter{ResponseWriter: rec, refused: func() {}}
	rw.Header().Set("Content-Type", "text/html")
	rw.WriteHeader(http.StatusBadRequest)
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", rec.Header())
	}

	rec = httptest.NewRecorder()
	rw = &refusalWriter{ResponseWriter: rec, refused: func() {}}
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("json answer retyped to %q", ct)
	}
}
