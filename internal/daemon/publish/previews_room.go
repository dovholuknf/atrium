package publish

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
)

type previewHolder struct {
	once sync.Once
	p    *Previews
}

// Previews is this room's own share and the pages it holds for the hub's.
func (d *Service) Previews() *Previews {
	d.Prev.once.Do(func() {
		dir := filepath.Dir(d.opts().DBPath)
		d.Prev.p = &Previews{
			Dir: filepath.Join(dir, "previews"), B: ZrokPreviewBinder{Extra: []string{filepath.Join(dir, "zrok")}},
			Board: api.EmbeddedBoard(), Where: "shared through " + d.opts().Room,
		}
	})
	return d.Prev.p
}

type hubPreviewState struct {
	On   bool   `json:"on"`
	Base string `json:"base"`
	Perm string `json:"perm"`
}

// hubPreviews asks the hub, and says whether it answered and has a share that is on.
func (d *Service) hubPreviews(method, path string, body any) (json.RawMessage, int, string, bool) {
	if d.Hub == nil {
		return nil, 0, "", false
	}
	var raw json.RawMessage
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	code, data, msg := d.Hub(ctx, method, path, raw)
	return data, code, msg, code == http.StatusOK
}

func (d *Service) hubShareOn() bool {
	on, _ := d.hubShare()
	return on
}

// hubShare is whether the hub's share is on, and who it lets in.
func (d *Service) hubShare() (bool, string) {
	data, _, _, ok := d.hubPreviews(http.MethodGet, "/_hub/previews/status", nil)
	var st hubPreviewState
	if !ok || json.Unmarshal(data, &st) != nil || !st.On {
		return false, ""
	}
	return true, st.Perm
}

func previewKindOf(rel string) (string, bool) {
	switch api.PageKind(filepath.Ext(rel)) {
	case "md":
		return "md", true
	case "html":
		return "html", true
	case "pdf", "image", "text":
		return "file", true
	}
	return "download", true
}

// MakeDocShare publishes one file of a card on the hub's share when the hub answers and has one on, and on this room's
// own share when it does not. A second press on a file already shared answers the same link, and Update copies it again.
func (d *Service) MakeDocShare(taskID string, req api.DocShareRequest) (any, error) {
	task, err := d.st.Get(taskID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(task.Worktree) == "" {
		return nil, DocShareErr(http.StatusBadRequest, "this card has no directory")
	}
	rel := strings.TrimSpace(req.Path)
	if rel == "" {
		return nil, DocShareErr(http.StatusBadRequest, "say which file")
	}
	kind, ok := previewKindOf(rel)
	if !ok {
		return nil, DocShareErr(http.StatusBadRequest, "only a markdown, html, pdf, image or text file can be shared")
	}
	pv := d.Previews()
	if old := pv.Find(taskID, rel); old != nil && !req.Update {
		return d.previewShown(*old), nil
	}
	var contain Contain
	if d.ap != nil {
		contain = d.ap.ContainedOrOpen
	}
	var snap PreviewSnapshot
	if kind == "md" {
		images := req.Images
		if len(images) == 0 {
			images = pv.ImagesOf(taskID, rel)
		}
		snap, err = SnapshotMarkdown(task.Worktree, rel, images, contain)
	} else if kind == "file" {
		snap, err = SnapshotFile(task.Worktree, rel, contain)
	} else if kind == "download" {
		snap, err = SnapshotDownload(task.Worktree, rel, contain)
	} else {
		snap, err = SnapshotHTML(task.Worktree, rel, contain)
	}
	if err != nil {
		return nil, err
	}
	snap.Card = taskID

	if d.hubShareOn() {
		id := ""
		if old := pv.Find(taskID, rel); old != nil && old.Via == "hub" {
			id = old.ID
		}
		if id == "" {
			var e error
			if id, e = previewNewID(); e != nil {
				return nil, e
			}
		}
		data, code, msg, ok := d.hubPreviews(http.MethodPost, "/_hub/previews/pages", map[string]any{
			"id": id, "kind": kind, "path": rel, "card": taskID, "title": snap.Title,
		})
		if !ok {
			return nil, DocShareErr(statusOr(code, http.StatusBadGateway), "%s", msg)
		}
		var hv PreviewView
		if err := json.Unmarshal(data, &hv); err != nil {
			return nil, err
		}
		v, err := pv.Hold(snap, id, hv.ExpiresAt, hv.Address)
		if err != nil {
			return nil, err
		}
		v.Where = "shared through the hub"
		return v, nil
	}
	if !pv.Ready() {
		return nil, DocShareErr(http.StatusConflict, "sharing is not set up: turn on Share previews with anyone under settings, atrium connections")
	}
	v, err := pv.Publish(snap)
	if err != nil {
		return nil, DocShareErr(http.StatusBadRequest, "%s", err.Error())
	}
	return v, nil
}

func statusOr(code, def int) int {
	if code >= 400 {
		return code
	}
	return def
}

func (d *Service) previewShown(v PreviewView) PreviewView {
	if v.Via == "hub" {
		v.Where = "shared through the hub"
	}
	return v
}

// DocShareOf is the live share of one file of a card, or nil.
func (d *Service) DocShareOf(taskID, p string) any {
	if v := d.Previews().Find(taskID, strings.TrimSpace(p)); v != nil {
		return d.previewShown(*v)
	}
	return nil
}

// DocShareSetup says whether a Share publicly press would land anywhere, where, and who the link lets in. `down` is a
// share that is set up and on but not answering.
func (d *Service) DocShareSetup() any {
	where, perm := "", ""
	pv := d.Previews()
	if on, hp := d.hubShare(); on {
		where, perm = "shared through the hub", hp
	} else if pv.Ready() {
		where, perm = "shared through "+d.opts().Room, pv.Perm()
	}
	state, why := pv.Status()
	return map[string]any{"ready": where != "", "where": where, "perm": perm, "down": where == "" && state == "failing", "why": why}
}

// StopDocShare ends one page for good, on the hub's share too when that is where it lives.
func (d *Service) StopDocShare(id string) error {
	pv := d.Previews()
	pg, ok := pv.Stop(id)
	if !ok {
		return DocShareErr(http.StatusNotFound, "that document is not shared")
	}
	if pg.Via == "hub" {
		d.hubPreviews(http.MethodPost, "/_hub/previews/pages/stop", map[string]any{"id": pg.ID})
	}
	return nil
}

// StopDocShareFor ends the share of one file of a card.
func (d *Service) StopDocShareFor(taskID, p string) error {
	v := d.Previews().Find(taskID, strings.TrimSpace(p))
	if v == nil {
		return DocShareErr(http.StatusNotFound, "that document is not shared")
	}
	return d.StopDocShare(v.ID)
}

// DocShares is every page on this room's own share, for the settings list.
func (d *Service) DocShares() any { return d.Previews().Own() }

func (d *Service) RestoreDocShares() { go d.Previews().Start() }

func (d *Service) SweepDocShares() { d.Previews().Sweep() }

func (d *Service) StopAllDocShares() { d.Previews().Shutdown() }

// PreviewsAdmin is this room's settings surface for its own share. Stopping a page that lives on the hub's share is the
// hub's to do, so a page stopped here tells the hub only when it was held for it.
func (d *Service) PreviewsAdmin() PreviewsAdmin {
	return PreviewsAdmin{P: d.Previews(), Own: true, Extra: []string{filepath.Join(filepath.Dir(d.opts().DBPath), "zrok")}}
}
