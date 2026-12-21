//go:build integration

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/roomspec"
)

func TestWalkPackSkipsSecretLookingFiles(t *testing.T) {
	base := t.TempDir()
	put := func(rel, body string) {
		p := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("agents/a.md", "agent")
	put("agents/.env", "x")
	put("skills/s/SKILL.md", "skill")
	put("skills/s/.env", "SECRET=1")
	put("skills/s/deploy.pem", "key")
	put("skills/s/.ssh/config", "x")
	src := &roomspec.PackSource{Files: map[string][]byte{}}
	if err := walkPack(base, src); err != nil {
		t.Fatal(err)
	}
	if len(src.Files) != 2 || src.Files["agents/a.md"] == nil || src.Files["skills/s/SKILL.md"] == nil {
		t.Errorf("files = %v, want only agents/a.md and skills/s/SKILL.md", src.Files)
	}
	if len(src.Skipped) != 2 {
		t.Errorf("skipped = %v, want the skill's .env and .pem", src.Skipped)
	}
}

func TestWalkManifestReadsTheManifestFromTheRepoRootAndTheFilesItNames(t *testing.T) {
	base := t.TempDir()
	manifest := "runners:\n  claude:\n    memory: notes/global.md\n    files:\n      - {from: 'notes/*.md', to: n}\n    env: {NOTES: '{dir}/n'}\n"
	for rel, body := range map[string]string{"atrium-pack.yaml": manifest, "notes/global.md": "rules", "notes/h.md": "handoff", "notes/.env": "x", "notes/s.txt": "t", "agents/a.md": "agent"} {
		p := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := &roomspec.PackSource{Files: map[string][]byte{}}
	if err := walkPack(base, src); err != nil {
		t.Fatal(err)
	}
	if err := walkManifest(base, src); err != nil {
		t.Fatal(err)
	}
	if len(src.Files) != 1 || src.Manifest == nil || string(src.Extra["notes/global.md"]) != "rules" || string(src.Extra["notes/h.md"]) != "handoff" || len(src.Extra) != 2 {
		t.Errorf("files = %v, extra = %v", src.Files, src.Extra)
	}
}

func TestAPackWithNoManifestReadsAgentsAndSkillsOnly(t *testing.T) {
	base := t.TempDir()
	for rel, body := range map[string]string{"CLAUDE.global.md": "rules", "agents/a.md": "agent"} {
		p := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := &roomspec.PackSource{Files: map[string][]byte{}}
	if err := walkPack(base, src); err != nil {
		t.Fatal(err)
	}
	if err := walkManifest(base, src); err != nil {
		t.Fatal(err)
	}
	if len(src.Files) != 1 || src.Manifest != nil || len(src.Extra) != 0 {
		t.Errorf("files = %v", src.Files)
	}
}

func TestWalkManifestRefusesABadManifest(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "atrium-pack.yaml"), []byte("runners:\n  claude:\n    memory: ../x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := walkManifest(base, &roomspec.PackSource{Files: map[string][]byte{}}); err == nil || !strings.Contains(err.Error(), "atrium-pack.yaml") {
		t.Errorf("err = %v", err)
	}
}

// THE HUB'S LAYOUT WINS over the repo's atrium-pack.yaml, the repo's is used when the hub holds none, and a layout that
// breaks the rules is refused before any file is read.
func TestFetchWithUsesTheHubsLayoutOverTheReposFile(t *testing.T) {
	base := t.TempDir()
	for rel, body := range map[string]string{
		"atrium-pack.yaml": "runners:\n  claude:\n    memory: repo.md\n",
		"repo.md":          "from the repo file", "hub.md": "from the hub", "claude/agents/a.md": "agent",
	} {
		p := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		c := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + t.TempDir()}, args...)...)
		c.Dir = base
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	f := packFetcher{dir: base}
	src, err := f.FetchWith("o/p", "main", "claude", []byte("runners:\n  claude:\n    memory: hub.md\n"))
	if err != nil || src.Manifest.Runners["claude"].Memory != "hub.md" || string(src.Extra["hub.md"]) != "from the hub" || len(src.Extra) != 1 {
		t.Fatalf("hub layout: %+v %v", src, err)
	}
	if src, err = f.Fetch("o/p", "main", "claude"); err != nil || src.Manifest.Runners["claude"].Memory != "repo.md" || string(src.Extra["repo.md"]) != "from the repo file" {
		t.Fatalf("fallback: %+v %v", src, err)
	}
	if _, err = f.FetchWith("o/p", "main", "claude", []byte("runners:\n  claude:\n    memory: /etc/passwd\n")); err == nil {
		t.Fatal("an unsafe hub layout was used")
	}
}
