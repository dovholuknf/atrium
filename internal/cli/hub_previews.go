package cli

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"context"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/daemon/publish"
	"github.com/dovholuknf/atrium/internal/link"
)

// hubPreviews is the hub's own "Share previews with anyone": one zrok share that serves an index of the pages its
// rooms hold, and asks the room for the bytes. It is link.HubPreviews over publish.Previews.
type hubPreviews struct {
	publish.PreviewsAdmin
	proxy *link.Proxy
}

func newHubPreviews(dir string, proxy *link.Proxy) *hubPreviews {
	extra := filepath.Join(dir, "zrok")
	pv := &publish.Previews{
		Dir: filepath.Join(dir, "previews"), B: publish.ZrokPreviewBinder{Extra: []string{extra}},
		Board: api.EmbeddedBoard(), Where: "shared through the hub", Fetch: proxy.FetchHeld,
	}
	h := &hubPreviews{proxy: proxy}
	h.PreviewsAdmin = publish.PreviewsAdmin{P: pv, Extra: []string{extra}, OnStop: func(pg publish.PreviewPage) {
		if pg.Room != "" {
			go proxy.DropHeld(pg.Room, pg.ID)
		}
	}}
	return h
}

func (h *hubPreviews) run(ctx context.Context) {
	go h.P.Start()
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				h.P.Shutdown()
				return
			case <-t.C:
				h.P.Sweep()
			}
		}
	}()
}

func (h *hubPreviews) RoomStatus() any {
	return map[string]any{"on": h.P.Ready(), "base": h.P.Base(), "perm": h.P.Perm()}
}

func (h *hubPreviews) RoomRegister(room string, body []byte) (any, error) {
	var in publish.PreviewPage
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	return h.P.Register(room, in)
}

func (h *hubPreviews) RoomStop(room string, body []byte) error {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return err
	}
	pg := h.P.FindByID(in.ID)
	if pg == nil || pg.Room != room {
		return errors.New("that page is not this room's")
	}
	h.P.Stop(in.ID)
	return nil
}
