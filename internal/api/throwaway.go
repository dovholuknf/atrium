package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/store"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Promote a throwaway by moving its directory to a permanent path. A running session is waited for, because Windows
// cannot rename a directory in use.

// promoteRequest is where the operator wants the directory to end up.
type promoteRequest struct {
	To string `json:"to"`
}

// promoteCard turns a throwaway into an ordinary card.
func (s *Server) promoteCard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	task, err := s.st.Get(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !task.Throwaway {
		writeErr(w, http.StatusBadRequest, errors.New("this card is not a throwaway"))
		return
	}
	var body promoteRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(body.To) == "" {
		if row, ok, _ := s.st.CardHomeByCard(id); ok && row.Kind == store.CardHomeThrowaway {
			s.keepHomeThrowaway(w, task, row)
			return
		}
	}
	to, err := promoteTarget(body.To)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	// Keep the throwaway flag until the move succeeds. While the runner holds
	// the directory open, record only the destination.
	if sup := s.supervised(); sup != nil && sup(id) {
		if err := s.st.SetPromoteTo(id, to); err != nil {
			s.fail(w, err)
			return
		}
		t, err := s.st.Get(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		s.PublishTask(t)
		writeJSON(w, http.StatusOK, map[string]any{
			"task": s.toView(t), "to": to, "when": "the session ends",
		})
		return
	}

	if err := MoveWorktree(task.Worktree, to); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.st.Promoted(id, filepath.ToSlash(to)); err != nil {
		s.fail(w, err)
		return
	}
	t, err := s.st.Get(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.PublishTask(t)
	writeJSON(w, http.StatusOK, map[string]any{"task": s.toView(t), "to": to, "when": "now"})
}

// keepHomeThrowaway keeps a throwaway whose home is under the card root where it is: nothing moves. A live one is marked,
// and its home is kept when the session ends (endHomeThrowaway).
func (s *Server) keepHomeThrowaway(w http.ResponseWriter, task *store.Task, row store.CardHome) {
	when := "now"
	var err error
	if sup := s.supervised(); sup != nil && sup(task.ID) {
		when = "the session ends"
		err = s.st.SetPromoteTo(task.ID, task.Worktree)
	} else if err = s.st.Promoted(task.ID, task.Worktree); err == nil {
		if err = s.st.CardHomeSet(row.Path, store.CardHomeKept, "promoted, so it was kept where it is", row.Owed); err == nil {
			err = s.st.SetWhy(task.ID, "")
		}
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	t, err := s.st.Get(task.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.PublishTask(t)
	writeJSON(w, http.StatusOK, map[string]any{"task": s.toView(t), "to": task.Worktree, "when": when})
}

// promoteTarget requires an absolute, unused destination before moving files.
func promoteTarget(raw string) (string, error) {
	to := filepath.FromSlash(strings.TrimSpace(raw))
	if to == "" {
		return "", errors.New("say where to put it")
	}
	if safepath.Network(to) {
		return "", errors.New("a network path is not a place to put it")
	}
	if !filepath.IsAbs(to) {
		return "", errors.New("give the whole path, starting from the drive or the root")
	}
	if strings.Contains(to, "..") {
		return "", errors.New("give the path with no .. in it")
	}
	to = filepath.Clean(to)
	if _, err := os.Stat(safepath.NoNUL(to)); err == nil {
		return "", fmt.Errorf("%s already exists", to)
	}
	parent := filepath.Dir(to)
	if fi, err := os.Stat(safepath.NoNUL(parent)); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", parent)
	}
	return to, nil
}

// MoveWorktree moves a directory and its Claude Code transcripts, by rename, else by copy across volumes. The daemon
// also calls this after a running session exits.
func MoveWorktree(from, to string) error {
	from = filepath.FromSlash(strings.TrimSpace(from))
	if from == "" {
		return errors.New("that card has no directory to move")
	}
	if err := os.MkdirAll(safepath.NoNUL(filepath.Dir(to)), 0o755); err != nil {
		return err
	}
	if err := os.Rename(from, safepath.NoNUL(to)); err != nil {
		if err := copyTree(from, to); err != nil {
			return err
		}
		// Best effort: the copy landed, and the system tidies a temporary directory.
		_ = os.RemoveAll(from)
	}
	// Best effort for the same reason: the work has moved, and transcripts
	// that did not follow cost a resume, not the directory.
	moveTranscripts(from, to)
	return nil
}

// ForgetTranscripts deletes the Claude Code project directory for this path, which is stored apart from the working
// directory.
func ForgetTranscripts(cwd string) error {
	dir, err := projectDirFor(cwd)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// moveTranscripts relocates conversations without merging into an existing
// transcript directory, which may belong to earlier work at that path.
func moveTranscripts(from, to string) {
	src, err := projectDirFor(from)
	if err != nil {
		return
	}
	dst, err := projectDirFor(to)
	if err != nil {
		return
	}
	if _, err := os.Stat(src); err != nil {
		return
	}
	if _, err := os.Stat(safepath.NoNUL(dst)); err == nil {
		return
	}
	if err := os.Rename(src, safepath.NoNUL(dst)); err != nil {
		if err := copyTree(src, dst); err == nil {
			_ = os.RemoveAll(src)
		}
	}
}

// copyTree recursively copies the working directory for cross-volume moves.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if e.IsDir() {
			return os.MkdirAll(safepath.NoNUL(target), 0o755)
		}
		if !e.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		info, err := e.Info()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(safepath.NoNUL(target), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}
