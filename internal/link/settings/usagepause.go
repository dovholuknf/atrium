package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

// The usage pause's switch and two limits, on the hub's side, so one number stops every room. The same shape as
// listview.go: a write in any scope is read ahead of routing and kept, the hub passes it to every attached room, and a
// room that attaches later is sent it. The pause itself runs in each room. See internal/daemon/usagepause.go.

// HubUsagePause is the name the hub stores the three values under.
const HubUsagePause = "usage_pause"

// UsagePause is what the hub keeps. A limit that is empty is no limit.
type UsagePause struct {
	Pause    bool   `json:"usage_pause"`
	Weekly   string `json:"usage_limit_weekly"`
	FiveHour string `json:"usage_limit_five_hour"`
}

func usagePauseIn(r *http.Request) (in struct {
	Pause    *bool   `json:"usage_pause"`
	Weekly   *string `json:"usage_limit_weekly"`
	FiveHour *string `json:"usage_limit_five_hour"`
}, found bool, err error) {
	if r.URL.Path != "/v1/settings" || (r.Method != http.MethodPost && r.Method != http.MethodPut) {
		return in, false, nil
	}
	payload, rerr := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(payload))
	if rerr != nil || json.Unmarshal(payload, &in) != nil || (in.Pause == nil && in.Weekly == nil && in.FiveHour == nil) {
		return in, false, nil
	}
	for _, v := range []*string{in.Weekly, in.FiveHour} {
		if v == nil {
			continue
		}
		if n, aerr := strconv.Atoi(strings.TrimSpace(*v)); strings.TrimSpace(*v) != "" && (aerr != nil || n < 1 || n > 100) {
			return in, true, fmt.Errorf("a usage limit is a percent from 1 to 100, or empty for no limit")
		}
	}
	return in, true, nil
}

// NoteUsagePause merges a write that names any of the three into what the hub keeps.
func (p *Service) NoteUsagePause(r *http.Request) (UsagePause, bool, error) {
	in, found, err := usagePauseIn(r)
	if !found || err != nil {
		return UsagePause{}, found, err
	}
	cur, _ := p.hubUsagePauseValue()
	if in.Pause != nil {
		cur.Pause = *in.Pause
	}
	if in.Weekly != nil {
		cur.Weekly = strings.TrimSpace(*in.Weekly)
	}
	if in.FiveHour != nil {
		cur.FiveHour = strings.TrimSpace(*in.FiveHour)
	}
	if s := p.store(); s != nil {
		b, _ := json.Marshal(cur)
		if serr := s.SetHubSetting(HubUsagePause, string(b)); serr != nil {
			log.Printf("[hub] could not store the usage pause: %v", serr)
		}
	}
	return cur, true, nil
}

func (p *Service) hubUsagePauseValue() (UsagePause, bool) {
	var out UsagePause
	s := p.store()
	if s == nil {
		return out, false
	}
	v, err := s.HubSetting(HubUsagePause)
	if err != nil || json.Unmarshal([]byte(v), &out) != nil {
		return UsagePause{}, false
	}
	return out, true
}

// PushUsagePause tells one room the hub's value, for a room that just attached. Nothing is sent when the hub holds none.
func (p *Service) PushUsagePause(room string) {
	v, set := p.hubUsagePauseValue()
	if !set {
		return
	}
	if err := p.postUsagePause(context.Background(), room, v); err != nil {
		log.Printf("[hub] could not pass the usage pause to %s: %v", room, err)
	}
}

// FanUsagePause passes the value to every attached room but skip, which got the write itself. Best effort.
func (p *Service) FanUsagePause(ctx context.Context, v UsagePause, skip string) {
	for _, room := range p.Rooms() {
		if room.Name == skip {
			continue
		}
		if err := p.postUsagePause(ctx, room.Name, v); err != nil {
			log.Printf("[hub] could not pass the usage pause to %s: %v", room.Name, err)
		}
	}
}

// AnswerUsagePause is the ALL view's answer to a write naming it.
func (p *Service) AnswerUsagePause(w http.ResponseWriter, r *http.Request, v UsagePause) {
	p.FanUsagePause(r.Context(), v, "")
	writeJSON(w, http.StatusOK, v)
}

// ApplyUsagePause writes the hub's value into a borrowed settings payload.
func (p *Service) ApplyUsagePause(body map[string]any) {
	if v, set := p.hubUsagePauseValue(); set {
		body["usage_pause"], body["usage_limit_weekly"], body["usage_limit_five_hour"] = v.Pause, v.Weekly, v.FiveHour
	}
}

func (p *Service) postUsagePause(ctx context.Context, room string, v UsagePause) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, _ := json.Marshal(v)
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
