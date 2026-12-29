package roomspec

import (
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/packlayout"
)

func claudePack(commit string) *PackSource {
	s := packFiles()
	s.Commit = commit
	m, err := ParseManifest([]byte(testManifest))
	if err != nil {
		panic(err)
	}
	s.Manifest = m
	s.Extra = map[string][]byte{"notes/global.md": []byte("global rules"), "notes/git-handoff.md": []byte("handoff"), "notes/skip.txt": []byte("no")}
	return s
}

const testManifest = `runners:
  claude:
    memory: notes/global.md
    files:
      - from: notes/*.md
        to: extras/notes
    env:
      NOTES: "{dir}/extras"
`

func TestClaudePackInstallsCLAUDEmdAndPutsItBackWhenEdited(t *testing.T) {
	spec := mustSpec(t, Linux, linHead+"packs:\n  - runner: claude\n    repo: o/a\n  - runner: gemini\n    repo: o/a\n")
	m := NewMemFS(linHome, "localai")
	m.Dir("/srv/localai")
	ff := &fakeFetcher{src: claudePack("abcdef1234567890"), latest: "abcdef1234567890"}
	host := Host{FS: m, Env: m, Settings: &fakeSettings{vals: map[string]string{}}, Fetch: ff}
	a := adapterFor(t, Linux)

	lk := Apply(spec, a, host)
	wantStatus(t, lk, "claude-md", StatusOK)
	wantStatus(t, lk, "claude-env", StatusDone)
	if m.Text("/home/localai/.claude/CLAUDE.md") != "global rules" || m.Text("/home/localai/.claude/extras/notes/git-handoff.md") != "handoff" {
		t.Fatal("the pack's CLAUDE.md and the files it names are not on the room")
	}
	if m.Has("/home/localai/.gemini/CLAUDE.md") || m.Has("/home/localai/.gemini/extras/notes/git-handoff.md") {
		t.Error("only the claude pack carries CLAUDE.md")
	}
	rec := ReadRecord(m, "/home/localai/.claude")
	if rec.Files[ClaudeMDRel] != Sha([]byte("global rules")) {
		t.Errorf("the record does not hold CLAUDE.md's hash: %+v", rec.Files)
	}
	if !strings.Contains(m.Text("/home/localai/.claude/settings.json"), `"NOTES": "/home/localai/.claude/extras"`) {
		t.Errorf("settings.json: %s", m.Text("/home/localai/.claude/settings.json"))
	}
	if iss := ClaudeMDIssue(m, "/home/localai/.claude"); iss != "" {
		t.Errorf("a fresh install is flagged: %s", iss)
	}

	m.Put("/home/localai/.claude/CLAUDE.md", "edited by hand")
	if iss := ClaudeMDIssue(m, "/home/localai/.claude"); !strings.Contains(iss, "differs from the agent pack at abcdef123") {
		t.Errorf("an edited file is not flagged: %q", iss)
	}
	pl := Plan(spec, a, View{FS: m, Env: m, Settings: &fakeSettings{vals: map[string]string{}}, Latest: ff.Latest})
	if s := step(pl, "agent-pack"); s.Status != StatusWarn || !strings.Contains(s.Detail, "CLAUDE.md differs") {
		t.Errorf("the plan is %+v", s)
	}
	lk = Apply(spec, a, host)
	if d := step(lk, "agent-pack"); !strings.Contains(d.Detail, "edited here: CLAUDE.md") {
		t.Errorf("%+v", d)
	}
	if m.Text("/home/localai/.claude/CLAUDE.md") != "global rules" || ClaudeMDIssue(m, "/home/localai/.claude") != "" {
		t.Error("the edited CLAUDE.md was not put back")
	}

	if err := m.RemoveAll("/home/localai/.claude/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	if iss := ClaudeMDIssue(m, "/home/localai/.claude"); !strings.Contains(iss, "missing") {
		t.Errorf("a missing file is not flagged: %q", iss)
	}
}

func TestARepoWithNoManifestInstallsNoMemoryFileAndSaysSo(t *testing.T) {
	spec := mustSpec(t, Linux, linHead+"packs:\n  - runner: claude\n    repo: o/a\n")
	m := NewMemFS(linHome, "localai")
	m.Dir("/srv/localai")
	host := Host{FS: m, Env: m, Settings: &fakeSettings{vals: map[string]string{}}, Fetch: &fakeFetcher{src: packFiles()}}
	lk := Apply(spec, adapterFor(t, Linux), host)
	if s := step(lk, "claude-md"); s.Status != StatusSkip || !strings.Contains(s.Detail, "names no memory file") {
		t.Fatalf("%+v", s)
	}
	if m.Has("/home/localai/.claude/CLAUDE.md") || m.Has("/home/localai/.claude/settings.json") {
		t.Error("something was written for a repo with no manifest")
	}
	if iss := ClaudeMDIssue(m, "/home/localai/.claude"); iss != "" {
		t.Errorf("a pack with none is flagged: %q", iss)
	}
}

func TestAPackRecordedBeforeCLAUDEmdIsFlaggedAndInstalledAtTheSameCommit(t *testing.T) {
	spec := mustSpec(t, Linux, linHead+"packs:\n  - runner: claude\n    repo: o/a\n")
	m := NewMemFS(linHome, "localai")
	m.Dir("/srv/localai")
	old := packFiles()
	old.Commit = "abcdef1234567890"
	if _, err := adapterFor(t, Linux).InstallPack(m, "/home/localai/.claude", old, nil, true); err != nil {
		t.Fatal(err)
	}
	// that install was by a build that knew no CLAUDE.md: its record has neither the file nor the none flag
	if iss := ClaudeMDIssue(m, "/home/localai/.claude"); !strings.Contains(iss, "missing") {
		t.Fatalf("an old record with no CLAUDE.md is not flagged: %q", iss)
	}
	ff := &fakeFetcher{src: claudePack("abcdef1234567890"), latest: "abcdef1234567890"}
	pl := Plan(spec, adapterFor(t, Linux), View{FS: m, Env: m, Settings: &fakeSettings{vals: map[string]string{}}, Latest: ff.Latest})
	if s := step(pl, "agent-pack"); s.Status != StatusWarn {
		t.Fatalf("the plan calls it current: %+v", s)
	}
	Apply(spec, adapterFor(t, Linux), Host{FS: m, Env: m, Settings: &fakeSettings{vals: map[string]string{}}, Fetch: ff})
	if m.Text("/home/localai/.claude/CLAUDE.md") != "global rules" || ClaudeMDIssue(m, "/home/localai/.claude") != "" {
		t.Error("the pack at the same commit did not bring CLAUDE.md")
	}
}

func TestSetSettingsEnvKeepsWhatIsThereAndNeverOverridesTheOperator(t *testing.T) {
	m := NewMemFS(linHome, "localai")
	p := "/home/localai/.claude/settings.json"
	m.Put(p, `{"model":"opus","env":{"A":"1"}}`)
	changed, note, err := SetSettingsEnv(m, p, "DOTFILES", "/d")
	if err != nil || !changed || note != "" {
		t.Fatalf("%v %v %q", changed, err, note)
	}
	got := m.Text(p)
	for _, w := range []string{`"model": "opus"`, `"A": "1"`, `"DOTFILES": "/d"`} {
		if !strings.Contains(got, w) {
			t.Errorf("%s is not in %s", w, got)
		}
	}
	if m.Text(p+".atrium.bak") != `{"model":"opus","env":{"A":"1"}}` {
		t.Error("the file was not backed up first")
	}
	if changed, note, _ = SetSettingsEnv(m, p, "DOTFILES", "/d"); changed || note != "" {
		t.Errorf("a second run changed %v %q", changed, note)
	}
	if changed, note, _ = SetSettingsEnv(m, p, "DOTFILES", "/other"); changed || !strings.Contains(note, "already set") {
		t.Errorf("the operator's value was not kept: %v %q", changed, note)
	}
	m.Put(p, `not json`)
	if changed, note, _ = SetSettingsEnv(m, p, "DOTFILES", "/d"); changed || note == "" || m.Text(p) != "not json" {
		t.Errorf("a file that cannot be read was touched: %v %q", changed, note)
	}
}

func TestManifestMemoryFileIsNotCopiedAgainByAWildcard(t *testing.T) {
	spec := mustSpec(t, Linux, linHead+"packs:\n  - runner: claude\n    repo: o/a\n")
	m := NewMemFS(linHome, "localai")
	m.Dir("/srv/localai")
	Apply(spec, adapterFor(t, Linux), Host{FS: m, Env: m, Settings: &fakeSettings{vals: map[string]string{}}, Fetch: &fakeFetcher{src: claudePack("abc")}})
	if m.Has("/home/localai/.claude/extras/notes/global.md") || m.Has("/home/localai/.claude/extras/notes/skip.txt") {
		t.Error("the memory file or a file the wildcard does not match was copied")
	}
}

func TestManifestRefusesPathsOutsideTheRunnersFolder(t *testing.T) {
	for name, y := range map[string]string{
		"memory climbs":   "runners:\n  claude:\n    memory: ../x.md\n",
		"memory absolute": "runners:\n  claude:\n    memory: /etc/x.md\n",
		"to climbs":       "runners:\n  claude:\n    files:\n      - {from: a.md, to: ../a.md}\n",
		"to absolute":     "runners:\n  claude:\n    files:\n      - {from: a.md, to: /tmp/a.md}\n",
		"to drive":        "runners:\n  claude:\n    files:\n      - {from: a.md, to: 'C:/a.md'}\n",
		"to backslash":    "runners:\n  claude:\n    files:\n      - {from: a.md, to: 'x\\\\a.md'}\n",
		"to the record":   "runners:\n  claude:\n    files:\n      - {from: a.md, to: atrium-agent-pack.json}\n",
		"from climbs":     "runners:\n  claude:\n    files:\n      - {from: ../a.md, to: a.md}\n",
		"wild folder":     "runners:\n  claude:\n    files:\n      - {from: '*/a.md', to: a}\n",
		"bad env name":    "runners:\n  claude:\n    env:\n      'A B': x\n",
		"unknown key":     "runners:\n  claude:\n    mem: a.md\n",
	} {
		if _, err := ParseManifest([]byte(y)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ParseManifest([]byte(testManifest)); err != nil {
		t.Errorf("the good manifest: %v", err)
	}
	if m, err := ParseManifest([]byte("")); err != nil || m == nil {
		t.Errorf("an empty manifest: %v", err)
	}
}

func TestManifestMemoryAndEnvAreIgnoredForARunnerWithNoMemory(t *testing.T) {
	m, err := ParseManifest([]byte("runners:\n  gemini:\n    memory: notes/global.md\n    env: {A: b}\n    files:\n      - {from: notes/git-handoff.md, to: n/h.md}\n"))
	if err != nil {
		t.Fatal(err)
	}
	src := claudePack("abc")
	src.Manifest = m
	out, err := forRunner(src, "gemini", packlayout.Layout{Dir: "/g", Agents: true, Skills: true})
	if err != nil {
		t.Fatal(err)
	}
	if out.Env != nil || out.Files[ClaudeMDRel] != nil || string(out.Files["n/h.md"]) != "handoff" || len(out.Ignored) != 2 {
		t.Errorf("%+v", out)
	}
}
