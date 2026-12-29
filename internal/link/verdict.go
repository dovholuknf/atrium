package link

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

// The hub's half of the bar over a card's html page: the room answers the click, and its answer is recorded on the card's
// item as it passes back. See internal/api/verdict.go.

func verdictPath(p string) bool {
	rest, ok := strings.CutPrefix(p, "/v1/tasks/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, "/verdict")
	return ok && id != "" && !strings.Contains(id, "/")
}

// recordVerdict adds `recorded` and `held` to a room's answer, and on a POST writes the record first. A record that
// fails never fails the answer: the card has the words by now.
func (p *Proxy) recordVerdict(res *http.Response) error {
	if res.Request == nil || res.StatusCode != http.StatusOK || !verdictPath(res.Request.URL.Path) {
		return nil
	}
	st := p.backlogStore()
	if st == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	if err != nil {
		return err
	}
	var in struct {
		Card, Path, Item string
		Verdict          *struct{ Verdict, Note string }
	}
	var all map[string]any
	if json.Unmarshal(raw, &in) == nil && json.Unmarshal(raw, &all) == nil && in.Verdict != nil && backlogIDRe.MatchString(in.Item) {
		approve := in.Verdict.Verdict == "approve"
		text := "Approved " + in.Path + " of " + in.Card + "."
		if !approve {
			text = "Changes requested on " + in.Path + " of " + in.Card + ": " + in.Verdict.Note
		}
		if res.Request.Method == http.MethodPost {
			all["recorded"] = p.writeVerdict(st, in.Item, in.Path, text, approve)
		} else if b, err := st.ItemGet(in.Item); err == nil && strings.Contains(b.Body, text) {
			all["recorded"] = true
		}
		if f, err := st.FlowGet(in.Item); err == nil && approve && f.UI && f.Stage == "mocked" {
			all["held"] = true
		}
		if out, err := json.Marshal(all); err == nil {
			raw = out
		}
	}
	res.Body = io.NopCloser(bytes.NewReader(raw))
	res.ContentLength = int64(len(raw))
	res.Header.Set("Content-Length", strconv.Itoa(len(raw)))
	return nil
}

func (p *Proxy) writeVerdict(st *hubstore.Store, item, page, text string, approve bool) bool {
	b, err := st.ItemAppend(item, text, "board")
	if err != nil {
		log.Printf("[atrium] the answer to %s was not recorded on %s: %v", page, item, err)
		return false
	}
	p.RecordAudit("", "backlog-append", item)
	p.backlogEvent("backlog", map[string]string{"id": b.ID, "dept": b.Dept, "status": b.Status, "title": b.Title})
	f, err := st.FlowGet(item)
	if !approve || err != nil || f.Stage != "mock-reviewed" || !reviewedPage(st, item, page) {
		return true
	}
	if _, err := st.FlowSetStage(hubstore.FlowSet{ItemID: item, Stage: "approved", By: "board"}); err != nil {
		log.Printf("[atrium] approving %s: %v", item, err)
		return true
	}
	p.RecordAudit("", "flow-stage", item+" approved")
	p.backlogEvent("flow", map[string]string{"id": item, "stage": "approved"})
	return true
}

// reviewedPage is whether an approved page can be the mock that was reviewed, so approving another page of the card does
// not approve the item. A review that names no html file, a branch for one, does not say.
func reviewedPage(st *hubstore.Store, item, page string) bool {
	ms, err := st.MockReviews(item)
	if err != nil || len(ms) == 0 {
		return err == nil
	}
	ref := ms[0].MockRef
	if strings.Contains(ref, page) || !strings.Contains(ref, ".html") && !strings.Contains(ref, "/files/") {
		return true
	}
	dir := path.Dir(page)
	return path.Base(page) == "index.html" && dir != "." && strings.Contains(ref, dir+"/")
}
