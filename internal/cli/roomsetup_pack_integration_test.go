//go:build integration

package cli

import (
	"os"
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
