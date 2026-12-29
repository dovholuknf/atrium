package store

import (
	"errors"
	"sort"
	"strings"
	"time"
)

// Where a repository lives on this machine. A provider is the operator saying "under D:/git/github, directories are
// org/repo". It does no URL parsing, no cloning and no network call, and holds no credential. See
// `docs/runtime/providers-design.md`.

// ProviderKinds is every type a provider may be. Checked here and not by a SQL constraint, which SQLite cannot alter.
var ProviderKinds = []string{"git"}

// ProviderForges is every forge a provider's host may speak. Empty is also valid
// and means infer from the host. A SLICE, NOT A CHECK, for the reason above.
var ProviderForges = []string{"github", "bitbucket", "gitlab", "none"}

// Provider is one named root and what is true about it.
type Provider struct {
	// Name is as the operator typed it, and it is the key. Renaming is a
	// delete plus an add, because everything refers to a provider by this
	// string and a cascade is a separate question.
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Root is the directory holding orgs. `D:/git/github`.
	Root string `json:"root"`
	// Worktrees is the toggle, and WorktreeRoot is only meaningful while it is
	// on. Turning it off is refused while that directory holds anything: see
	// `worktreeRootBlockers` in internal/api.
	Worktrees    bool   `json:"worktrees"`
	WorktreeRoot string `json:"worktree_root"`
	// Host is optional and is the join to a recogniser. `github.com`. With it,
	// an org and a repo turn back into a URL, and a recogniser's cwd can one
	// day be a provider reference rather than an absolute path. Empty means
	// this provider is local only, which is a real arrangement.
	Host string `json:"host"`
	// Forge is what the host speaks: one of ProviderForges, or empty to infer it
	// from Host. ForgeCmd overrides the NAME of the forge's command, for a wrapper
	// on a machine. It is a name, never a token.
	Forge    string `json:"forge"`
	ForgeCmd string `json:"forge_cmd"`
	// Enabled off keeps every row and contributes nothing. The alternative for
	// a drive that is not plugged in would be deleting the provider, which
	// throws away every typed repository and every hidden decision.
	Enabled bool `json:"enabled"`
	// Exclude is one glob per line, matched against the path relative to the
	// root. "Never adopt these", where `hidden` on a repository is "I adopted
	// this and I do not want it".
	Exclude string `json:"exclude"`
	// MaxRepos bounds adoption for this provider. 0 means the built-in
	// default. Per provider because the failure is per root: one holding five
	// repositories beside one holding four hundred is the ordinary case.
	MaxRepos int `json:"max_repos"`

	// OBSERVED, NEVER TYPED. The rule the cards and the sources already
	// follow: what a machine reports never overwrites what a human wrote, and
	// it never arrives through a save. `RecordProviderScan` is the only writer.
	LastError  string     `json:"last_error"`
	LastScan   string     `json:"last_scan"`
	LastScanAt *time.Time `json:"last_scan_at,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ProviderRepo is one repository under a provider. The row is durable, and `Path` and `Present` are worked out on every
// read. So a repository on a drive that is not plugged in is drawn as missing, and nothing typed is lost.
type ProviderRepo struct {
	Provider string `json:"provider"`
	Org      string `json:"org"`
	Repo     string `json:"repo"`
	// Hidden is a durable no. Without it there is nothing to stop the next
	// discovery re-adopting something deliberately dismissed.
	Hidden    bool      `json:"hidden"`
	AdoptedAt time.Time `json:"adopted_at"`
	Notes     string    `json:"notes"`

	// Derived on read, never stored and never written back.
	Path    string `json:"path"`
	Present bool   `json:"present"`
}

// providerKey folds a name so `GitHub` and `github` are one provider.
func providerKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ProviderPath is where a repository lives: `root/org/repo`, or `root/repo` with an empty org.
func ProviderPath(root, org, repo string) string {
	root = slashed(root)
	org = strings.Trim(strings.TrimSpace(org), "/")
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if root == "" || repo == "" || strings.Contains(org, "..") || strings.Contains(repo, "..") {
		return ""
	}
	if org == "" {
		return root + "/" + repo
	}
	return root + "/" + org + "/" + repo
}

const providerColumns = `name, kind, root, worktrees, worktree_root, host, enabled,
	exclude, max_repos, forge, forge_cmd, last_error, last_scan, last_scan_at, created_at, updated_at`

func scanProvider(sc interface{ Scan(...any) error }) (*Provider, error) {
	var (
		p                  Provider
		worktrees, enabled int
		scanAt             string
		created, updated   string
	)
	if err := sc.Scan(&p.Name, &p.Kind, &p.Root, &worktrees, &p.WorktreeRoot, &p.Host,
		&enabled, &p.Exclude, &p.MaxRepos, &p.Forge, &p.ForgeCmd, &p.LastError, &p.LastScan, &scanAt,
		&created, &updated); err != nil {
		return nil, err
	}
	p.Worktrees = worktrees != 0
	p.Enabled = enabled != 0
	if scanAt != "" {
		t, err := parseTS(scanAt)
		if err != nil {
			return nil, err
		}
		p.LastScanAt = &t
	}
	var err error
	if p.CreatedAt, err = parseTS(created); err != nil {
		return nil, err
	}
	if p.UpdatedAt, err = parseTS(updated); err != nil {
		return nil, err
	}
	return &p, nil
}

// Providers lists every row, by name.
func (st *Store) Providers() ([]*Provider, error) {
	var out []*Provider
	err := st.guard(func() error {
		out = nil
		rows, err := st.db.Query(`SELECT ` + providerColumns +
			` FROM provider ORDER BY name_key ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			p, err := scanProvider(rows)
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

// ErrNoProvider is what a name nothing answers to comes back as.
var ErrNoProvider = errors.New("no provider by that name")

// Provider returns one row, found by folded name, so a URL does not have to
// match the operator's capitals.
func (st *Store) Provider(name string) (*Provider, error) {
	var p *Provider
	err := st.guard(func() error {
		row := st.db.QueryRow(`SELECT `+providerColumns+` FROM provider WHERE name_key = ?`,
			providerKey(name))
		got, err := scanProvider(row)
		if err != nil {
			return err
		}
		p = got
		return nil
	})
	return p, err
}

// SaveProvider creates or replaces a row. `last_error`, `last_scan` and `last_scan_at` are observed, so a save leaves
// them alone. Checks that need the filesystem, such as overlapping roots, are in internal/api.
func (st *Store) SaveProvider(p Provider) (*Provider, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return nil, errors.New("a provider needs a name. it is the name you will refer to it by")
	}
	if strings.ContainsAny(p.Name, "/\\") {
		return nil, errors.New("a provider name cannot contain a slash")
	}
	p.Kind = strings.TrimSpace(p.Kind)
	if p.Kind == "" {
		p.Kind = "git"
	}
	if !knownKind(p.Kind) {
		return nil, errors.New("there is no provider type called " + p.Kind +
			". the only one so far is git")
	}
	p.Root = slashed(p.Root)
	p.WorktreeRoot = slashed(p.WorktreeRoot)
	if p.Root == "" {
		return nil, errors.New(
			"a provider needs a root folder: the directory its repositories live under")
	}
	if p.Worktrees && p.WorktreeRoot == "" {
		return nil, errors.New("worktree support needs a folder to put worktrees in")
	}
	if p.MaxRepos < 0 {
		p.MaxRepos = 0
	}
	p.Host = strings.TrimSpace(p.Host)
	p.Forge = strings.ToLower(strings.TrimSpace(p.Forge))
	if p.Forge != "" && !knownForge(p.Forge) {
		return nil, errors.New("there is no forge called " + p.Forge + ". the choices are " +
			strings.Join(ProviderForges, ", ") + ", or leave it empty to infer it from the host")
	}
	p.ForgeCmd = strings.TrimSpace(p.ForgeCmd)
	if strings.ContainsAny(p.ForgeCmd, " \t\r\n/\\=") {
		return nil, errors.New("the forge command is a command name such as gh, with no path, spaces or token in it")
	}

	err := st.guard(func() error {
		stamp := ts(st.now())
		created := stamp
		row := st.db.QueryRow(`SELECT created_at FROM provider WHERE name_key = ?`,
			providerKey(p.Name))
		var had string
		if err := row.Scan(&had); err == nil {
			created = had
		}
		worktrees, enabled := 0, 0
		if p.Worktrees {
			worktrees = 1
		}
		if p.Enabled {
			enabled = 1
		}
		// The conflict is on the folded `name_key`, so saving `GitHub` over `github` is an update. The first spelling
		// of `name` is kept, because everything else refers to it.
		_, err := st.db.Exec(`INSERT INTO provider
			(name, name_key, kind, root, worktrees, worktree_root, host, enabled,
			 exclude, max_repos, forge, forge_cmd, last_error, last_scan, last_scan_at, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,'','','',?,?)
			ON CONFLICT(name_key) DO UPDATE SET
				kind = excluded.kind, root = excluded.root,
				worktrees = excluded.worktrees, worktree_root = excluded.worktree_root,
				host = excluded.host, enabled = excluded.enabled,
				exclude = excluded.exclude, max_repos = excluded.max_repos,
				forge = excluded.forge, forge_cmd = excluded.forge_cmd, updated_at = excluded.updated_at`,
			p.Name, providerKey(p.Name), p.Kind, p.Root, worktrees, p.WorktreeRoot,
			p.Host, enabled, p.Exclude, p.MaxRepos, p.Forge, p.ForgeCmd, created, stamp)
		return err
	})
	if err != nil {
		return nil, err
	}
	return st.Provider(p.Name)
}

// DeleteProvider removes a provider and its repository rows. It touches no card.
func (st *Store) DeleteProvider(name string) error {
	return st.guard(func() error {
		key := providerKey(name)
		// Not left to ON DELETE CASCADE, which works only while the `foreign_keys` pragma is on.
		if _, err := st.db.Exec(`DELETE FROM provider_repo
			WHERE provider IN (SELECT name FROM provider WHERE name_key = ?)`, key); err != nil {
			return err
		}
		_, err := st.db.Exec(`DELETE FROM provider WHERE name_key = ?`, key)
		return err
	})
}

// RecordProviderScan writes what a discovery run saw. It is apart from SaveProvider so a form post cannot claim a scan.
func (st *Store) RecordProviderScan(name, summary, failed string) error {
	return st.guard(func() error {
		_, err := st.db.Exec(
			`UPDATE provider SET last_scan = ?, last_error = ?, last_scan_at = ?
			   WHERE name_key = ?`,
			summary, failed, ts(st.now()), providerKey(name))
		return err
	})
}

const providerRepoColumns = `provider, org, repo, hidden, adopted_at, notes`

func scanProviderRepo(sc interface{ Scan(...any) error }) (*ProviderRepo, error) {
	var (
		r       ProviderRepo
		hidden  int
		adopted string
	)
	if err := sc.Scan(&r.Provider, &r.Org, &r.Repo, &hidden, &adopted, &r.Notes); err != nil {
		return nil, err
	}
	r.Hidden = hidden != 0
	var err error
	if r.AdoptedAt, err = parseTS(adopted); err != nil {
		return nil, err
	}
	return &r, nil
}

// ProviderRepos lists what is known under one provider. `Path` is filled in and `Present` is not: see `fillPresence` in
// internal/api.
func (st *Store) ProviderRepos(name string) ([]*ProviderRepo, error) {
	p, err := st.Provider(name)
	if err != nil {
		return nil, err
	}
	var out []*ProviderRepo
	err = st.guard(func() error {
		out = nil
		rows, err := st.db.Query(`SELECT `+providerRepoColumns+
			` FROM provider_repo WHERE provider = ? ORDER BY org_key ASC, repo_key ASC`, p.Name)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanProviderRepo(rows)
			if err != nil {
				return err
			}
			r.Path = ProviderPath(p.Root, r.Org, r.Repo)
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// SaveProviderRepo creates or updates one repository row. The directory need not exist yet.
func (st *Store) SaveProviderRepo(r ProviderRepo) (*ProviderRepo, error) {
	p, err := st.Provider(r.Provider)
	if err != nil {
		return nil, err
	}
	r.Provider = p.Name
	r.Org = strings.Trim(strings.TrimSpace(r.Org), "/")
	r.Repo = strings.Trim(strings.TrimSpace(r.Repo), "/")
	if r.Repo == "" {
		return nil, errors.New("a repository needs a name")
	}
	if strings.ContainsAny(r.Repo, "/\\") || strings.ContainsAny(r.Org, "/\\") {
		return nil, errors.New("an org and a repo are one path segment each, with no slashes")
	}
	if r.Repo == "." || r.Repo == ".." || r.Org == "." || r.Org == ".." {
		return nil, errors.New("an org and a repo are names, and . and .. are not names")
	}
	err = st.guard(func() error {
		adopted := ts(st.now())
		row := st.db.QueryRow(`SELECT adopted_at FROM provider_repo
			WHERE provider = ? AND org_key = ? AND repo_key = ?`,
			r.Provider, providerKey(r.Org), providerKey(r.Repo))
		var had string
		if err := row.Scan(&had); err == nil {
			adopted = had
		}
		hidden := 0
		if r.Hidden {
			hidden = 1
		}
		_, err := st.db.Exec(`INSERT INTO provider_repo
			(provider, org, repo, org_key, repo_key, hidden, adopted_at, notes)
			VALUES (?,?,?,?,?,?,?,?)
			ON CONFLICT(provider, org_key, repo_key) DO UPDATE SET
				org = excluded.org, repo = excluded.repo,
				hidden = excluded.hidden, notes = excluded.notes`,
			r.Provider, r.Org, r.Repo, providerKey(r.Org), providerKey(r.Repo),
			hidden, adopted, r.Notes)
		return err
	})
	if err != nil {
		return nil, err
	}
	r.AdoptedAt = st.now()
	r.Path = ProviderPath(p.Root, r.Org, r.Repo)
	return &r, nil
}

// HideProviderRepo sets or clears the durable no.
func (st *Store) HideProviderRepo(provider, org, repo string, hidden bool) error {
	return st.guard(func() error {
		n := 0
		if hidden {
			n = 1
		}
		_, err := st.db.Exec(`UPDATE provider_repo SET hidden = ?
			WHERE provider IN (SELECT name FROM provider WHERE name_key = ?)
			  AND org_key = ? AND repo_key = ?`,
			n, providerKey(provider), providerKey(org), providerKey(repo))
		return err
	})
}

// ForgetProviderRepo removes a row for good. Nothing else deletes one.
func (st *Store) ForgetProviderRepo(provider, org, repo string) error {
	return st.guard(func() error {
		_, err := st.db.Exec(`DELETE FROM provider_repo
			WHERE provider IN (SELECT name FROM provider WHERE name_key = ?)
			  AND org_key = ? AND repo_key = ?`,
			providerKey(provider), providerKey(org), providerKey(repo))
		return err
	})
}

// AdoptProviderRepos writes what a discovery run found, and answers how many rows were new. It only adds: it never
// deletes a row or un-hides one, so a run against an unplugged drive is harmless.
func (st *Store) AdoptProviderRepos(name string, found []ProviderRepo) (int, error) {
	p, err := st.Provider(name)
	if err != nil {
		return 0, err
	}
	added := 0
	err = st.guard(func() error {
		added = 0
		adopted := ts(st.now())
		for _, r := range found {
			org, repo := strings.TrimSpace(r.Org), strings.TrimSpace(r.Repo)
			if repo == "" {
				continue
			}
			res, err := st.db.Exec(`INSERT INTO provider_repo
				(provider, org, repo, org_key, repo_key, hidden, adopted_at, notes)
				VALUES (?,?,?,?,?,0,?,'')
				ON CONFLICT(provider, org_key, repo_key) DO NOTHING`,
				p.Name, org, repo, providerKey(org), providerKey(repo), adopted)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err == nil && n > 0 {
				added++
			}
		}
		return nil
	})
	return added, err
}

// ProviderOrgs is the distinct orgs under a provider, for the picker's datalist.
func (st *Store) ProviderOrgs(name string) ([]string, error) {
	repos, err := st.ProviderRepos(name)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range repos {
		if r.Org == "" || seen[providerKey(r.Org)] {
			continue
		}
		seen[providerKey(r.Org)] = true
		out = append(out, r.Org)
	}
	sort.Slice(out, func(i, j int) bool { return providerKey(out[i]) < providerKey(out[j]) })
	return out, nil
}

func knownForge(f string) bool {
	for _, v := range ProviderForges {
		if v == f {
			return true
		}
	}
	return false
}

func knownKind(k string) bool {
	for _, v := range ProviderKinds {
		if v == k {
			return true
		}
	}
	return false
}

// slashed is the house path form: forward slashes, no trailing one. A typed root has to compare equal to one read off
// the filesystem.
func slashed(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\\", "/")
	for len(s) > 1 && strings.HasSuffix(s, "/") && !strings.HasSuffix(s, ":/") {
		s = strings.TrimSuffix(s, "/")
	}
	return s
}
