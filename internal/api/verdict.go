package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/store"
)

// The bar over a card's html page: Approve, or Request changes with a note. The answer is recorded on the card and said
// to it as the operator, which wakes a parked card and settles its ask. The hub records it on the card's item as the
// answer passes back through it. See internal/link/verdict.go and web/js/verdict.js.

const (
	verdictNoteMax  = 8000
	verdictMarksMax = 64 << 10
)

// itemTagPrefix is link.WorkTagPrefix, which this package cannot import.
const itemTagPrefix = "atrium:item:"

type verdictAsk struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// verdictView is what the bar draws from.
type verdictView struct {
	Card      string             `json:"card"`
	Path      string             `json:"path"`
	Item      string             `json:"item,omitempty"`
	Closed    bool               `json:"closed,omitempty"`
	ChangedAt time.Time          `json:"changed_at"`
	Ask       *verdictAsk        `json:"ask,omitempty"`
	Verdict   *store.PageVerdict `json:"verdict,omitempty"`
	// Delivered, Kept and Resumed say how the card gets the words. Kept is also set while the card is paused.
	Delivered string `json:"delivered,omitempty"`
	Kept      bool   `json:"kept,omitempty"`
	Resumed   bool   `json:"resumed,omitempty"`
}

// standingVerdict is the card's last verdict, until a newer ask of the human takes its place.
func standingVerdict(t *store.Task, v *store.PageVerdict) *store.PageVerdict {
	if v != nil && t.Asking() && t.AskPeer == "" && t.AskAt != nil && t.AskAt.After(v.At) {
		return nil
	}
	return v
}

// verdictFile resolves the html file a verdict names inside the card's own folder.
func verdictFile(t *store.Task, want string) (string, os.FileInfo, error) {
	if want == "" || t.Worktree == "" || PageKind(path.Ext(want)) != "html" {
		return "", nil, errors.New("name an html file of this card")
	}
	if filepath.IsAbs(want) || strings.HasPrefix(want, "/") {
		return "", nil, safepath.ErrOutside
	}
	want = path.Clean(want)
	real, err := safepath.Contained(filepath.FromSlash(t.Worktree), want)
	if err != nil {
		return "", nil, safepath.ErrOutside
	}
	fi, err := os.Stat(real)
	if err != nil || fi.IsDir() {
		return "", nil, errors.New("no such file")
	}
	return want, fi, nil
}

// askNames is whether an ask is about this file: it names the file, or it names no page at all.
func askNames(ask, rel string) bool {
	if un, err := url.PathUnescape(ask); err == nil {
		ask = un
	}
	if strings.Contains(ask, rel) {
		return true
	}
	if dir := path.Dir(rel); path.Base(rel) == "index.html" && dir != "." && strings.Contains(ask, dir+"/") {
		return true
	}
	return !strings.Contains(ask, "/files/") && !strings.Contains(ask, ".html")
}

func (s *Server) verdictViewOf(t *store.Task, rel string, fi os.FileInfo) (*verdictView, error) {
	v, err := s.st.Verdict(t.ID, rel)
	if err != nil {
		return nil, err
	}
	out := &verdictView{Card: t.DisplayTitle(), Path: rel, ChangedAt: fi.ModTime().UTC(), Verdict: v, Kept: t.Status == store.StatusPaused}
	for _, tag := range t.Tags {
		if id, ok := strings.CutPrefix(strings.TrimSpace(tag), itemTagPrefix); ok {
			out.Item = id
			break
		}
	}
	if (t.AskVerb == "approve" || t.AskVerb == "try") && t.Asking() && t.AskPeer == "" && t.AskAt != nil && askNames(t.Ask, rel) {
		out.Ask = &verdictAsk{Text: t.Ask, At: *t.AskAt}
	}
	// A finished card with a conversation is woken by what is said to it, so only one with none is closed.
	if (t.Status == store.StatusDone || t.Status == store.StatusDead) && t.ResumeID == "" {
		sup := s.supervised()
		out.Closed = sup == nil || !sup(t.ID)
	}
	return out, nil
}

func (s *Server) getVerdict(w http.ResponseWriter, r *http.Request) {
	t, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	rel, fi, err := verdictFile(t, r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	v, err := s.verdictViewOf(t, rel, fi)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) postVerdict(w http.ResponseWriter, r *http.Request) {
	// A browser puts Origin on every POST and an agent's tools name the agent. Tidiness and not a boundary: both can be forged.
	if r.Header.Get("Origin") == "" || r.Header.Get("Origin") == "null" || r.Header.Get("X-Atrium-Agent") != "" {
		writeErr(w, http.StatusForbidden, errors.New("only the human answers a page, from the bar above it"))
		return
	}
	var in struct {
		Path    string `json:"path"`
		Verdict string `json:"verdict"`
		Note    string `json:"note"`
		Marks   string `json:"marks"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<18)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	note, marks := strings.TrimSpace(in.Note), strings.TrimSpace(in.Marks)
	switch {
	case in.Verdict != store.VerdictApprove && in.Verdict != store.VerdictChanges:
		writeErr(w, http.StatusBadRequest, errors.New("a verdict is approve or changes"))
		return
	case in.Verdict == store.VerdictChanges && note == "" && marks == "":
		writeErr(w, http.StatusBadRequest, errors.New("say what should change first"))
		return
	case len(note) > verdictNoteMax || len(marks) > verdictMarksMax:
		writeErr(w, http.StatusBadRequest, errors.New("that note is too long"))
		return
	}
	t, err := s.st.Get(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	rel, fi, err := verdictFile(t, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	text := "Approved " + rel + "."
	if in.Verdict == store.VerdictChanges {
		text = "Changes requested on " + rel + ":"
	}
	for _, part := range []string{note, marks} {
		if part != "" {
			text += "\n" + part
		}
	}
	raw, _ := json.Marshal(map[string]string{"text": text})
	inner, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/v1/tasks/"+t.ID+"/message", bytes.NewReader(raw))
	if err != nil {
		s.fail(w, err)
		return
	}
	inner.SetPathValue("id", t.ID)
	said := &answerBuffer{code: http.StatusOK, header: http.Header{}}
	s.Message(said, inner)
	if said.code >= 400 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(said.code)
		_, _ = w.Write(said.body.Bytes())
		return
	}
	var how struct {
		Delivered string `json:"delivered"`
		Reachable string `json:"reachable"`
		Resumed   bool   `json:"resumed"`
	}
	_ = json.Unmarshal(said.body.Bytes(), &how)
	if note == "" && marks != "" {
		note = "Marks on the page."
	}
	if _, err := s.st.SetVerdict(t.ID, rel, in.Verdict, note); err != nil {
		s.fail(w, err)
		return
	}
	// A message kept for a paused card leaves its gate open, and this answered it.
	if _, err := s.st.ClearGates(t.ID, "the operator"); err != nil {
		log.Printf("[atrium api] clear the gate on %s: %v", t.ID, err)
	}
	if now, err := s.st.Get(t.ID); err == nil {
		t = now
	}
	s.PublishTask(t)
	v, err := s.verdictViewOf(t, rel, fi)
	if err != nil {
		s.fail(w, err)
		return
	}
	v.Delivered, v.Kept, v.Resumed = how.Delivered, v.Kept || how.Reachable == "kept", how.Resumed
	writeJSON(w, http.StatusOK, v)
}

// answerBuffer takes the message handler's answer in memory.
type answerBuffer struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (a *answerBuffer) Header() http.Header         { return a.header }
func (a *answerBuffer) WriteHeader(code int)        { a.code = code }
func (a *answerBuffer) Write(p []byte) (int, error) { return a.body.Write(p) }
