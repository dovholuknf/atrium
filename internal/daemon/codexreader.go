package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

// codex's rollout, for the replies endpoint: $CODEX_HOME/sessions/Y/M/D/rollout-<time>-<session id>.jsonl.
// Assistant text is a `response_item` message with role assistant, and what was said to it is the `UserMessage` of an
// `item_completed` event (the response_item user messages also carry codex's own environment context). Tool calls and
// everything else are not the conversation. 0.174.0.

var codexSessionID = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// codexMaxFile is the largest rollout read. A session over it is an error and the screen answers.
const codexMaxFile int64 = 64 << 20

type codexCacheT struct {
	mu sync.Mutex
	m  map[string]codexCached // by path
}

type codexCached struct {
	size    int64
	mtime   time.Time
	replies []Reply
	prompts []Prompt
}

type codexReader struct{ d *Daemon }

func (r codexReader) page(t *store.Task, n int, before time.Time) (replyPage, bool, error) {
	if r.d == nil || r.d.st == nil {
		return replyPage{}, false, nil
	}
	h, err := r.d.st.Harness(t.Runner)
	if err != nil || !isCodex(h) {
		return replyPage{}, false, nil
	}
	session := strings.TrimSpace(t.ResumeID)
	if session == "" {
		return replyPage{}, false, nil
	}
	if !codexSessionID.MatchString(session) {
		err := fmt.Errorf("session id %q is not a codex session id", session)
		logRepliesFallback("codex:"+t.ID, err)
		return replyPage{}, false, err
	}
	home := overEnv(h.Env, t.LaunchEnv)["CODEX_HOME"]
	path := codexRollout(home, session)
	if path == "" {
		return replyPage{}, false, nil
	}
	rs, ps, err := codexRead(path)
	if err != nil {
		logRepliesFallback(path, err)
		return replyPage{}, false, err
	}
	var rb []Reply
	var pb []Prompt
	for _, x := range rs {
		if before.IsZero() || x.At.Before(before) {
			rb = append(rb, x)
		}
	}
	for _, x := range ps {
		if before.IsZero() || x.At.Before(before) {
			pb = append(pb, x)
		}
	}
	pg := finishPage(rb, pb, n, time.Time{})
	pg.replies, pg.prompts = append([]Reply{}, pg.replies...), append([]Prompt{}, pg.prompts...)
	return pg, true, nil
}

// codexRollout is the session's file under home ("" for codex's own), empty when there is none yet.
func codexRollout(home, session string) string {
	if home == "" {
		home = os.Getenv("CODEX_HOME")
	}
	if home == "" {
		u, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(u, ".codex")
	}
	found, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+session+".jsonl"))
	if len(found) == 0 {
		return ""
	}
	return found[len(found)-1]
}

var codexCache = codexCacheT{m: map[string]codexCached{}}

// codexRead is the file as replies and prompts, oldest first, reread only when its size or time moved.
func codexRead(path string) ([]Reply, []Prompt, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if fi.Size() > codexMaxFile {
		return nil, nil, fmt.Errorf("rollout is over %d bytes", codexMaxFile)
	}
	c := &codexCache
	c.mu.Lock()
	hit, ok := c.m[path]
	c.mu.Unlock()
	if ok && hit.size == fi.Size() && hit.mtime.Equal(fi.ModTime()) {
		return hit.replies, hit.prompts, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	rs, ps, err := parseCodexRollout(f)
	if err != nil {
		return nil, nil, err
	}
	c.mu.Lock()
	if len(c.m) > 200 {
		c.m = map[string]codexCached{}
	}
	c.m[path] = codexCached{size: fi.Size(), mtime: fi.ModTime(), replies: rs, prompts: ps}
	c.mu.Unlock()
	return rs, ps, nil
}

// parseCodexRollout reads one rollout, a line at a time since one line may be a whole prompt of instructions.
func parseCodexRollout(r io.Reader) ([]Reply, []Prompt, error) {
	replies, prompts := []Reply{}, []Prompt{}
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if rp, pr, ok := codexLine(line); ok {
				if rp != nil {
					replies = append(replies, *rp)
				} else {
					prompts = append(prompts, *pr)
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return replies, prompts, nil
			}
			return nil, nil, err
		}
	}
}

// codexLine is the reply or the prompt one rollout line holds, when it holds one.
func codexLine(line []byte) (*Reply, *Prompt, bool) {
	var o struct {
		Timestamp time.Time `json:"timestamp"`
		Type      string    `json:"type"`
		Payload   struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Item struct {
				Type    string `json:"type"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"item"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &o) != nil {
		return nil, nil, false
	}
	p := o.Payload
	var texts []string
	add := func(typ, text string) {
		if s := strings.TrimSpace(text); s != "" && (typ == "output_text" || typ == "text") {
			texts = append(texts, s)
		}
	}
	switch {
	case o.Type == "response_item" && p.Type == "message" && p.Role == "assistant":
		for _, c := range p.Content {
			add(c.Type, c.Text)
		}
	case o.Type == "event_msg" && p.Type == "item_completed" && p.Item.Type == "UserMessage":
		for _, c := range p.Item.Content {
			add(c.Type, c.Text)
		}
	default:
		return nil, nil, false
	}
	if len(texts) == 0 {
		return nil, nil, false
	}
	text, cut := keepHead(strings.Join(texts, "\n\n"), replyTextMax)
	at := o.Timestamp.UTC()
	if p.Role == "assistant" {
		return &Reply{At: at, Text: text, Truncated: cut}, nil, true
	}
	kind := PromptOperator
	if strings.HasPrefix(text, "[atrium] ") {
		kind = PromptPeer
	}
	return nil, &Prompt{At: at, Text: text, Truncated: cut, Kind: kind}, true
}
