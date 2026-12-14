package publish

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Share previews with anyone: ONE public zrok share per machine, on a reserved name, that serves published snapshots
// under /p/<random id>/ and nothing else. The hub and each room can each run one. A snapshot lives on the room that made
// it. A hub share keeps only an index of the pages and asks the room for the bytes, so no file travels to the hub.

const (
	PreviewDefaultName = "atrium-previews"
	PreviewMaxDoc      = 2 << 20
	PreviewMaxFile     = 8 << 20
	PreviewMaxDownload = 25 << 20
	PreviewMaxTotal    = 32 << 20
	PreviewMaxFiles    = 200
	PreviewMaxPages    = 50
)

// PreviewLinks are the lifetimes a share offers, and what each is in time.
var PreviewLinks = map[string]time.Duration{
	"1h": time.Hour, "1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "never": 0,
}

// PreviewProviders are the sign-in providers zrok.io's public frontend documents. Offered and accepted: these two only.
var PreviewProviders = []string{"google", "github"}

var (
	previewNameRe = regexp.MustCompile(`^[a-z0-9-]{4,32}$`)
	previewIDRe   = regexp.MustCompile(`^[a-z0-9]{10,32}$`)
)

// PreviewConfig is the one share of a machine.
type PreviewConfig struct {
	Env      string   `json:"env"`
	Name     string   `json:"name"`
	Links    string   `json:"links"`
	Perm     string   `json:"perm"`
	User     string   `json:"user,omitempty"`
	Pass     string   `json:"pass,omitempty"`
	Provider string   `json:"provider,omitempty"`
	Allow    []string `json:"allow,omitempty"`
	On       bool     `json:"on"`
	Set      bool     `json:"set"`
}

// PreviewConfigView is the config as the board reads it: the password never leaves.
type PreviewConfigView struct {
	PreviewConfig
	Pass    string `json:"pass,omitempty"`
	PassSet bool   `json:"pass_set"`
}

type PreviewCheck struct {
	What string `json:"what"`
	OK   bool   `json:"ok"`
	Why  string `json:"why"`
}

// Validate normalises the config and says what is wrong with it, in words.
func (c *PreviewConfig) Validate() error {
	c.Name = strings.ToLower(strings.TrimSpace(c.Name))
	if c.Name == "" {
		c.Name = PreviewDefaultName
	}
	if !previewNameRe.MatchString(c.Name) {
		return errors.New("use 4 to 32 lowercase letters, numbers or hyphens for the share name")
	}
	if c.Links == "" {
		c.Links = "1d"
	}
	if _, ok := PreviewLinks[c.Links]; !ok {
		return errors.New("links last: pick 1h, 1d, 7d, 30d or never")
	}
	switch c.Perm {
	case "", "anyone":
		c.Perm = "anyone"
		c.User, c.Pass, c.Provider, c.Allow = "", "", "", nil
	case "password":
		c.Provider, c.Allow = "", nil
		if strings.TrimSpace(c.User) == "" || c.Pass == "" || strings.Contains(c.User, ":") {
			return errors.New("a password share needs a username without a colon, and a password")
		}
	case "signin":
		c.User, c.Pass = "", ""
		ok := false
		for _, p := range PreviewProviders {
			ok = ok || p == c.Provider
		}
		if !ok {
			return errors.New("sign in with google or github")
		}
		var allow []string
		for _, a := range c.Allow {
			if a = strings.TrimSpace(a); a != "" {
				allow = append(allow, a)
			}
		}
		if len(allow) == 0 {
			return errors.New("list the emails or patterns that may sign in")
		}
		c.Allow = allow
	default:
		return errors.New("permissions: anyone with the link, password or sign in")
	}
	return nil
}

// PreviewBinder puts the handler on the network. zrok is the real one and a test replaces it.
type PreviewBinder interface {
	Check(cfg PreviewConfig) []PreviewCheck
	Bind(cfg PreviewConfig, h http.Handler) (ln net.Listener, token, address string, err error)
	Release(cfg PreviewConfig, token string)
	Unreserve(cfg PreviewConfig)
}

// PreviewPage is one published page.
type PreviewPage struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Path      string         `json:"path"`
	Card      string         `json:"card"`
	Title     string         `json:"title"`
	Room      string         `json:"room,omitempty"`
	Via       string         `json:"via,omitempty"`
	Address   string         `json:"address,omitempty"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt string         `json:"updated_at"`
	ExpiresAt string         `json:"expires_at"`
	Files     map[string]int `json:"files,omitempty"`
	Types     []string       `json:"types,omitempty"`
}

// PreviewView is a page with where its link is.
type PreviewView struct {
	PreviewPage
	Address string `json:"address"`
	Ended   bool   `json:"ended"`
	Where   string `json:"where"`
}

// PreviewFile is one file of a snapshot.
type PreviewFile struct {
	Rel  string
	Type string
	Data []byte
}

// PreviewSnapshot is what a room made of a card's file: nothing is read from the card after this.
type PreviewSnapshot struct {
	Kind  string
	Path  string
	Card  string
	Title string
	Files []PreviewFile
}

type previewLive struct {
	srv   *http.Server
	token string
	cfg   PreviewConfig
}

// Previews is one machine's share.
type Previews struct {
	Dir   string
	B     PreviewBinder
	Board fs.FS
	// Fetch asks the room that holds a page for one of its files. Set on a hub only.
	Fetch func(room, id, rest string, w http.ResponseWriter, r *http.Request)
	Now   func() time.Time
	Where string

	mu      sync.Mutex
	loaded  bool
	cfg     PreviewConfig
	pages   map[string]*PreviewPage
	live    *previewLive
	address string
	failure string
}

func (p *Previews) now() time.Time {
	if p.Now != nil {
		return p.Now().UTC()
	}
	return time.Now().UTC()
}

func (p *Previews) pageDir(id string) string { return filepath.Join(p.Dir, "pages", id) }

func (p *Previews) load() {
	if p.loaded {
		return
	}
	p.loaded = true
	p.pages = map[string]*PreviewPage{}
	if raw, err := os.ReadFile(filepath.Join(p.Dir, "config.json")); err == nil {
		_ = json.Unmarshal(raw, &p.cfg)
	}
	ents, _ := os.ReadDir(filepath.Join(p.Dir, "pages"))
	for _, e := range ents {
		if !previewIDRe.MatchString(e.Name()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(p.pageDir(e.Name()), "meta.json"))
		if err != nil {
			continue
		}
		var pg PreviewPage
		if json.Unmarshal(raw, &pg) == nil && pg.ID == e.Name() {
			p.pages[pg.ID] = &pg
		}
	}
}

func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (p *Previews) saveCfg() error {
	b, _ := json.Marshal(p.cfg)
	return writeAtomic(filepath.Join(p.Dir, "config.json"), b)
}

func (p *Previews) savePage(pg *PreviewPage) error {
	b, _ := json.Marshal(pg)
	return writeAtomic(filepath.Join(p.pageDir(pg.ID), "meta.json"), b)
}

// Config is the share's config as the board reads it.
func (p *Previews) Config() PreviewConfigView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	v := PreviewConfigView{PreviewConfig: p.cfg, PassSet: p.cfg.Pass != ""}
	v.PreviewConfig.Pass = ""
	return v
}

// Raw is the config with its password, for the one that binds the share.
func (p *Previews) Raw() PreviewConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	return p.cfg
}

// Status is the share's state in one word, and why when it is failing.
func (p *Previews) Status() (state, why string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	switch {
	case !p.cfg.Set:
		return "off", ""
	case p.live != nil:
		return "on", ""
	case !p.cfg.On:
		return "off", ""
	default:
		return "failing", p.failure
	}
}

// Check says whether the environment and the name will work, for the form.
func (p *Previews) Check(cfg PreviewConfig) []PreviewCheck {
	out := p.B.Check(cfg)
	if err := cfg.Validate(); err != nil {
		out = append(out, PreviewCheck{What: "setup", Why: err.Error()})
	}
	return out
}

// Save sets the config and puts the share up or down to match. A bad config is refused and nothing changes.
func (p *Previews) Save(cfg PreviewConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	cfg.Set = true
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	if cfg.Perm == "password" && cfg.Pass == "" {
		cfg.Pass = p.cfg.Pass
	}
	old := p.cfg
	p.unbindLocked(false)
	if old.Set && (old.Name != cfg.Name || old.Env != cfg.Env) {
		p.B.Unreserve(old)
	}
	p.cfg = cfg
	if old.Set {
		p.reachPagesLocked(old)
	}
	if err := p.saveCfg(); err != nil {
		return err
	}
	if cfg.On {
		if err := p.bindLocked(); err != nil {
			p.failure = err.Error()
			return err
		}
	}
	return nil
}

// reachPagesLocked makes a change of permissions or link length reach the pages already published: a page made under
// other permissions ends, and a live page takes the new length. Pages held for a hub follow the hub's share, not this one.
func (p *Previews) reachPagesLocked(old PreviewConfig) {
	for id, pg := range p.pages {
		if pg.Via != "" {
			continue
		}
		if old.Perm != p.cfg.Perm {
			p.dropLocked(id)
			continue
		}
		if old.Links != p.cfg.Links && !previewIsEnded(*pg, p.now()) {
			pg.ExpiresAt = ""
			if d := p.ttlLocked(); d > 0 {
				pg.ExpiresAt = p.now().Add(d).Format(time.RFC3339)
			}
			_ = p.savePage(pg)
		}
	}
}

// Remove stops the share, gives the name back and forgets the config. Its pages are ended too.
func (p *Previews) Remove() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	p.unbindLocked(false)
	if p.cfg.Set {
		p.B.Unreserve(p.cfg)
	}
	for id := range p.pages {
		p.dropLocked(id)
	}
	p.cfg = PreviewConfig{}
	_ = os.Remove(filepath.Join(p.Dir, "config.json"))
}

// SetOn turns the share on or off without touching the rest.
func (p *Previews) SetOn(on bool) error {
	c := p.Raw()
	if !c.Set {
		return errors.New("sharing is not set up")
	}
	c.On = on
	return p.Save(c)
}

// Start puts the share back after a restart.
func (p *Previews) Start() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	if p.cfg.Set && p.cfg.On && p.live == nil {
		if err := p.bindLocked(); err != nil {
			p.failure = err.Error()
			log.Printf("[atrium] could not put the previews share back: %v", err)
		}
	}
}

// previewShareRecord is on disk so a share a killed process left holding the name is released by the next bind.
type previewShareRecord struct {
	Token string `json:"token"`
	Env   string `json:"env"`
}

func (p *Previews) shareRecordPath() string { return filepath.Join(p.Dir, "share.json") }

func (p *Previews) releaseRecordedLocked() {
	raw, err := os.ReadFile(p.shareRecordPath())
	if err != nil {
		return
	}
	var rec previewShareRecord
	if json.Unmarshal(raw, &rec) == nil && rec.Token != "" {
		p.B.Release(PreviewConfig{Env: rec.Env}, rec.Token)
	}
	_ = os.Remove(p.shareRecordPath())
}

func (p *Previews) bindLocked() error {
	p.releaseRecordedLocked()
	ln, token, addr, err := p.B.Bind(p.cfg, p.Handler())
	if err != nil {
		return err
	}
	b, _ := json.Marshal(previewShareRecord{Token: token, Env: p.cfg.Env})
	if err := writeAtomic(p.shareRecordPath(), b); err != nil {
		_ = ln.Close()
		p.B.Release(p.cfg, token)
		return fmt.Errorf("could not record the share atrium made: %w", err)
	}
	srv := &http.Server{Handler: p.Handler(), ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	p.live = &previewLive{srv: srv, token: token, cfg: p.cfg}
	p.address = strings.TrimRight(addr, "/")
	p.failure = ""
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("[atrium] the previews share stopped: %v", err)
		}
	}()
	return nil
}

func (p *Previews) unbindLocked(bool) {
	l := p.live
	if l == nil {
		return
	}
	p.live, p.address = nil, ""
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = l.srv.Shutdown(ctx)
	if l.token != "" {
		p.B.Release(l.cfg, l.token)
	}
	_ = os.Remove(p.shareRecordPath())
}

// Shutdown takes the share down and keeps everything, which is what a restart does.
func (p *Previews) Shutdown() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unbindLocked(false)
}

// Base is the public address of the share, or "" when it is not up.
func (p *Previews) Base() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.address
}

func (p *Previews) ttlLocked() time.Duration { return PreviewLinks[p.cfg.Links] }

// Ready is whether pages can be published here now.
// Perm is who the share lets in: anyone, password or signin.
func (p *Previews) Perm() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	return p.cfg.Perm
}

func (p *Previews) Ready() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	return p.live != nil
}

func previewNewID() (string, error) {
	const alpha = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = alpha[int(b[i])%len(alpha)]
	}
	return string(b), nil
}

func (p *Previews) view(pg *PreviewPage) PreviewView {
	end := false
	if pg.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, pg.ExpiresAt); err == nil && !t.After(p.now()) {
			end = true
		}
	}
	v := PreviewView{PreviewPage: *pg, Ended: end, Where: p.Where}
	v.Files, v.Types = nil, nil
	if pg.Address != "" {
		v.Address = pg.Address
	} else if p.address != "" {
		v.Address = p.address + "/p/" + pg.ID + "/"
	}
	return v
}

// Publish stores a snapshot and answers its link. The same card and path is updated in place: same link, same expiry.
func (p *Previews) Publish(s PreviewSnapshot) (PreviewView, error) {
	return p.put(s, "", "", "", false)
}

// Hold stores a snapshot whose link lives on a hub share: the hub chose the id and the expiry.
func (p *Previews) Hold(s PreviewSnapshot, id, expires, address string) (PreviewView, error) {
	if !previewIDRe.MatchString(id) {
		return PreviewView{}, errors.New("not a valid page id")
	}
	return p.put(s, id, expires, address, true)
}

func (p *Previews) put(s PreviewSnapshot, id, expires, address string, held bool) (PreviewView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	if p.live == nil && !held {
		return PreviewView{}, errors.New("the share is not on")
	}
	var pg *PreviewPage
	for _, o := range p.pages {
		if o.Card == s.Card && o.Path == s.Path && (held == (o.Via == "hub")) {
			pg = o
		}
	}
	now := p.now().Format(time.RFC3339)
	if pg == nil {
		if len(p.pages) >= PreviewMaxPages {
			return PreviewView{}, fmt.Errorf("this share already has %d pages. stop one first", PreviewMaxPages)
		}
		if id == "" {
			var err error
			if id, err = previewNewID(); err != nil {
				return PreviewView{}, err
			}
		}
		pg = &PreviewPage{ID: id, CreatedAt: now, ExpiresAt: expires}
		pg.Address = address
		if held {
			pg.Via = "hub"
		} else if d := p.ttlLocked(); d > 0 {
			pg.ExpiresAt = p.now().Add(d).Format(time.RFC3339)
		}
	}
	if previewIsEnded(*pg, p.now()) && !held {
		pg.ExpiresAt = ""
		if d := p.ttlLocked(); d > 0 {
			pg.ExpiresAt = p.now().Add(d).Format(time.RFC3339)
		}
	}
	pg.Kind, pg.Path, pg.Card, pg.Title, pg.UpdatedAt = s.Kind, s.Path, s.Card, s.Title, now
	if address != "" {
		pg.Address = address
	}
	pg.Files, pg.Types = map[string]int{}, nil
	dir := p.pageDir(pg.ID)
	fresh := dir + ".new"
	_ = os.RemoveAll(fresh)
	if err := os.MkdirAll(filepath.Join(fresh, "f"), 0o700); err != nil {
		return PreviewView{}, err
	}
	for _, f := range s.Files {
		n := len(pg.Types)
		if err := os.WriteFile(filepath.Join(fresh, "f", strconv.Itoa(n)), f.Data, 0o600); err != nil {
			_ = os.RemoveAll(fresh)
			return PreviewView{}, err
		}
		pg.Files[f.Rel] = n
		pg.Types = append(pg.Types, f.Type)
	}
	_ = os.RemoveAll(dir)
	if err := os.Rename(fresh, dir); err != nil {
		return PreviewView{}, err
	}
	if err := p.savePage(pg); err != nil {
		return PreviewView{}, err
	}
	p.pages[pg.ID] = pg
	return p.view(pg), nil
}

// Register records a page that a room holds, on a hub share. The hub keeps this index and no bytes.
func (p *Previews) Register(room string, in PreviewPage) (PreviewView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	if p.live == nil {
		return PreviewView{}, errors.New("the share is not on")
	}
	if !previewIDRe.MatchString(in.ID) || room == "" {
		return PreviewView{}, errors.New("not a valid page")
	}
	if in.Kind != "md" && in.Kind != "html" && in.Kind != "file" && in.Kind != "download" {
		return PreviewView{}, errors.New("not a valid page")
	}
	pg := p.pages[in.ID]
	if pg != nil && pg.Room != room {
		return PreviewView{}, errors.New("that page belongs to another room")
	}
	now := p.now().Format(time.RFC3339)
	if pg == nil {
		if len(p.pages) >= PreviewMaxPages {
			return PreviewView{}, fmt.Errorf("this share already has %d pages. stop one first", PreviewMaxPages)
		}
		pg = &PreviewPage{ID: in.ID, CreatedAt: now, Room: room}
		if d := p.ttlLocked(); d > 0 {
			pg.ExpiresAt = p.now().Add(d).Format(time.RFC3339)
		}
	} else if previewIsEnded(*pg, p.now()) {
		pg.ExpiresAt = ""
		if d := p.ttlLocked(); d > 0 {
			pg.ExpiresAt = p.now().Add(d).Format(time.RFC3339)
		}
	}
	pg.Kind, pg.Path, pg.Card, pg.Title, pg.UpdatedAt = in.Kind, in.Path, in.Card, in.Title, now
	if err := p.savePage(pg); err != nil {
		return PreviewView{}, err
	}
	p.pages[pg.ID] = pg
	return p.view(pg), nil
}

// ExpiryFor is the expiry a page published now would get: "" for never.
func (p *Previews) ExpiryFor() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	if d := p.ttlLocked(); d > 0 {
		return p.now().Add(d).Format(time.RFC3339)
	}
	return ""
}

func (p *Previews) dropLocked(id string) {
	if !previewIDRe.MatchString(id) {
		return
	}
	delete(p.pages, id)
	_ = os.RemoveAll(p.pageDir(id))
}

// Stop ends one page for good.
func (p *Previews) Stop(id string) (*PreviewPage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	pg := p.pages[id]
	if pg == nil {
		return nil, false
	}
	cp := *pg
	p.dropLocked(id)
	return &cp, true
}

// ImagesOf are the images of the last snapshot of one file of one card, live or ended, so that sharing it again keeps them.
func (p *Previews) ImagesOf(card, path string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	var out []string
	for _, pg := range p.pages {
		if pg.Card == card && pg.Path == path && pg.Kind == "md" {
			for k := range pg.Files {
				if k != pg.Path {
					out = append(out, k)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// Find is the live page of one file of one card, or nil.
func (p *Previews) Find(card, path string) *PreviewView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	for _, pg := range p.pages {
		if pg.Card == card && pg.Path == path {
			v := p.view(pg)
			if v.Ended {
				return nil
			}
			return &v
		}
	}
	return nil
}

// List is every page, newest first.
func (p *Previews) List() []PreviewView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	out := make([]PreviewView, 0, len(p.pages))
	for _, pg := range p.pages {
		out = append(out, p.view(pg))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// Own is List without the pages this machine only holds for a hub share.
func (p *Previews) Own() []PreviewView {
	var out []PreviewView
	for _, v := range p.List() {
		if v.Via == "" {
			out = append(out, v)
		}
	}
	return out
}

// FindByID is one page, or nil.
func (p *Previews) FindByID(id string) *PreviewPage {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	if pg := p.pages[id]; pg != nil {
		cp := *pg
		return &cp
	}
	return nil
}

// Sweep drops the folders of pages that ended long ago. An ended page stays listed for a day so it can be shared again.
func (p *Previews) Sweep() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	for id, pg := range p.pages {
		if t, err := time.Parse(time.RFC3339, pg.ExpiresAt); err == nil && p.now().Sub(t) > 24*time.Hour {
			p.dropLocked(id)
		}
	}
}
