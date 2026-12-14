package publish

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/openziti/zrok/v2/environment/env_core"
	zroksdk "github.com/openziti/zrok/v2/sdk/golang/sdk"

	"github.com/dovholuknf/atrium/internal/link/transport"
)

// PreviewEnv is one zrok environment this machine has.
type PreviewEnv struct {
	Dir   string `json:"dir"`
	Label string `json:"label"`
	OK    bool   `json:"ok"`
	Why   string `json:"why"`
}

// PreviewEnvs are the zrok environments found on this machine: the default one, any other ~/.zrok2* folder, and the
// ones named in `extra` (a data directory's own). Only these can be chosen, so a share never reads an arbitrary path.
func PreviewEnvs(extra ...string) []PreviewEnv {
	home, _ := os.UserHomeDir()
	var dirs []string
	if home != "" {
		if _, err := os.Stat(filepath.Join(home, ".zrok2")); err == nil {
			dirs = append(dirs, "")
		}
		ents, _ := os.ReadDir(home)
		for _, e := range ents {
			if e.IsDir() && strings.HasPrefix(e.Name(), ".zrok2") && e.Name() != ".zrok2" {
				dirs = append(dirs, filepath.Join(home, e.Name()))
			}
		}
	}
	for _, x := range extra {
		if st, err := os.Stat(x); err == nil && st.IsDir() {
			dirs = append(dirs, x)
		}
	}
	host, _ := os.Hostname()
	var out []PreviewEnv
	for _, d := range dirs {
		e := PreviewEnv{Dir: d, Label: "this machine, " + host + " (~/.zrok2)"}
		if d != "" {
			e.Label = filepath.Base(d) + " (" + strings.Replace(d, home, "~", 1) + ")"
		}
		root, err := transport.LoadZrokRoot(d)
		switch {
		case err != nil:
			e.Why = "This environment could not be read: " + err.Error()
		case !root.IsEnabled():
			e.Why = "This environment is not signed in to zrok."
		default:
			e.OK = true
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Dir == "" && out[j].Dir != "" })
	return out
}

// ZrokPreviewBinder puts the previews handler on a reserved name of a zrok public share.
type ZrokPreviewBinder struct{ Extra []string }

func (z ZrokPreviewBinder) root(env string) (env_core.Root, error) {
	for _, e := range PreviewEnvs(z.Extra...) {
		if e.Dir == env {
			root, err := transport.LoadZrokRoot(e.Dir)
			if err != nil {
				return nil, fmt.Errorf("could not read the zrok environment: %w", err)
			}
			if !root.IsEnabled() {
				return nil, fmt.Errorf("that zrok environment is not signed in")
			}
			return root, nil
		}
	}
	return nil, fmt.Errorf("that zrok environment was not found on this machine")
}

func (z ZrokPreviewBinder) Check(cfg PreviewConfig) []PreviewCheck {
	var out []PreviewCheck
	envs := PreviewEnvs(z.Extra...)
	switch {
	case len(envs) == 0:
		out = append(out, PreviewCheck{What: "environment", Why: "This machine has no zrok environment. Run zrok enable on it first."})
	default:
		found := false
		for _, e := range envs {
			if e.Dir == cfg.Env {
				found = true
				out = append(out, PreviewCheck{What: "environment", OK: e.OK, Why: strings.TrimSpace(map[bool]string{true: "zrok works in this environment.", false: e.Why}[e.OK])})
			}
		}
		if !found {
			out = append(out, PreviewCheck{What: "environment", Why: "Pick an environment."})
		}
	}
	if !previewNameRe.MatchString(strings.ToLower(strings.TrimSpace(cfg.Name))) {
		out = append(out, PreviewCheck{What: "name", Why: "Use 4 to 32 lowercase letters, numbers or hyphens."})
	} else {
		out = append(out, PreviewCheck{What: "name", OK: true, Why: "This name looks fine. It is reserved when you save."})
	}
	return out
}

func (z ZrokPreviewBinder) Bind(cfg PreviewConfig, h http.Handler) (net.Listener, string, string, error) {
	root, err := z.root(cfg.Env)
	if err != nil {
		return nil, "", "", err
	}
	if _, err := ReserveZrokNameOn(root, PublicNamespace, cfg.Name); err != nil {
		return nil, "", "", err
	}
	req := &zroksdk.ShareRequest{
		BackendMode: zroksdk.ProxyBackendMode,
		ShareMode:   zroksdk.PublicShareMode,
		Target:      "atrium-previews",
		NameSelections: []zroksdk.NameSelection{
			{NamespaceToken: PublicNamespace, Name: cfg.Name},
		},
	}
	switch cfg.Perm {
	case "password":
		req.BasicAuth = []string{cfg.User + ":" + cfg.Pass}
	case "signin":
		req.OauthProvider = cfg.Provider
		req.OauthEmailAddressPatterns = cfg.Allow
	}
	shr, err := zroksdk.CreateShare(root, req)
	if err != nil {
		return nil, "", "", previewShareErr(cfg.Name, err)
	}
	if len(shr.FrontendEndpoints) == 0 {
		_ = zroksdk.DeleteShare(root, shr)
		return nil, "", "", fmt.Errorf("zrok made the share and gave it no public address")
	}
	ln, err := zroksdk.NewListener(shr.Token, root)
	if err != nil {
		_ = zroksdk.DeleteShare(root, shr)
		return nil, "", "", ZrokSays("the share was created but nothing could answer it", err)
	}
	return ln, shr.Token, strings.TrimRight(shr.FrontendEndpoints[0], "/"), nil
}

var previewHeldByRe = regexp.MustCompile(`in use by share '([A-Za-z0-9]+)'`)

// previewShareErr names the share holding the name: atrium released the one it recorded before asking.
func previewShareErr(name string, err error) error {
	if m := previewHeldByRe.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Errorf("could not share previews: the name %s is held by the zrok share %s, which atrium has no "+
			"record of making. stop that share with zrok2 delete share %s, or pick another name. (%w)", name, m[1], m[1], err)
	}
	return ZrokSays("could not share previews", err)
}

func (z ZrokPreviewBinder) Release(cfg PreviewConfig, token string) {
	if root, err := z.root(cfg.Env); err == nil {
		if err := zroksdk.DeleteShare(root, &zroksdk.Share{Token: token}); err != nil {
			log.Printf("[atrium] could not release the previews share %s: %v", token, err)
		}
	}
}

func (z ZrokPreviewBinder) Unreserve(cfg PreviewConfig) {
	if root, err := z.root(cfg.Env); err == nil {
		if err := ReleaseZrokNameOn(root, PublicNamespace, cfg.Name); err != nil {
			log.Printf("[atrium] could not release the name %s: %v", cfg.Name, err)
		}
	}
}
