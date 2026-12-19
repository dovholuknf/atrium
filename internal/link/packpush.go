package link

import (
	"context"
	"io"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/link/wire"
)

// packPushBound is how long one room has to take the notice. It answers at once and applies on its own.
const packPushBound = 10 * time.Second

// PackPush is who was told the agent pack moved, and who could not be reached. A room that was missed applies it on its own
// poll.
type PackPush struct {
	Told      []string `json:"told"`
	Unreached []string `json:"unreached"`
}

// notifyPackUpdated tells every attached room, over the room link, to apply the hub's agent pack now. Best effort: a room
// that does not answer is named, never waited on past packPushBound.
func (p *Proxy) notifyPackUpdated(ctx context.Context) PackPush {
	out := PackPush{Told: []string{}, Unreached: []string{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range p.hub.Rooms() {
		wg.Add(1)
		go func(a wire.Attached) {
			defer wg.Done()
			ok := p.packPush(ctx, a.Name)
			mu.Lock()
			defer mu.Unlock()
			if ok {
				out.Told = append(out.Told, a.Name)
			} else {
				out.Unreached = append(out.Unreached, a.Name)
			}
		}(a)
	}
	wg.Wait()
	sort.Strings(out.Told)
	sort.Strings(out.Unreached)
	return out
}

func (p *Proxy) packPush(ctx context.Context, room string) bool {
	ctx, cancel := context.WithTimeout(ctx, packPushBound)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+hostFor(room)+"/v1/pack-sync", nil)
	if err != nil {
		return false
	}
	res, err := p.roomClient(room).Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	return res.StatusCode == http.StatusAccepted
}

// watchPackTip tells the rooms when the mirror's tip of the hub's agent pack moved since the last look. The first look only
// remembers it, so a hub that just started tells nobody, and the rooms' own poll covers the gap.
func (p *Proxy) watchPackTip(ctx context.Context) { p.packWatch(ctx, p.packTip) }

func (p *Proxy) packWatch(ctx context.Context, mirrorTip func(ctx context.Context, repo, branch string) string) {
	st := p.roomSpecs()
	if st == nil {
		return
	}
	repo, branch, err := st.AgentPack()
	tip := ""
	if err == nil && repo != "" {
		tip = repo + "@" + branch + "@" + mirrorTip(ctx, repo, branch)
	}
	p.setup.mu.Lock()
	was := p.setup.tip
	p.setup.tip = tip
	p.setup.mu.Unlock()
	if was != "" && tip != "" && tip != was {
		p.notifyPackUpdated(ctx)
	}
}
