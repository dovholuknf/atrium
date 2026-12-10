package publish

import (
	"encoding/json"
	"net/http"
	"strings"
)

// PreviewsAdmin is the settings surface of one share, the same on a room and on the hub.
type PreviewsAdmin struct {
	P *Previews
	// Own lists only the pages made on this machine's share: a room also holds pages for the hub's.
	Own bool
	// OnStop is told of a page that was stopped here, so the room that holds it can drop it.
	OnStop func(PreviewPage)
	Extra  []string
}

type previewsView struct {
	Set       bool              `json:"set"`
	On        bool              `json:"on"`
	State     string            `json:"state"`
	Why       string            `json:"why"`
	Address   string            `json:"address"`
	Config    PreviewConfigView `json:"config"`
	Envs      []PreviewEnv      `json:"envs"`
	Providers []string          `json:"providers"`
	Links     []string          `json:"links"`
	Pages     []PreviewView     `json:"pages"`
}

func (a PreviewsAdmin) View() any {
	state, why := a.P.Status()
	cfg := a.P.Config()
	pages := a.P.List()
	if a.Own {
		pages = a.P.Own()
	}
	return previewsView{
		Set: cfg.Set, On: cfg.On, State: state, Why: why, Address: a.P.Base(), Config: cfg,
		Envs: PreviewEnvs(a.Extra...), Providers: PreviewProviders, Links: []string{"1h", "1d", "7d", "30d", "never"},
		Pages: pages,
	}
}

func (a PreviewsAdmin) Save(body []byte) error {
	var c PreviewConfig
	if err := json.Unmarshal(body, &c); err != nil {
		return err
	}
	return a.P.Save(c)
}

func (a PreviewsAdmin) Remove() error { a.P.Remove(); return nil }

func (a PreviewsAdmin) SetOn(on bool) error { return a.P.SetOn(on) }

func (a PreviewsAdmin) Check(body []byte) any {
	var c PreviewConfig
	_ = json.Unmarshal(body, &c)
	return a.P.Check(c)
}

func (a PreviewsAdmin) StopPage(id string) error {
	pg, ok := a.P.Stop(id)
	if !ok {
		return DocShareErr(http.StatusNotFound, "that page is not on this share")
	}
	if a.OnStop != nil {
		a.OnStop(*pg)
	}
	return nil
}

func (a PreviewsAdmin) ServeHeld(w http.ResponseWriter, r *http.Request, id, rest string) {
	a.P.ServeHeld(w, r, id, strings.TrimPrefix(rest, "/"))
}
