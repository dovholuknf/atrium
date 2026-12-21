package roomspec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ManifestFile is the file at the root of a pack that says where the pack's files go. A pack without one installs agents and
// skills only.
const ManifestFile = "atrium-pack.yaml"

var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Manifest is atrium-pack.yaml: per runner, the memory file, the other files and the env of the runner's settings. Atrium
// names none of them, the pack does.
type Manifest struct {
	Runners map[string]RunnerManifest `yaml:"runners"`
}

// RunnerManifest is one runner's part. Memory and Env apply to a runner whose layout has Memory (claude).
type RunnerManifest struct {
	// Memory is the pack's file that becomes the runner's memory file (CLAUDE.md).
	Memory string `yaml:"memory"`
	// Files are copied under the runner's folder.
	Files []ManifestCopy `yaml:"files"`
	// Env is set in the env block of the runner's settings.json. {dir} in a value is the runner's folder.
	Env map[string]string `yaml:"env"`
}

// ManifestCopy puts From at To. A From with a wildcard in its last segment (claude/*.md) matches the files of one folder and To
// is then the folder they go into.
type ManifestCopy struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

// IsGlob is whether From names many files.
func (c ManifestCopy) IsGlob() bool { return strings.ContainsAny(c.From, "*?[") }

// MaxManifest is the most text a manifest the hub holds may be.
const MaxManifest = 16 << 10

// CheckManifestText is why the text cannot be a manifest, nil when it can: the rules of the file, and a size.
func CheckManifestText(s string) error {
	if len(s) > MaxManifest {
		return fmt.Errorf("the manifest is over %d bytes", MaxManifest)
	}
	_, err := ParseManifest([]byte(s))
	return err
}

// ParseManifest reads and checks a manifest. A path that is absolute, climbs, or holds a backslash or a drive is refused, so
// nothing lands outside the runner's folder.
func ParseManifest(b []byte) (*Manifest, error) {
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(b, []byte(bom))))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	for runner, rm := range m.Runners {
		if err := rm.check(); err != nil {
			return nil, fmt.Errorf("%s: runner %s: %w", ManifestFile, runner, err)
		}
	}
	return &m, nil
}

func (rm RunnerManifest) check() error {
	if rm.Memory != "" {
		if unsafeRel(rm.Memory) || strings.ContainsAny(rm.Memory, "*?[") {
			return fmt.Errorf("memory %q is not a path inside the pack", rm.Memory)
		}
	}
	for _, c := range rm.Files {
		dir, name := path.Split(c.From)
		if c.From == "" || unsafeRel(c.From) || strings.ContainsAny(dir, "*?[") || name == "" {
			return fmt.Errorf("from %q is not a path inside the pack, with a wildcard only in its last part", c.From)
		}
		if unsafeRel(c.To) || c.To == RecordFile {
			return fmt.Errorf("to %q is not a path inside the runner's folder", c.To)
		}
		if c.IsGlob() {
			if _, err := path.Match(name, ""); err != nil {
				return fmt.Errorf("from %q: %w", c.From, err)
			}
		}
	}
	for k := range rm.Env {
		if !envNameRE.MatchString(k) {
			return fmt.Errorf("env name %q is not a variable name", k)
		}
	}
	return nil
}

// Sources are the pack paths a manifest reads for every runner: the files and the wildcard patterns. A fetcher reads these.
func (m *Manifest) Sources() []string {
	seen := map[string]bool{}
	for _, rm := range m.Runners {
		if rm.Memory != "" {
			seen[rm.Memory] = true
		}
		for _, c := range rm.Files {
			seen[c.From] = true
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// resolve is what a manifest gives one runner: its files by destination, its env with {dir} filled in, and what it ignored
// because the runner has no such thing. extra holds the pack's files by their path in the pack.
func (m *Manifest) resolve(runner, dir string, memory bool, extra map[string][]byte) (files map[string][]byte, env map[string]string, ignored []string) {
	files = map[string][]byte{}
	rm, ok := m.Runners[runner]
	if !ok {
		return files, nil, nil
	}
	if rm.Memory != "" {
		if b, ok := extra[rm.Memory]; ok && memory {
			files[ClaudeMDRel] = b
		} else if !memory {
			ignored = append(ignored, "memory")
		}
	}
	for _, c := range rm.Files {
		if !c.IsGlob() {
			if b, ok := extra[c.From]; ok {
				files[c.To] = b
			}
			continue
		}
		for src, b := range extra {
			if src == rm.Memory || path.Dir(src) != path.Dir(c.From) {
				continue
			}
			if ok, _ := path.Match(path.Base(c.From), path.Base(src)); ok {
				files[c.To+"/"+path.Base(src)] = b
			}
		}
	}
	if len(rm.Env) > 0 && !memory {
		ignored = append(ignored, "env")
	} else if len(rm.Env) > 0 {
		env = map[string]string{}
		for k, v := range rm.Env {
			env[k] = strings.ReplaceAll(v, "{dir}", dir)
		}
	}
	return files, env, ignored
}
