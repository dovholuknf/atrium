package dictate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAskSendsPromptAndReadsText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference" || r.FormValue("prompt") != "atrium, sha" || r.FormValue("temperature") != "0" {
			http.Error(w, `{"error":"bad request"}`, 400)
			return
		}
		f, h, err := r.FormFile("file")
		if err != nil || h.Filename != "clip.wav" {
			http.Error(w, `{"error":"no file"}`, 400)
			return
		}
		clip, _ := io.ReadAll(f)
		_ = f.Close()
		if string(clip) != "RIFF....WAVE" || r.FormValue("response_format") != "json" {
			http.Error(w, `{"error":"clip changed"}`, 400)
			return
		}
		_, _ = w.Write([]byte(`{"text":" merge claude/main\n"}`))
	}))
	defer srv.Close()
	got, err := ask(context.Background(), srv.URL, []byte("RIFF....WAVE"), "atrium, sha")
	if err != nil || got != " merge claude/main\n" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestUnconfiguredEngineIsOff(t *testing.T) {
	e := &Engine{Conf: func() (string, string) { return "", "" }}
	if _, err := e.Transcribe(context.Background(), nil, ""); !errors.Is(err, ErrOff) {
		t.Fatalf("got %v, want ErrOff", err)
	}
}

func TestURLWinsAndStartsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"text":"shared"}`))
	}))
	defer srv.Close()
	e := &Engine{
		Conf: func() (string, string) { return "no-such-binary", "no-such-model" },
		URL:  func() string { return srv.URL + "/inference/" },
	}
	got, err := e.Transcribe(context.Background(), []byte("RIFF....WAVE"), "")
	if err != nil || got != "shared" || e.cmd != nil {
		t.Fatalf("got %q, %v, cmd %v", got, err, e.cmd)
	}
}

func TestCheckURL(t *testing.T) {
	for _, c := range []struct {
		url     string
		confirm bool
		ok      bool
	}{
		{"https://gpu.corp:8080", false, true},
		{"http://127.0.0.1:8080", false, true},
		{"http://localhost:8080", false, true},
		{"http://gpu.corp:8080", false, false},
		{"http://gpu.corp:8080", true, true},
		{"ftp://gpu.corp", true, false},
		{"gpu.corp:8080", true, false},
	} {
		if err := CheckURL(c.url, c.confirm); (err == nil) != c.ok {
			t.Errorf("CheckURL(%q, %v) = %v", c.url, c.confirm, err)
		}
	}
}

// TestMain lets the test binary stand in for whisper-server: it answers / only once the gate file exists.
func TestMain(m *testing.M) {
	if gate := os.Getenv("ATRIUM_FAKE_WHISPER_GATE"); gate != "" {
		fakeWhisper(gate)
		return
	}
	os.Exit(m.Run())
}

func fakeWhisper(gate string) {
	port := ""
	for i, a := range os.Args {
		if a == "--port" && i+1 < len(os.Args) {
			port = os.Args[i+1]
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(gate); err != nil {
			http.Error(w, "loading", http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("/inference", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"text":"warm"}`))
	})
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
}

func TestCallerGoneLeavesWhisperLoading(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "up")
	t.Setenv("ATRIUM_FAKE_WHISPER_GATE", gate)
	e := &Engine{Conf: func() (string, string) { return os.Args[0], "model.bin" }}
	defer e.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := e.Warm(ctx); err == nil {
		t.Fatal("warm answered before the server was up")
	}
	e.mu.Lock()
	cmd, exited := e.cmd, e.exited
	e.mu.Unlock()
	if cmd == nil {
		t.Fatal("a caller that went away stopped the loading server")
	}
	select {
	case <-exited:
		t.Fatal("a caller that went away killed the loading server")
	default:
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := e.Transcribe(context.Background(), []byte("RIFF....WAVE"), "")
	if err != nil || got != "warm" {
		t.Fatalf("got %q, %v", got, err)
	}
	if e.cmd != cmd {
		t.Fatal("the retry started a second server instead of using the loading one")
	}
}
