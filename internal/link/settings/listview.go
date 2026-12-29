package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/rules"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// The terminal list's sort and grouping, on the hub's side. The same shape as workerpolicy.go: the hub owns it, a write
// in any scope is read ahead of routing and kept in the hub's settings, the hub passes it to every attached room, and a
// room that attaches later is sent it. A phone reaching the hub and a desktop on a room's own port then read one value.
// A grouping expression is refused here as it is at the room, and never stored.

// HubListView is the name the hub stores it under, the room's setting name.
const HubListView = rules.SettingListView

// listViewIn reads `list_view` off a settings write and puts the body back for whoever reads it next.
func listViewIn(r *http.Request) (value string, found bool, err error) {
	if r.URL.Path != "/v1/settings" || (r.Method != http.MethodPost && r.Method != http.MethodPut) {
		return "", false, nil
	}
	payload, rerr := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(payload))
	if rerr != nil {
		return "", false, nil
	}
	var body struct {
		View *json.RawMessage `json:"list_view"`
	}
	if json.Unmarshal(payload, &body) != nil || body.View == nil {
		return "", false, nil
	}
	if err := rules.CheckListView(*body.View); err != nil {
		return "", true, err
	}
	return string(*body.View), true, nil
}

// NoteListView stores the value when a settings write names it. A refused one is not stored.
func (p *Service) NoteListView(r *http.Request) (value string, found bool, err error) {
	value, found, err = listViewIn(r)
	if !found || err != nil {
		return value, found, err
	}
	if s := p.store(); s != nil {
		if serr := s.SetHubSetting(HubListView, value); serr != nil {
			log.Printf("[hub] could not store the list view: %v", serr)
		}
	}
	return value, found, nil
}

// hubListViewValue is what the hub holds, and whether it holds anything.
func (p *Service) hubListViewValue() (string, bool) {
	s := p.store()
	if s == nil {
		return "", false
	}
	v, err := s.HubSetting(HubListView)
	if err != nil || strings.TrimSpace(v) == "" || !json.Valid([]byte(v)) {
		return "", false
	}
	return v, true
}

// PushListView tells one room the hub's value, for a room that just attached. Nothing is sent when the hub holds none.
func (p *Service) PushListView(room string) {
	v, set := p.hubListViewValue()
	if !set {
		return
	}
	if err := p.postListView(context.Background(), room, v); err != nil {
		log.Printf("[hub] could not pass the list view to %s: %v", room, err)
	}
}

// FanListView passes the value to every attached room but skip, which got the write itself. Best effort.
func (p *Service) FanListView(ctx context.Context, value, skip string) {
	for _, room := range p.Rooms() {
		if room.Name == skip {
			continue
		}
		if err := p.postListView(ctx, room.Name, value); err != nil {
			log.Printf("[hub] could not pass the list view to %s: %v", room.Name, err)
		}
	}
}

// AnswerListView is the ALL view's answer to a write naming it.
func (p *Service) AnswerListView(w http.ResponseWriter, r *http.Request, value string) {
	p.FanListView(r.Context(), value, "")
	writeJSON(w, http.StatusOK, map[string]any{"list_view": json.RawMessage(value)})
}

// ApplyListView writes the hub's value into a borrowed settings payload.
func (p *Service) ApplyListView(body map[string]any) {
	if v, set := p.hubListViewValue(); set {
		body["list_view"] = json.RawMessage(v)
	}
}

func (p *Service) postListView(ctx context.Context, room, value string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"list_view": json.RawMessage(value)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://"+p.HostFor(room)+"/v1/settings", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := p.RoomClient(room).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return wire.ErrStatus(res.StatusCode)
	}
	return nil
}
