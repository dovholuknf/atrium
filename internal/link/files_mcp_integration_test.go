//go:build integration

package link

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/docshare"
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link/docs"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// dropSeen is one PUT the fake room took.
type dropSeen struct {
	room, card, name, dest, replace string
	body                            string
}

// filesHarness is the four drop tools over a fake room. The room serves the card list, `GET .../files` as
// internal/api does, `PUT .../files/drop`, `GET /v1/usage/export` and `GET /v1/tasks`, and answers for any room name.
type filesHarness struct {
	*publishHarness
	mu        sync.Mutex
	drops     []dropSeen
	olderDrop bool
	older     map[string]bool
	audits    []string
}

func newFilesHarness(t *testing.T) *filesHarness {
	t.Helper()
	work := t.TempDir()
	st, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ph := &publishHarness{t: t, st: st, work: work}
	h := &filesHarness{publishHarness: ph, older: map[string]bool{}}
	board := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		room := r.Header.Get(wire.RoomHeader)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
				{"id": "card1", "wire_name": "r-031", "status": "working", "worktree": work},
				{"id": "card2", "wire_name": "r-032", "status": "working", "worktree": work},
			}})
		case r.URL.Path == "/v1/usage/export":
			if h.older[room] {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = io.WriteString(w, `{"room":"`+room+`","since":"`+r.URL.Query().Get("since")+`"}`+"\n")
		case strings.HasPrefix(r.URL.Path, "/v1/tasks/card") && strings.HasSuffix(r.URL.Path, "/files/drop"):
			if h.olderDrop {
				http.NotFound(w, r)
				return
			}
			b, _ := io.ReadAll(r.Body)
			q := r.URL.Query()
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/files/drop")
			h.mu.Lock()
			h.drops = append(h.drops, dropSeen{room: room, card: id, name: q.Get("name"), dest: q.Get("dest"),
				replace: q.Get("replace"), body: string(b)})
			h.mu.Unlock()
			if strings.Contains(q.Get("dest"), "taken") && q.Get("replace") != "1" {
				w.WriteHeader(409)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "a file is already there, pass replace"})
				return
			}
			rel := ".atrium/incoming/20261012-120000-" + q.Get("name")
			if q.Get("dest") != "" {
				rel = q.Get("dest")
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"path": filepath.ToSlash(work) + "/" + rel, "rel": rel})
		case strings.HasPrefix(r.URL.Path, "/v1/tasks/card") && strings.HasSuffix(r.URL.Path, "/files"):
			want := r.URL.Query().Get("path")
			h.mu.Lock()
			ph.asked = append(ph.asked, want)
			h.mu.Unlock()
			real, err := safepath.Contained(work, want)
			if err != nil {
				w.WriteHeader(403)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": safepath.ErrOutside.Error()})
				return
			}
			b, err := os.ReadFile(real)
			if err != nil {
				w.WriteHeader(404)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "no such file"})
				return
			}
			root, _ := safepath.Real(work)
			rel, _ := filepath.Rel(root, real)
			w.Header().Set(docs.RealPathHeader, url.PathEscape(filepath.ToSlash(rel)))
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(board.Close)
	h.c = &controlMCP{board: board.URL, client: board.Client(), docs: func() *hubstore.Store { return st },
		rooms: func() []resourceRoom {
			return []resourceRoom{{Name: "room-e", Online: true}, {Name: "room-a", Online: true},
				{Name: "room-d", Online: false}, {Name: "old", Online: true}}
		},
		audit: func(room, kind, detail string) {
			h.mu.Lock()
			h.audits = append(h.audits, kind+" "+detail)
			h.mu.Unlock()
		}}
	return h
}

func (h *filesHarness) put(agent string, in putInput) (putOutput, error) {
	_, out, err := h.c.docsMCP().PutHandler(context.Background(), ctlReq(agent, "room-e"), in)
	return out, err
}

func (h *filesHarness) get(agent string, in getInput) (getOutput, error) {
	_, out, err := h.c.docsMCP().GetHandler(context.Background(), ctlReq(agent, "room-e"), in)
	return out, err
}

func (h *filesHarness) export(in exportInput) (exportOutput, error) {
	_, out, err := h.c.docsMCP().ExportHandler(context.Background(), ctlReq("r-031", "room-e"), in)
	return out, err
}

func (h *filesHarness) list(agent string, mine bool) filesOutput {
	h.t.Helper()
	_, out, err := h.c.docsMCP().FilesHandler(context.Background(), ctlReq(agent, "room-e"), filesInput{Mine: mine})
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

func TestFilesToolPutByContentAndList(t *testing.T) {
	h := newFilesHarness(t)
	out, err := h.put("r-031", putInput{Content: "a,b\n1,2\n", Name: "table.csv", Note: "for room-e"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Name != "table.csv" || out.Size != 8 || out.Expires == "" {
		t.Fatalf("answer %+v", out)
	}
	all := h.list("r-032", false)
	if len(all.Files) != 1 {
		t.Fatalf("list %+v", all)
	}
	f := all.Files[0]
	if f.Origin != "card" || f.Card != "room-e~card1" || f.By != "r-031@room-e" || f.Room != "room-e" || f.Note != "for room-e" {
		t.Fatalf("row %+v", f)
	}
	if all.Usage.Bytes != 8 || all.Usage.Cap != hubstore.DefaultFileTotalCap {
		t.Fatalf("usage %+v", all.Usage)
	}
	if mine := h.list("r-031", true); len(mine.Files) != 1 {
		t.Fatalf("mine for the putter %+v", mine)
	}
	if mine := h.list("r-032", true); len(mine.Files) != 0 {
		t.Fatalf("mine for another card %+v", mine)
	}
	// Content needs a name, and so does giving neither or both.
	for _, in := range []putInput{{Content: "x"}, {}, {Content: "x", Path: "y", Name: "n"}} {
		if _, err := h.put("r-031", in); refusalOf(t, err).Status != 400 {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	if _, err := h.put("", putInput{Content: "x", Name: "n"}); err == nil {
		t.Fatal("a put with no agent was accepted")
	}
}

func TestFilesToolPutByPathReadsThroughTheRoom(t *testing.T) {
	h := newFilesHarness(t)
	h.write("out/usage.jsonl", "{}\n")
	out, err := h.put("r-031", putInput{Path: "out/usage.jsonl", TTLDays: 3})
	if err != nil {
		t.Fatal(err)
	}
	if out.Name != "usage.jsonl" || out.Size != 3 {
		t.Fatalf("answer %+v", out)
	}
	if len(h.asked) != 1 || h.asked[0] != "out/usage.jsonl" {
		t.Fatalf("the room was asked %v", h.asked)
	}
	// A second put of the same name gets a suffix, and says so.
	again, err := h.put("r-031", putInput{Path: "out/usage.jsonl"})
	if err != nil || again.Name != "usage-2.jsonl" {
		t.Fatalf("second put %+v, %v", again, err)
	}
	named, err := h.put("r-031", putInput{Path: "out/usage.jsonl", Name: "mine.jsonl"})
	if err != nil || named.Name != "mine.jsonl" {
		t.Fatalf("named put %+v, %v", named, err)
	}
}

func TestFilesToolPutRefusesASecretNameOnTheResolvedTarget(t *testing.T) {
	h := newFilesHarness(t)
	h.write(".env", "just a harmless line")
	h.write("fine.txt", "fine")
	if err := os.Symlink(".env", filepath.Join(h.work, "notes.md")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	for _, p := range []string{".env", ".ENV", "notes.md"} {
		_, err := h.put("r-031", putInput{Path: p})
		if r := refusalOf(t, err); r.Status != 422 || r.Rule != docshare.RuleFileName {
			t.Errorf("%s: %+v", p, r)
		}
	}
	// And by name with content, and a secret in the content.
	_, err := h.put("r-031", putInput{Content: "x", Name: "server.pem"})
	if r := refusalOf(t, err); r.Status != 422 {
		t.Errorf("content under a secret name: %+v", r)
	}
	_, err = h.put("r-031", putInput{Content: "ghp_" + strings.Repeat("a", 36), Name: "ok.txt"})
	if r := refusalOf(t, err); r.Status != 422 {
		t.Errorf("secret content: %+v", r)
	}
	if got := h.list("r-031", false); len(got.Files) != 0 {
		t.Fatalf("a refused put stored %+v", got.Files)
	}
	if _, err := h.put("r-031", putInput{Path: "fine.txt"}); err != nil {
		t.Fatalf("an ordinary file was refused: %v", err)
	}
}

func TestFilesToolPutOutsideTheCardIs403(t *testing.T) {
	h := newFilesHarness(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "data.txt")
	if err := os.WriteFile(secret, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{secret, "../" + filepath.Base(outside) + "/data.txt", "../../etc/passwd"} {
		_, err := h.put("r-031", putInput{Path: p})
		if r := refusalOf(t, err); r.Status != 403 {
			t.Errorf("%s: status %d (%v)", p, r.Status, err)
		}
	}
	if got := h.list("r-031", false); len(got.Files) != 0 {
		t.Fatalf("a refused put stored %+v", got.Files)
	}
}

// A GET IS SENT TO THE CALLER'S OWN CARD. Nothing in the input names a card, so one card cannot write into another.
func TestFilesToolGetSendsToTheCallersOwnCard(t *testing.T) {
	h := newFilesHarness(t)
	if _, err := h.put("r-031", putInput{Content: "payload", Name: "p.txt"}); err != nil {
		t.Fatal(err)
	}
	out, err := h.get("r-032", getInput{Name: "p.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.drops) != 1 {
		t.Fatalf("the room saw %d drops", len(h.drops))
	}
	d := h.drops[0]
	if d.card != "card2" || d.name != "p.txt" || d.body != "payload" || d.room != "room-e" {
		t.Fatalf("the room saw %+v", d)
	}
	if out.Size != 7 || !strings.HasSuffix(out.Rel, "-p.txt") || out.Path == "" {
		t.Fatalf("answer %+v", out)
	}
	if _, ok := any(getInput{}).(interface{ Card() string }); ok {
		t.Fatal("the input can name a card")
	}
	if f := h.list("r-031", false).Files[0]; f.Downloads != 1 {
		t.Fatalf("downloads %d", f.Downloads)
	}
}

func TestFilesToolGetPassesDestAndReplace(t *testing.T) {
	h := newFilesHarness(t)
	if _, err := h.put("r-031", putInput{Content: "payload", Name: "p.txt"}); err != nil {
		t.Fatal(err)
	}
	out, err := h.get("r-032", getInput{Name: "p.txt", Dest: "out/taken.txt"})
	if r := refusalOf(t, err); r.Status != 409 || !strings.Contains(r.Msg, "replace") {
		t.Fatalf("a taken dest: %+v %v", r, out)
	}
	out, err = h.get("r-032", getInput{Name: "p.txt", Dest: "out/taken.txt", Replace: true})
	if err != nil || out.Rel != "out/taken.txt" {
		t.Fatalf("replace: %+v, %v", out, err)
	}
	last := h.drops[len(h.drops)-1]
	if last.dest != "out/taken.txt" || last.replace != "1" {
		t.Fatalf("the room saw %+v", last)
	}
	// A secret-looking dest is refused here, before the room is asked.
	n := len(h.drops)
	_, err = h.get("r-032", getInput{Name: "p.txt", Dest: "conf/.env"})
	if r := refusalOf(t, err); r.Status != 422 {
		t.Fatalf("%+v", r)
	}
	if len(h.drops) != n {
		t.Fatal("the room was asked about a secret dest")
	}
}

func TestFilesToolGetFromAnOlderRoomSaysSo(t *testing.T) {
	h := newFilesHarness(t)
	if _, err := h.put("r-031", putInput{Content: "payload", Name: "p.txt"}); err != nil {
		t.Fatal(err)
	}
	h.olderDrop = true
	_, err := h.get("r-032", getInput{Name: "p.txt"})
	if r := refusalOf(t, err); !strings.Contains(r.Msg, "older than the file drop") {
		t.Fatalf("%+v", r)
	}
}

// Expiry itself is hubstore's, in TestFilesExpireAndSweep. Here: a name that is not there is 404, and bytes that are
// gone are 410, the words documents use.
func TestFilesToolGetOfAMissingOrGoneFileIs404Or410(t *testing.T) {
	h := newFilesHarness(t)
	_, err := h.get("r-032", getInput{Name: "nothing.txt"})
	if r := refusalOf(t, err); r.Status != 404 {
		t.Fatalf("%+v", r)
	}
	out, err := h.put("r-031", putInput{Content: "payload", Name: "p.txt"})
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := h.st.FileList("")
	if err := os.Remove(filepath.Join(h.st.FilesDir(), rows[0].SHA)); err != nil {
		t.Fatal(err)
	}
	_, err = h.get("r-032", getInput{Name: out.Name})
	if r := refusalOf(t, err); r.Status != 410 || r.Msg != "the bytes are missing" {
		t.Fatalf("%+v", r)
	}
	if len(h.drops) != 0 {
		t.Fatal("the room was asked for a file with no bytes")
	}
}

func TestFilesToolExportStoresOneFilePerRoom(t *testing.T) {
	h := newFilesHarness(t)
	h.older["old"] = true
	out, err := h.export(exportInput{What: "usage", Since: "2026-10-01T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 2 {
		t.Fatalf("files %+v", out.Files)
	}
	got := map[string]string{}
	for _, f := range out.Files {
		got[f.Room] = f.Name
		if !strings.HasPrefix(f.Name, "usage-"+f.Room+"-") || !strings.HasSuffix(f.Name, ".jsonl") {
			t.Fatalf("name %q", f.Name)
		}
	}
	if got["room-e"] == "" || got["room-a"] == "" {
		t.Fatalf("files %+v", out.Files)
	}
	skipped := map[string]string{}
	for _, s := range out.Skipped {
		skipped[s.Room] = s.Why
	}
	if len(skipped) != 1 || !strings.Contains(skipped["old"], "older than the file drop") {
		t.Fatalf("skipped %+v", out.Skipped)
	}
	f, row, err := h.st.FileOpen(got["room-e"])
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	_ = f.Close()
	if !strings.Contains(string(b), `"room":"room-e"`) || !strings.Contains(string(b), "2026-10-01T00:00:00Z") {
		t.Fatalf("bytes %q", b)
	}
	if row.Origin != "card" || row.Card != "room-e~card1" || row.Room != "room-e" || !strings.HasPrefix(row.Note, "export of usage from room-e since") {
		t.Fatalf("row %+v", row)
	}

	// A room that is named and offline is skipped, and the others still land.
	out, err = h.export(exportInput{What: "usage", Rooms: []string{"room-d", "room-e"}})
	if err != nil || len(out.Files) != 1 || len(out.Skipped) != 1 || !strings.Contains(out.Skipped[0].Why, "offline") {
		t.Fatalf("%+v, %v", out, err)
	}

	// Named rooms only, and an unknown one is skipped. Tasks are stored as they came.
	out, err = h.export(exportInput{What: "tasks", Rooms: []string{"room-a", "nowhere"}})
	if err != nil || len(out.Files) != 1 || out.Files[0].Room != "room-a" ||
		!strings.HasSuffix(out.Files[0].Name, ".json") || len(out.Skipped) != 1 {
		t.Fatalf("%+v, %v", out, err)
	}
	// Exports are not counted against a card's hourly puts.
	for i := 0; i < 3; i++ {
		if _, err := h.export(exportInput{What: "usage", Rooms: []string{"room-e"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFilesToolExportBadWhatIs400(t *testing.T) {
	h := newFilesHarness(t)
	for _, in := range []exportInput{{What: "sqlite"}, {What: ""}, {What: "usage", Since: "yesterday"}} {
		_, err := h.export(in)
		if r := refusalOf(t, err); r.Status != 400 {
			t.Fatalf("%+v: %+v", in, r)
		}
	}
}

func TestFilesToolsAreAudited(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()
	run := func() {
		// Through the same wrapper the server registers, which is what writes the line.
		_, _, _ = audited(h.c, "ctl-put", docs.DescribePut, h.c.docsMCP().PutHandler)(ctx, ctlReq("r-031", "room-e"),
			putInput{Content: "x", Name: "a.txt"})
		_, _, _ = audited(h.c, "ctl-put", docs.DescribePut, h.c.docsMCP().PutHandler)(ctx, ctlReq("r-031", "room-e"),
			putInput{Content: "x", Name: ".env"})
		_, _, _ = audited(h.c, "ctl-get", docs.DescribeGet, h.c.docsMCP().GetHandler)(ctx, ctlReq("r-032", "room-e"), getInput{Name: "a.txt"})
		_, _, _ = audited(h.c, "ctl-export", docs.DescribeExport, h.c.docsMCP().ExportHandler)(ctx, ctlReq("r-031", "room-e"),
			exportInput{What: "tasks", Rooms: []string{"room-e"}})
	}
	run()
	joined := strings.Join(h.audits, "\n")
	for _, want := range []string{"ctl-put by r-031@room-e (claimed): put a.txt, ok", "ctl-get by r-032@room-e (claimed): get a.txt",
		"ctl-export by r-031@room-e (claimed): export tasks, 1 stored, 0 skipped"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no audit line %q in\n%s", want, joined)
		}
	}
	// The refused put wrote a line too, and says it was refused.
	refused := 0
	for _, a := range h.audits {
		if strings.HasPrefix(a, "ctl-put") && strings.Contains(a, ".env") {
			refused++
		}
	}
	if refused != 1 {
		t.Errorf("the refused put wrote %d lines\n%s", refused, joined)
	}
}

func TestFilesToolPutContentOverTheCapIs413(t *testing.T) {
	h := newFilesHarness(t)
	if _, err := h.st.SetFileSettings(hubstore.FileCaps{File: 10}); err != nil {
		t.Fatal(err)
	}
	_, err := h.put("r-031", putInput{Content: "01234567890", Name: "big.txt"})
	if refusalOf(t, err).Status != 413 {
		t.Fatalf("err %v", err)
	}
}

// A room's `atrium drop get` and `ls` reach the hub as relayed asks, and the get lands in the asking card on the
// asking room, the link's room and never the body's.
func TestFilesToolGetAndListRelayedThroughHubAsk(t *testing.T) {
	h := newFilesHarness(t)
	if _, err := h.put("r-031", putInput{Content: "payload", Name: "p.txt"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{docs.DropFilesPath, docs.DropGetPath, docs.DropPutPath, docs.DropExportPath} {
		if !hubAskPath(p) {
			t.Fatalf("%s is not relayable", p)
		}
	}
	ans := h.c.hubAsk(context.Background(), "room-d", wire.RelayRequest{Op: "hub", From: "r-032", Method: "POST",
		Path: docs.DropFilesPath, Body: json.RawMessage(`{}`)})
	var list filesOutput
	if !ans.OK || json.Unmarshal(ans.Data, &list) != nil || len(list.Files) != 1 || list.Files[0].Name != "p.txt" {
		t.Fatalf("files answer = %+v", ans)
	}
	ans = h.c.hubAsk(context.Background(), "room-d", wire.RelayRequest{Op: "hub", From: "r-032", Method: "POST",
		Path: docs.DropGetPath, Body: json.RawMessage(`{"name":"p.txt","room":"room-e"}`)})
	var got getOutput
	if !ans.OK || json.Unmarshal(ans.Data, &got) != nil || got.Size != 7 {
		t.Fatalf("get answer = %+v", ans)
	}
	if len(h.drops) != 1 || h.drops[0].room != "room-d" || h.drops[0].card != "card2" {
		t.Fatalf("the room saw %+v", h.drops)
	}
	if len(h.audits) == 0 || !strings.Contains(h.audits[len(h.audits)-1], "ctl-get") {
		t.Fatalf("audits %v", h.audits)
	}
	if miss := h.c.hubAsk(context.Background(), "room-d", wire.RelayRequest{Op: "hub", From: "r-032", Method: "POST",
		Path: docs.DropGetPath, Body: json.RawMessage(`{"name":"nope"}`)}); miss.OK || miss.Code != 404 {
		t.Fatalf("missing answer = %+v", miss)
	}
	ans = h.c.hubAsk(context.Background(), "room-d", wire.RelayRequest{Op: "hub", From: "r-032", Method: "POST",
		Path: docs.DropPutPath, Body: json.RawMessage(`{"content":"two","name":"q.txt"}`)})
	var put putOutput
	if !ans.OK || json.Unmarshal(ans.Data, &put) != nil || put.Name != "q.txt" || put.Size != 3 {
		t.Fatalf("put answer = %+v", ans)
	}
}

// oneCardRoom is one room of a two-room hub holding one card in dir: its card list, `GET .../files` as internal/api
// answers it, and `PUT .../files/drop`, which writes into dir as the room does.
func oneCardRoom(id, wireName, dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
				{"id": id, "wire_name": wireName, "status": "working", "worktree": dir}}})
		case r.URL.Path == "/v1/tasks/"+id+"/files" && r.Method == http.MethodGet:
			real, err := safepath.Contained(dir, r.URL.Query().Get("path"))
			b, rerr := os.ReadFile(real)
			if err != nil || rerr != nil {
				w.WriteHeader(404)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "no such file"})
				return
			}
			root, _ := safepath.Real(dir)
			rel, _ := filepath.Rel(root, real)
			w.Header().Set(docs.RealPathHeader, url.PathEscape(filepath.ToSlash(rel)))
			_, _ = w.Write(b)
		case r.URL.Path == "/v1/tasks/"+id+"/files/drop" && r.Method == http.MethodPut:
			rel := ".atrium/incoming/" + r.URL.Query().Get("name")
			b, _ := io.ReadAll(r.Body)
			p := filepath.Join(dir, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(p), 0o700)
			if err := os.WriteFile(p, b, 0o600); err != nil {
				w.WriteHeader(500)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"path": filepath.ToSlash(p), "rel": rel})
		default:
			http.NotFound(w, r)
		}
	})
}

// f-045: a card on alpha hands a worker on beta a hub document and a file in its own card as board links, and the
// worker reads both with `atrium drop get <link>` relayed from beta, through a real hub with both rooms attached.
func TestAWorkerOnAnotherRoomReadsTheBoardLinksItsLauncherHanded(t *testing.T) {
	lead, worker := t.TempDir(), t.TempDir()
	front, _, done := twoRoomsWith(t, func(name string) http.Handler {
		if name == "alpha" {
			return oneCardRoom("lead1", "lead", lead)
		}
		return oneCardRoom("work1", "worker", worker)
	})
	defer done()
	st, err := hubstore.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	c := &controlMCP{board: front.URL, client: front.Client(), docs: func() *hubstore.Store { return st },
		audit: func(string, string, string) {}}

	mbox := "From 1111 Mon Sep 17 00:00:00 2001\nSubject: [PATCH 1/3] one\n\n--- a/x\n+++ b/x\n"
	_, pub, err := c.docsMCP().PublishFor(context.Background(), "lead", "alpha", "lead@alpha",
		docs.PublishInput{Title: "three patches", Content: mbox})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(lead, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lead, "out", "0002.patch"), []byte("patch two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lead, ".env"), []byte("X=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	get := func(link string) RelayAnswer {
		body, _ := json.Marshal(map[string]any{"name": link})
		return c.hubAsk(context.Background(), "beta", wire.RelayRequest{Op: "hub", From: "worker", Method: "POST",
			Path: docs.DropGetPath, Body: body})
	}
	read := func(ans RelayAnswer) string {
		t.Helper()
		var got getOutput
		if !ans.OK || json.Unmarshal(ans.Data, &got) != nil {
			t.Fatalf("get answered %+v", ans)
		}
		if !strings.HasPrefix(got.Path, filepath.ToSlash(worker)) {
			t.Fatalf("written to %s, outside the worker's card %s", got.Path, worker)
		}
		b, err := os.ReadFile(filepath.FromSlash(got.Path))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	if got := read(get("http://atrium.ziti/d/" + pub.Slug)); got != mbox {
		t.Fatalf("the document arrived as %q", got)
	}
	if got := read(get("http://atrium.ziti/room/alpha/lead1/files/out/0002.patch")); got != "patch two\n" {
		t.Fatalf("the card's file arrived as %q", got)
	}
	if got := read(get("http://atrium.ziti/room/alpha/lead/files/out/0002.patch")); got != "patch two\n" {
		t.Fatalf("the card's file by handle arrived as %q", got)
	}
	if ans := get("http://atrium.ziti/room/alpha/lead1/files/.env"); ans.OK || ans.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a secret-named file answered %+v", ans)
	}
	if ans := get("http://atrium.ziti/d/no-such-doc"); ans.OK || ans.Code != http.StatusNotFound {
		t.Fatalf("a missing document answered %+v", ans)
	}
}

func TestParseBoardRefReadsEveryShape(t *testing.T) {
	for _, c := range []struct {
		in   string
		want docs.BoardRef
		ok   bool
	}{
		{"http://atrium.ziti/d/three-patches", docs.BoardRef{Doc: "three-patches"}, true},
		{"https://board.example/d/three-patches@2", docs.BoardRef{Doc: "three-patches", Ver: 2}, true},
		{"/d/three-patches", docs.BoardRef{Doc: "three-patches"}, true},
		{"http://h/_hub/docs/three-patches/raw?v=3", docs.BoardRef{Doc: "three-patches", Ver: 3}, true},
		{"http://h/_hub/files/p%20q.txt/raw", docs.BoardRef{Drop: "p q.txt"}, true},
		{"http://h/room/sg4/01a2-b/files/out/a%20b.patch", docs.BoardRef{Room: "sg4", Card: "01a2-b", Path: "out/a b.patch"}, true},
		{"http://h/room/sg4/@lead/files/x.md", docs.BoardRef{Room: "sg4", Card: "lead", Path: "x.md"}, true},
		{"http://h/room/sg4/lead/files/", docs.BoardRef{}, false},
		{"p.txt", docs.BoardRef{}, false},
		{"http://h/#card=x&walk=/a", docs.BoardRef{}, false},
	} {
		got, ok := docs.ParseBoardRef(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got %+v %v, want %+v %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
