package api

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// fileSig is the file's mtime and size, or "gone".
func fileSig(real string) string {
	fi, err := os.Stat(real)
	if err != nil || fi.IsDir() {
		return "gone"
	}
	return fmt.Sprintf("%x-%x", fi.ModTime().UnixNano(), fi.Size())
}

// fileWatches holds one fsnotify watcher per file that a live preview has open: started by its first subscriber and
// closed with its last, so nothing watches while no preview is open.
type fileWatches struct {
	mu sync.Mutex
	by map[string]*fileWatch
}

type fileWatch struct {
	w    *fsnotify.Watcher
	subs map[chan string]struct{}
	done chan struct{}
}

// subscribe answers the file's signature now, then one on every change. cancel must be called.
func (fs *fileWatches) subscribe(real string) (<-chan string, func(), error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fw := fs.by[real]
	if fw == nil {
		w, err := fsnotify.NewWatcher()
		if err != nil {
			return nil, nil, err
		}
		dir := filepath.Dir(real)
		if err := w.Add(dir); err != nil {
			_ = w.Close()
			return nil, nil, err
		}
		fw = &fileWatch{w: w, subs: map[chan string]struct{}{}, done: make(chan struct{})}
		if fs.by == nil {
			fs.by = map[string]*fileWatch{}
		}
		fs.by[real] = fw
		go fs.run(real, dir, fw)
	}
	ch := make(chan string, 1)
	ch <- fileSig(real)
	fw.subs[ch] = struct{}{}
	return ch, func() {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		delete(fw.subs, ch)
		if len(fw.subs) == 0 {
			delete(fs.by, real)
			close(fw.done)
			_ = fw.w.Close()
		}
	}, nil
}

func (fs *fileWatches) run(real, dir string, fw *fileWatch) {
	var timer *time.Timer
	fire := make(chan struct{}, 1)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-fw.done:
			return
		case ev, ok := <-fw.w.Events:
			if !ok {
				return
			}
			if n := filepath.Clean(ev.Name); n != real && n != dir {
				continue
			}
			// An editor's save is several events: one signature after they settle.
			if timer == nil {
				timer = time.AfterFunc(75*time.Millisecond, func() {
					select {
					case fire <- struct{}{}:
					default:
					}
				})
			} else {
				timer.Reset(75 * time.Millisecond)
			}
		case err := <-fw.w.Errors:
			if err != nil {
				log.Printf("[api] watching %s: %v", real, err)
			}
		case <-fire:
			sig := fileSig(real)
			fs.mu.Lock()
			for ch := range fw.subs {
				select {
				case <-ch:
				default:
				}
				ch <- sig
			}
			fs.mu.Unlock()
		}
	}
}

// serveFileWatch streams the file's signature as server-sent events until the browser goes. Open to any origin: a
// sandboxed preview page has an opaque one, and the stream carries only a signature.
func (s *Server) serveFileWatch(w http.ResponseWriter, r *http.Request, real string) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("no streaming here"))
		return
	}
	ch, cancel, err := s.fileWatches.subscribe(real)
	if err != nil {
		gone := make(chan string, 1)
		gone <- "gone"
		ch, cancel = gone, func() {}
	}
	defer cancel()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(http.StatusOK)
	fl.Flush()
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case sig := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", sig)
		case <-beat.C:
			fmt.Fprint(w, ": \n\n")
		}
		fl.Flush()
	}
}
