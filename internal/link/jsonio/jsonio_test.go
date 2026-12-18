package jsonio

import (
	"net/http/httptest"
	"testing"
)

func TestJSONAndFailSayTheyAreJSON(t *testing.T) {
	for name, write := range map[string]func(*httptest.ResponseRecorder){
		"JSON":          func(w *httptest.ResponseRecorder) { JSON(w, 201, map[string]int{"a": 1}) },
		"Fail":          func(w *httptest.ResponseRecorder) { Fail(w, 400, "no") },
		"WriteJSONBody": func(w *httptest.ResponseRecorder) { WriteJSONBody(w, 200, 1) },
	} {
		w := httptest.NewRecorder()
		write(w)
		if got := w.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("%s: Content-Type %q, want application/json", name, got)
		}
	}
}
