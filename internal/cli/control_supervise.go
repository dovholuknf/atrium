package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/nowindow"
)

// A session outlives a deploy and /clear never restarts MCP servers, so `atrium control` serves from a child of the exe
// on disk and swaps in a new child, with list_changed, when the deploy replaces that file.

// controlChildEnv marks the child that serves. Its absence makes `atrium control` the supervisor.
const controlChildEnv = "ATRIUM_CONTROL_CHILD"

// swapCheckEvery is how often the supervisor looks at the exe between requests.
const swapCheckEvery = 20 * time.Second

const listenMethod = "subscriptions/listen"

type ctlChild struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	done   chan struct{}
	replay string
	ready  chan struct{}

	mu      sync.Mutex
	pending map[string]bool
	moved   map[string]bool
	closing bool
	closed  bool
}

func (c *ctlChild) write(line []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return io.ErrClosedPipe
	}
	_, err := c.in.Write(append(append([]byte(nil), line...), '\n'))
	return err
}

// retire closes the child's stdin once nothing it was asked is unanswered, so it finishes and exits.
func (c *ctlChild) retire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closing = true
	if len(c.pending) == 0 && !c.closed {
		c.closed = true
		_ = c.in.Close()
	}
}

type ctlSuper struct {
	exe   string
	args  []string
	out   io.Writer
	errw  io.Writer
	stamp func() string

	wmu sync.Mutex

	swapMu  sync.Mutex
	mu      sync.Mutex
	cur     *ctlChild
	started string
	init    []byte
	inited  []byte
	listens map[string][]byte
	asked   map[string]*ctlChild
	all     []*ctlChild
	swaps   int
}

func superviseControl(ctx context.Context, exe string, args []string) error {
	s := &ctlSuper{exe: exe, args: args, out: os.Stdout, errw: os.Stderr}
	s.stamp = func() string { return fileStamp(exe) }
	return s.run(ctx, os.Stdin)
}

func fileStamp(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprint(fi.Size(), "/", fi.ModTime().UnixNano())
}

type rpcHead struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		RequestID json.RawMessage `json:"requestId"`
	} `json:"params"`
}

func (s *ctlSuper) emit(line []byte) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, _ = s.out.Write(append(append([]byte(nil), line...), '\n'))
}

func (s *ctlSuper) start(replay string) (*ctlChild, error) {
	cmd := exec.Command(s.exe, s.args...)
	cmd.Env = append(os.Environ(), controlChildEnv+"=1")
	cmd.Stderr = s.errw
	nowindow.Hide(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &ctlChild{cmd: cmd, in: in, replay: replay, done: make(chan struct{}), ready: make(chan struct{}),
		pending: map[string]bool{}, moved: map[string]bool{}}
	s.mu.Lock()
	s.all = append(s.all, c)
	s.mu.Unlock()
	go s.pump(c, out)
	return c, nil
}

func (s *ctlSuper) pump(c *ctlChild, out io.Reader) {
	defer func() {
		_ = c.cmd.Wait()
		close(c.done)
	}()
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var h rpcHead
		_ = json.Unmarshal(line, &h)
		id := string(h.ID)
		switch {
		case c.replay != "" && id == c.replay && h.Method == "":
			close(c.ready)
			continue
		case id != "" && h.Method != "":
			s.mu.Lock()
			s.asked[id] = c
			s.mu.Unlock()
		case id != "":
			c.mu.Lock()
			moved := c.moved[id]
			delete(c.moved, id)
			delete(c.pending, id)
			closing := c.closing
			c.mu.Unlock()
			if closing {
				c.retire()
			}
			if moved {
				continue
			}
			s.mu.Lock()
			delete(s.listens, id)
			s.mu.Unlock()
		}
		s.emit(line)
	}
}

func (s *ctlSuper) route(line []byte) {
	var h rpcHead
	_ = json.Unmarshal(line, &h)
	id := string(h.ID)
	s.mu.Lock()
	switch h.Method {
	case "initialize":
		s.init = append([]byte(nil), line...)
	case "notifications/initialized":
		s.inited = append([]byte(nil), line...)
	case listenMethod:
		if id != "" {
			s.listens[id] = append([]byte(nil), line...)
		}
	}
	c := s.cur
	if h.Method == "" && id != "" {
		if to, ok := s.asked[id]; ok {
			c = to
			delete(s.asked, id)
		}
	}
	if h.Method == "notifications/cancelled" && len(h.Params.RequestID) > 0 {
		for _, o := range s.all {
			o.mu.Lock()
			has := o.pending[string(h.Params.RequestID)]
			o.mu.Unlock()
			if has {
				c = o
			}
		}
	}
	s.mu.Unlock()
	if h.Method != "" && id != "" {
		c.mu.Lock()
		c.pending[id] = true
		c.mu.Unlock()
	}
	if err := c.write(line); err != nil && h.Method != "" && id != "" {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		e, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": h.ID,
			"error": map[string]any{"code": -32000, "message": "atrium control: its server is gone: " + err.Error()}})
		s.emit(e)
	}
}

// maybeSwap starts a new child when the exe on disk is not the one the current child came from. A swap that fails
// keeps the current child and is not tried again until the file changes again.
func (s *ctlSuper) maybeSwap() {
	s.swapMu.Lock()
	defer s.swapMu.Unlock()
	st := s.stamp()
	s.mu.Lock()
	init, inited, was := s.init, s.inited, s.started
	s.mu.Unlock()
	if st == "" || st == was {
		return
	}
	s.mu.Lock()
	s.started = st
	s.swaps++
	n := s.swaps
	s.mu.Unlock()
	replay := ""
	var req []byte
	if init != nil {
		var msg map[string]json.RawMessage
		if json.Unmarshal(init, &msg) != nil {
			return
		}
		replay = fmt.Sprintf("%q", fmt.Sprintf("atrium-control-swap-%d", n))
		msg["id"] = json.RawMessage(replay)
		req, _ = json.Marshal(msg)
	}
	nc, err := s.start(replay)
	if err != nil {
		fmt.Fprintf(s.errw, "atrium control: the new build did not start, keeping the old one: %v\n", err)
		return
	}
	if req != nil {
		if err = nc.write(req); err == nil {
			select {
			case <-nc.ready:
			case <-nc.done:
				err = fmt.Errorf("it exited")
			case <-time.After(15 * time.Second):
				err = fmt.Errorf("no answer to initialize")
			}
		}
		if err == nil && inited != nil {
			err = nc.write(inited)
		}
	}
	if err != nil {
		fmt.Fprintf(s.errw, "atrium control: the new build did not initialize, keeping the old one: %v\n", err)
		nc.retire()
		_ = nc.cmd.Process.Kill()
		return
	}
	s.mu.Lock()
	old := s.cur
	s.cur = nc
	listens := map[string][]byte{}
	for id, l := range s.listens {
		listens[id] = l
	}
	s.mu.Unlock()
	for id, l := range listens {
		old.mu.Lock()
		if old.pending[id] {
			delete(old.pending, id)
			old.moved[id] = true
		}
		old.mu.Unlock()
		nc.mu.Lock()
		nc.pending[id] = true
		nc.mu.Unlock()
		_ = nc.write(l)
	}
	old.retire()
	if init != nil || len(listens) == 0 {
		s.emit([]byte(`{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`))
		return
	}
	for id := range listens {
		s.emit([]byte(`{"jsonrpc":"2.0","method":"notifications/tools/list_changed","params":{"_meta":{"io.modelcontextprotocol/subscriptionId":` + id + `}}}`))
	}
}

func (s *ctlSuper) run(ctx context.Context, in io.Reader) error {
	s.asked = map[string]*ctlChild{}
	s.listens = map[string][]byte{}
	s.started = s.stamp()
	c, err := s.start("")
	if err != nil {
		return err
	}
	s.cur = c
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(swapCheckEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				s.maybeSwap()
			}
		}
	}()
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		s.maybeSwap()
		s.route(line)
	}
	close(stop)
	s.swapMu.Lock()
	defer s.swapMu.Unlock()
	s.mu.Lock()
	all := append([]*ctlChild(nil), s.all...)
	s.mu.Unlock()
	for _, c := range all {
		c.mu.Lock()
		if !c.closed {
			c.closed = true
			_ = c.in.Close()
		}
		c.mu.Unlock()
	}
	for _, c := range all {
		select {
		case <-c.done:
		case <-time.After(5 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.done
		}
	}
	return sc.Err()
}
