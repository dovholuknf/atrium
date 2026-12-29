package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/claudeconf"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/base/text"
)

// The conversations a directory already has, so resuming can offer a choice. Read from Claude Code's own transcripts in
// `~/.claude/projects/<encoded cwd>/<session id>.jsonl`.

// titleScanLines bounds how far into a transcript the title is looked for. `ai-title` lands around line seventeen.
const titleScanLines = 50

// sessionView is one resumable conversation.
type sessionView struct {
	ID string `json:"id"`
	// Title is what Claude Code called it, or the first thing said to it.
	Title string `json:"title"`
	// At is the last write, which is when it was last talked to.
	At    string `json:"at"`
	Bytes int64  `json:"bytes"`
	// Current marks the one the card would resume without being asked.
	Current bool `json:"current,omitempty"`
}

// projectDirFor is where Claude Code keeps a directory's transcripts. Every character that is not a letter or a digit
// becomes a dash. That encoding is undocumented, so the result is checked by existing.
func projectDirFor(cwd string) (string, error) {
	conf, err := claudeconf.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(conf, "projects", encodeProjectDir(cwd)), nil
}

// ProjectDirFor is projectDirFor for the daemon's move routes, which read and write a card's transcript folder.
func ProjectDirFor(cwd string) (string, error) { return projectDirFor(cwd) }

// encodeProjectDir is Claude Code's name for a directory's transcript folder.
func encodeProjectDir(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if len(cwd) > 3 {
		cwd = strings.TrimRight(cwd, `/\`)
	}
	if len(cwd) >= 2 && cwd[1] == ':' && cwd[0] >= 'a' && cwd[0] <= 'z' {
		cwd = strings.ToUpper(cwd[:1]) + cwd[1:]
	}
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, cwd)
}

// LatestSession is the most recently written conversation in a directory, or empty. A fixture uses it because a
// recorded id goes stale.
func LatestSession(cwd string) string {
	dir, err := projectDirFor(cwd)
	if err != nil {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best, bestAt := "", time.Time{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().After(bestAt) {
			best, bestAt = strings.TrimSuffix(e.Name(), ".jsonl"), info.ModTime()
		}
	}
	return best
}

// SessionExists reports whether a conversation is still on disk. Resuming a deleted one silently starts fresh.
func SessionExists(cwd, id string) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	dir, err := projectDirFor(cwd)
	if err != nil {
		return false
	}
	full, err := safepath.Contained(dir, filepath.Join(dir, id+".jsonl"))
	if err != nil {
		return false
	}
	_, err = os.Stat(full)
	return err == nil
}

func (s *Server) taskSessions(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if strings.TrimSpace(task.Worktree) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("this card has no directory"))
		return
	}

	dir, err := projectDirFor(task.Worktree)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"sessions": []sessionView{}})
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		// No transcripts is the ordinary answer for a directory nothing has
		// run in, and for every harness that is not Claude Code. Not an error.
		writeJSON(w, http.StatusOK, map[string]any{"sessions": []sessionView{}})
		return
	}

	out := []sessionView{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".jsonl")
		out = append(out, sessionView{
			ID:      id,
			Title:   titleOf(filepath.Join(dir, e.Name()), id),
			At:      info.ModTime().UTC().Format(time.RFC3339),
			Bytes:   info.Size(),
			Current: id == task.ResumeID,
		})
	}
	// Newest first: the conversation you want is usually one of the last few,
	// and a list ordered by name is ordered by nothing.
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

// titleOf is what to call a transcript: its `ai-title` record, else what was said first.
func titleOf(path, id string) string {
	path, err := safepath.LocalDir(path)
	if err != nil {
		return id
	}
	f, err := os.Open(path)
	if err != nil {
		return id
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	// A single line can be a whole pasted file, and the default limit would
	// stop the scan dead at the first one.
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	first := ""
	for i := 0; i < titleScanLines && sc.Scan(); i++ {
		var rec struct {
			Type    string `json:"type"`
			AITitle string `json:"aiTitle"`
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		if rec.Type == "ai-title" && strings.TrimSpace(rec.AITitle) != "" {
			return rec.AITitle
		}
		if first == "" && rec.Type == "user" {
			if text, ok := rec.Message.Content.(string); ok {
				first = firstLineOf(text)
			}
		}
	}
	if first != "" {
		return first
	}
	return id
}

// firstLineOf reduces a prompt to something that fits on a row. Slash commands and local command caveats are skipped,
// because they name nothing.
func firstLineOf(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "<") || strings.HasPrefix(line, "/") {
			continue
		}
		if len(line) > 72 {
			line = text.CutBytes(line, 72) + "…"
		}
		return line
	}
	return ""
}

// forgetSession deletes one transcript, contained to the project directory so a crafted id cannot name another file.
func (s *Server) forgetSession(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	dir, err := projectDirFor(task.Worktree)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	want := strings.TrimSpace(r.PathValue("session"))
	if want == "" {
		writeErr(w, http.StatusBadRequest, errors.New("no session"))
		return
	}
	full, err := safepath.Contained(dir, filepath.Join(dir, want+".jsonl"))
	if err != nil {
		writeErr(w, http.StatusForbidden, safepath.ErrOutside)
		return
	}
	if err := os.Remove(full); err != nil {
		writeErr(w, http.StatusNotFound, errors.New("no such conversation"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "forgot": want})
}
