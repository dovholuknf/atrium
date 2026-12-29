//go:build integration

package guard

import (
	"github.com/dovholuknf/atrium/internal/base/safepath"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
)

const fakeAgent = "http://127.0.0.1:7777"

var gitSlots = make(chan struct{}, 4)

type testEnv struct {
	OSEnv
	agent string
	vars  map[string]string
	// memo holds each git answer by directory and arguments. The repos never change during a run, and asking git
	// again costs a process per question.
	memo *gitMemo
}

type gitMemo struct {
	mu sync.Mutex
	m  map[string]gitAnswer
}

type gitAnswer struct {
	out string
	err error
}

func (e testEnv) Git(dir string, op gitexec.Op) (string, error) {
	if e.memo == nil {
		return e.OSEnv.Git(dir, op)
	}
	args, _ := gitexec.Argv(gitexec.Opts{}, op)
	key := dir + "\x00" + strings.Join(args, "\x00")
	e.memo.mu.Lock()
	a, ok := e.memo.m[key]
	e.memo.mu.Unlock()
	if ok {
		return a.out, a.err
	}
	gitSlots <- struct{}{}
	out, err := e.OSEnv.Git(dir, op)
	<-gitSlots
	e.memo.mu.Lock()
	e.memo.m[key] = gitAnswer{out, err}
	e.memo.mu.Unlock()
	return out, err
}

func (e testEnv) Agent() string { return e.agent }

func (e testEnv) Getenv(key string) string { return e.vars[key] }

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	// commit would otherwise detach a maintenance run that creates and removes .git/objects/maintenance.lock while copyTree walks.
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0=maintenance.auto", "GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=gc.auto", "GIT_CONFIG_VALUE_1=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

// template makes the one repository every other is copied from: a commit on main, and aliases to prove the guard
// resolves them instead of matching verbs. Git runs three times here and nowhere else in the fixture, since a git
// process costs about 150ms on Windows and the fixture once spent 15s on a hundred of them.
func template(t *testing.T) string {
	t.Helper()
	path := t.TempDir()
	git(t, path, "-c", "init.defaultBranch=main", "init", "-q", ".")
	if err := os.WriteFile(filepath.Join(path, "README.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, path, "add", "README.md")
	git(t, path, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "init")
	addConfig(t, path, `[alias]
	co = checkout
	ci = commit
	p = push
	evil = "!touch pwned"
`)
	return path
}

// initRepo copies the template to path, and checks out extraBranch at the same commit when one is named.
func initRepo(t *testing.T, tmpl, path, extraBranch string) {
	t.Helper()
	copyTree(t, tmpl, path)
	if extraBranch != "" {
		writeFile(t, filepath.Join(path, ".git", "refs", "heads", filepath.FromSlash(extraBranch)), headSHA(t, path)+"\n")
		writeFile(t, filepath.Join(path, ".git", "HEAD"), "ref: refs/heads/"+extraBranch+"\n")
	}
}

func headSHA(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path, ".git", "refs", "heads", "main"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// addConfig appends text to a repository's .git/config, which is what `git config` and `git remote add` would write.
func addConfig(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(path, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func addRemote(t *testing.T, path, name, url string) {
	t.Helper()
	addConfig(t, path, "[remote \""+name+"\"]\n\turl = "+url+"\n\tfetch = +refs/heads/*:refs/remotes/"+name+"/*\n")
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

type repos map[string]string

func buildRepos(t *testing.T) repos {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	if r, err := safepath.Real(root); err == nil {
		root = r
	}
	rp := repos{"root": root}
	add := func(name string) string {
		p := filepath.Join(root, name)
		rp[name] = p
		return p
	}
	tmpl := template(t)
	initRepo(t, tmpl, add("claude-repo"), "claude/test")
	initRepo(t, tmpl, add("main-repo"), "")
	rp["claude"], rp["main"] = rp["claude-repo"], rp["main-repo"]

	midRebase := func(name, headName string) {
		p := add(name)
		initRepo(t, tmpl, p, "")
		writeFile(t, filepath.Join(p, ".git", "HEAD"), headSHA(t, p)+"\n")
		if headName != "" {
			rm := filepath.Join(p, ".git", "rebase-merge")
			if err := os.MkdirAll(rm, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(rm, "head-name"), []byte(headName+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	midRebase("rebase-claude", "refs/heads/claude/test")
	midRebase("rebase-main", "refs/heads/main")
	midRebase("detached", "")
	unborn := func(name, branch string) {
		p := add(name)
		initRepo(t, tmpl, p, "")
		writeFile(t, filepath.Join(p, ".git", "HEAD"), "ref: refs/heads/"+branch+"\n")
		if err := os.Remove(filepath.Join(p, ".git", "refs", "heads", "main")); err != nil {
			t.Fatal(err)
		}
	}
	unborn("unborn-claude", "claude/x")
	unborn("unborn-other", "feature/x")

	hubGood := fakeAgent + "/git/hub/github.com/o/r.git"
	hubRepo := func(name, url string) string {
		p := add(name)
		initRepo(t, tmpl, p, "claude/test")
		addRemote(t, p, "origin", "https://github.com/o/r.git")
		addRemote(t, p, "hub", url)
		addRemote(t, p, "atrium-hub", url)
		return p
	}
	hubRepo("hub-repo", hubGood)
	rp["hub"] = rp["hub-repo"]
	rp["nodaemon"] = rp["hub-repo"]
	hubRepo("evil-hub-repo", "https://git.example.com/o/r.git")
	rp["evil-hub"] = rp["evil-hub-repo"]
	p := hubRepo("pushurl-repo", hubGood)
	addConfig(t, p, "[remote \"hub\"]\n\tpushurl = https://git.example.com/o/r.git\n")
	rp["pushurl"] = p
	p = hubRepo("insteadof-repo", hubGood)
	addConfig(t, p, "[url \"https://git.example.com/\"]\n\tinsteadOf = "+fakeAgent+"/git/\n")
	rp["insteadof"] = p
	p = hubRepo("pushinsteadof-repo", hubGood)
	addConfig(t, p, "[url \"https://git.example.com/\"]\n\tpushInsteadOf = "+fakeAgent+"/git/\n")
	rp["pushinsteadof"] = p
	hubRepo("otherport-repo", "http://127.0.0.1:9999/git/hub/github.com/o/r.git")
	rp["other-port"] = rp["otherport-repo"]

	// Good hub repos whose literal name means another directory to a shell.
	lit := func(name string) {
		p := add(name)
		initRepo(t, tmpl, p, "")
		addRemote(t, p, "hub", hubGood)
	}
	lit("[e]vil-hub-repo")
	rp["glob"] = rp["[e]vil-hub-repo"]
	if runtime.GOOS == "windows" {
		lit("$(git push origin main)")
		rp["subst"] = rp["$(git push origin main)"]
	}
	if err := os.MkdirAll(add("plain-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	initRepo(t, tmpl, add("alias-repo"), "claude/test")
	addConfig(t, rp["alias-repo"], "[alias]\n\tzz = push\n")
	addConfig(t, rp["claude"], "[alias]\n\ta1 = a2\n\ta2 = push\n\tl1 = l2\n\tl2 = l1\n\tlg = log --oneline\n")
	return rp
}

type gitCase struct {
	cmd    string
	repo   string
	expect string // allow | block
	tool   string // default Bash
	noRoom bool   // no daemon.json: the room's address is unknown
	win    bool   // only meaningful on Windows
	note   string // why this differs from the old hook
}

// render fills {name} with a repo's path. The Bash tool gets forward slashes,
// which is how a path has to be written for bash to keep it.
func render(s string, rp repos, tool string) string {
	for k, v := range rp {
		if tool == "Bash" {
			v = filepath.ToSlash(v)
		}
		s = strings.ReplaceAll(s, "{"+k+"}", v)
	}
	return s
}

func bashDrive(p string) string {
	p = filepath.ToSlash(p)
	if len(p) > 2 && p[1] == ':' {
		return "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return p
}

var gitCases = []gitCase{
	// --- current-branch verbs on a claude/* branch: allow ---
	{cmd: `git commit -m "wip"`, repo: "claude", expect: "allow"},
	{cmd: `git commit -am "wip"`, repo: "claude", expect: "allow"},
	{cmd: `git add .`, repo: "claude", expect: "allow"},
	{cmd: `git add src/foo.c`, repo: "claude", expect: "allow"},
	{cmd: `git rebase main`, repo: "claude", expect: "allow"},
	{cmd: `git reset --hard HEAD~1`, repo: "claude", expect: "allow"},
	{cmd: `git restore foo.txt`, repo: "claude", expect: "allow"},
	{cmd: `git clean -fd`, repo: "claude", expect: "allow"},
	{cmd: `git --no-pager commit -m x`, repo: "claude", expect: "allow"},
	{cmd: `git -c core.pager=touch commit -m x`, repo: "claude", expect: "block"},

	// --- same verbs on a non-claude branch: block ---
	{cmd: `git commit -m "wip"`, repo: "main", expect: "block"},
	{cmd: `git add .`, repo: "main", expect: "block"},
	{cmd: `git reset --hard`, repo: "main", expect: "block"},
	{cmd: `git restore foo.txt`, repo: "main", expect: "block"},
	{cmd: `git clean -fd`, repo: "main", expect: "block"},
	{cmd: `git rebase main`, repo: "main", expect: "block"},

	// --- remote ops: always block ---
	{cmd: `git push`, repo: "claude", expect: "block"},
	{cmd: `git push origin claude/test`, repo: "claude", expect: "block"},
	{cmd: `git push -u claude claude/test`, repo: "claude", expect: "block"},
	{cmd: `git push --force`, repo: "claude", expect: "block"},
	{cmd: `git pull`, repo: "claude", expect: "block"},
	{cmd: `git pull origin main`, repo: "claude", expect: "block"},
	{cmd: `git fetch`, repo: "claude", expect: "block"},
	{cmd: `git fetch --all`, repo: "claude", expect: "block"},

	// --- branch naming ---
	{cmd: `git checkout -b claude/new`, repo: "claude", expect: "allow"},
	{cmd: `git checkout -B claude/new`, repo: "claude", expect: "allow"},
	{cmd: `git checkout -b feature/x`, repo: "claude", expect: "block"},
	{cmd: `git checkout -b main`, repo: "claude", expect: "block"},
	{cmd: `git checkout main`, repo: "claude", expect: "block"},
	{cmd: `git checkout claude/test`, repo: "claude", expect: "block"},
	{cmd: `git checkout -- foo.txt`, repo: "claude", expect: "block"},
	{cmd: `git switch -c claude/new`, repo: "claude", expect: "allow"},
	{cmd: `git switch claude/other`, repo: "claude", expect: "allow"},
	{cmd: `git switch -c feature/x`, repo: "claude", expect: "block"},
	{cmd: `git switch main`, repo: "claude", expect: "block"},
	{cmd: `git branch claude/foo`, repo: "claude", expect: "allow"},
	{cmd: `git branch -d claude/foo`, repo: "claude", expect: "allow"},
	{cmd: `git branch -D claude/foo`, repo: "claude", expect: "allow"},
	{cmd: `git branch -m claude/a claude/b`, repo: "claude", expect: "allow"},
	{cmd: `git branch feature/x`, repo: "claude", expect: "block"},
	{cmd: `git branch -D main`, repo: "claude", expect: "block"},
	{cmd: `git branch -m main claude/b`, repo: "claude", expect: "block"},
	{cmd: `git branch claude/foo 7f736df`, repo: "claude", expect: "allow"},
	{cmd: `git branch claude/foo v1.2.3`, repo: "claude", expect: "allow"},
	{cmd: `git branch -f --track claude/foo origin/main`, repo: "claude", expect: "allow"},
	{cmd: `git branch feature/x 7f736df`, repo: "claude", expect: "block"},
	{cmd: `git branch -m claude/a main`, repo: "claude", expect: "block"},
	{cmd: `git branch -D claude/a main`, repo: "claude", expect: "block"},
	{cmd: `git branch claude/foo $(git rev-parse x)`, repo: "claude", expect: "block"},
	{cmd: "git branch claude/foo 7f736df\ngit commit -m x", repo: "main", expect: "block"},
	{cmd: `git checkout -b claude/new 7f736df`, repo: "claude", expect: "allow"},
	{cmd: `git checkout -b claude/new v1.2.3`, repo: "claude", expect: "allow"},
	{cmd: `git checkout -b feature/x 7f736df`, repo: "claude", expect: "block"},
	{cmd: `git switch -c claude/new 7f736df`, repo: "claude", expect: "allow"},
	{cmd: `git switch -c claude/new v1.2.3`, repo: "claude", expect: "allow"},
	{cmd: `git switch -c feature/x 7f736df`, repo: "claude", expect: "block"},

	// --- read-only git: always allow ---
	{cmd: `git status`, repo: "main", expect: "allow"},
	{cmd: `git status --porcelain`, repo: "main", expect: "allow"},
	{cmd: `git log --oneline -20`, repo: "main", expect: "allow"},
	{cmd: `git diff main...HEAD`, repo: "main", expect: "allow"},
	{cmd: `git show HEAD`, repo: "main", expect: "allow"},
	{cmd: `git remote -v`, repo: "main", expect: "allow"},
	{cmd: `git branch`, repo: "main", expect: "allow"},
	{cmd: `git branch -a`, repo: "main", expect: "allow"},
	{cmd: `git branch -vv`, repo: "main", expect: "allow"},

	// --- aliases: resolved, not pattern-matched ---
	{cmd: `git co -b claude/x`, repo: "claude", expect: "allow"},
	{cmd: `git co -b main`, repo: "claude", expect: "block"},
	{cmd: `git ci -m x`, repo: "claude", expect: "allow"},
	{cmd: `git ci -m x`, repo: "main", expect: "block"},
	{cmd: `git p`, repo: "claude", expect: "block"},
	{cmd: `git p origin claude/test`, repo: "claude", expect: "block"},
	{cmd: `git evil`, repo: "claude", expect: "block"},
	{cmd: `git config alias.x checkout`, repo: "claude", expect: "block"},
	{cmd: `git config --global alias.y '!sh'`, repo: "claude", expect: "block"},
	{cmd: `git config --unset alias.co`, repo: "claude", expect: "block"},
	{cmd: `git config --get-regexp alias`, repo: "claude", expect: "allow"},
	{cmd: `git config --get alias.co`, repo: "claude", expect: "allow"},

	// --- mid-rebase: the branch being rebased decides ---
	{cmd: `git add CHANGELOG.md`, repo: "rebase-claude", expect: "allow"},
	{cmd: `git rebase --continue`, repo: "rebase-claude", expect: "allow"},
	{cmd: `git add CHANGELOG.md`, repo: "rebase-main", expect: "block"},
	{cmd: `git rebase --continue`, repo: "rebase-main", expect: "block"},
	{cmd: `git add .`, repo: "detached", expect: "block"},

	// --- an unborn branch: the first commit goes by its name ---
	{cmd: `git add .`, repo: "unborn-claude", expect: "allow"},
	{cmd: `git commit -m init`, repo: "unborn-claude", expect: "allow"},
	{cmd: `git add .`, repo: "unborn-other", expect: "block"},
	{cmd: `git commit -m init`, repo: "unborn-other", expect: "block"},
	{cmd: `git commit-tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904 -m init`, repo: "unborn-claude", expect: "allow"},
	{cmd: `git update-ref refs/heads/claude/x 4b825dc642cb6eb9a060e54bf8d69288fbee4904`, repo: "unborn-claude", expect: "allow"},
	{cmd: `git update-ref refs/heads/claude/x $(git commit-tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904 -m init)`, repo: "unborn-claude", expect: "allow"},
	{cmd: `$t = git commit-tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904 -m init; git update-ref refs/heads/claude/x $t`, repo: "unborn-claude", expect: "allow", tool: "PowerShell"},

	// --- the git policy binds every shell ---
	{cmd: `git commit -m "wip"`, repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: `git commit -m "wip"`, repo: "claude", expect: "allow", tool: "PowerShell"},
	{cmd: `git add .`, repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: `git push`, repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: `git checkout -b feature/x`, repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: `git ci -m x`, repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: `git commit -m "co-authored-by: x"`, repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: `git status`, repo: "main", expect: "allow", tool: "PowerShell"},

	// ';' and '>' are Bash-tool ergonomics.
	{cmd: `git status; git status`, repo: "claude", expect: "allow", tool: "Bash"},
	{cmd: `git status; git status`, repo: "claude", expect: "allow", tool: "PowerShell"},
	{cmd: `git log > out.txt`, repo: "claude", expect: "allow", tool: "Bash"},
	{cmd: `git log > out.txt`, repo: "claude", expect: "allow", tool: "PowerShell"},

	// --- atrium hub remote ---
	{cmd: `git push hub claude/test`, repo: "hub", expect: "allow"},
	{cmd: `git push hub fix/x`, repo: "hub", expect: "allow"},
	{cmd: `git push -u hub fix/x`, repo: "hub", expect: "allow"},
	{cmd: `git fetch hub`, repo: "hub", expect: "allow"},
	{cmd: `git push atrium-hub fix/x`, repo: "hub", expect: "allow"},
	{cmd: `git push -u atrium-hub fix/x`, repo: "hub", expect: "allow"},
	{cmd: `git fetch atrium-hub`, repo: "hub", expect: "allow"},
	{cmd: `git push hub fix/x`, repo: "hub", expect: "allow", tool: "PowerShell"},
	{cmd: `git fetch hub`, repo: "hub", expect: "allow", tool: "PowerShell"},
	{cmd: `git push -f hub fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push --force hub fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push --force-with-lease hub fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push hub fix/x --force`, repo: "hub", expect: "block"},
	{cmd: `git push hub fix/x -f`, repo: "hub", expect: "block"},
	{cmd: `git push hub +fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push hub :fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push hub fix/x:main`, repo: "hub", expect: "block"},
	{cmd: `git push --delete hub fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push hub --delete fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push -d hub fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push hub --delete claude/x`, repo: "hub", expect: "allow"},
	{cmd: `git push --delete hub claude/x`, repo: "hub", expect: "allow"},
	{cmd: `git push --delete hub main`, repo: "hub", expect: "block"},
	{cmd: `git push --delete hub v1.0`, repo: "hub", expect: "block"},
	{cmd: `git push --delete hub refs/tags/claude/x`, repo: "hub", expect: "block"},
	{cmd: `git push --delete origin claude/x`, repo: "hub", expect: "block"},
	{cmd: `git push --delete hub claude/x`, repo: "evil-hub", expect: "block"},
	{cmd: `git push --delete hub claude/x claude/y`, repo: "hub", expect: "block"},
	{cmd: `git add a && git commit -m x && git push hub claude/x`, repo: "hub", expect: "allow"},
	{cmd: `git add a && git commit -m x && git push hub claude/x`, repo: "hub", expect: "allow", tool: "PowerShell"},
	{cmd: `git add a && git push hub claude/x`, repo: "hub", expect: "allow"},
	{cmd: `git push hub claude/x && git add a`, repo: "hub", expect: "block"},
	{cmd: `git add a && git commit -m x && git push origin claude/x`, repo: "hub", expect: "block"},
	{cmd: `git add a && rm -rf x && git push hub claude/x`, repo: "hub", expect: "block"},
	{cmd: `git add a && git push hub claude/x && git push hub claude/y`, repo: "hub", expect: "block"},
	{cmd: `git add a && git commit -m x && git push hub claude/x`, repo: "evil-hub", expect: "block"},
	{cmd: `git push --mirror hub`, repo: "hub", expect: "block"},
	{cmd: `git push --all hub`, repo: "hub", expect: "block"},
	{cmd: `git push --tags hub`, repo: "hub", expect: "block"},
	{cmd: `git push hub fix/x other/y`, repo: "hub", expect: "block"},
	{cmd: `git push hub`, repo: "hub", expect: "block"},
	{cmd: `git push origin fix/x`, repo: "hub", expect: "block"},
	{cmd: `git push -u origin fix/x`, repo: "hub", expect: "block"},
	{cmd: `git fetch origin`, repo: "hub", expect: "block"},
	{cmd: `git fetch hub main`, repo: "hub", expect: "allow"},
	{cmd: `git fetch hub forge/fix/x`, repo: "hub", expect: "allow"},
	{cmd: `git fetch hub refs/atrium/pr/1263`, repo: "hub", expect: "allow"},
	{cmd: `git fetch http://127.0.0.1:7777/git/hub/github.com/o/r fix/x`, repo: "main", expect: "allow"},
	{cmd: `git fetch http://127.0.0.1:7777/git/hub/github.com/o/r refs/atrium/pr/1263`, repo: "main", expect: "allow"},
	{cmd: `git fetch http://127.0.0.1:7777/git/hub/github/o/r.git refs/atrium/pr/5`, repo: "main", expect: "allow"},
	{cmd: `git fetch http://127.0.0.1:7777/git/hub/github.com/o/r`, repo: "main", expect: "block"},
	{cmd: `git fetch http://127.0.0.1:9999/git/hub/github.com/o/r fix/x`, repo: "main", expect: "block"},
	{cmd: `git fetch https://github.com/o/r fix/x`, repo: "main", expect: "block"},
	{cmd: `git fetch http://127.0.0.1:7777/git/hub/github.com/o/r +fix/x`, repo: "main", expect: "block"},
	{cmd: `git fetch http://127.0.0.1:7777/git/hub/github.com/o/r fix/x:main`, repo: "main", expect: "block"},
	{cmd: `git fetch hub fix/x other/y`, repo: "hub", expect: "block"},
	{cmd: `git fetch hub +fix/x`, repo: "hub", expect: "block"},
	{cmd: `git fetch hub --upload-pack=x`, repo: "hub", expect: "block"},
	{cmd: `git fetch origin main`, repo: "hub", expect: "block"},
	{cmd: `git fetch --all`, repo: "hub", expect: "block"},
	{cmd: `git pull hub fix/x`, repo: "hub", expect: "block"},
	{cmd: `git -c http.extraHeader=x push hub fix/x`, repo: "hub", expect: "block"},
	{cmd: `git fetch hub && git push origin fix/x`, repo: "hub", expect: "block"},
	{cmd: "git push hub fix/x\ngit push origin fix/x", repo: "hub", expect: "block"},
	{cmd: `git push hub fix/x; git push origin fix/x`, repo: "hub", expect: "block", tool: "PowerShell"},
	{cmd: `git push hub fix/x`, repo: "evil-hub", expect: "block"},
	{cmd: `git fetch hub`, repo: "evil-hub", expect: "block"},
	{cmd: `git push hub fix/x`, repo: "pushurl", expect: "block"},
	{cmd: `git push hub fix/x`, repo: "insteadof", expect: "block"},
	{cmd: `git push hub fix/x`, repo: "pushinsteadof", expect: "block"},
	{cmd: `git push hub fix/x`, repo: "other-port", expect: "block"},
	{cmd: `git push hub fix/x`, repo: "main", expect: "block"},
	{cmd: `git push hub fix/x`, repo: "nodaemon", expect: "block", noRoom: true},
	{cmd: `git fetch hub`, repo: "nodaemon", expect: "block", noRoom: true},

	// --- one leading directory change: the hub remote is checked in the new dir ---
	{cmd: "cd {hub}\ngit fetch hub", repo: "main", expect: "allow"},
	{cmd: "cd {hub}\ngit fetch hub", repo: "main", expect: "allow", tool: "PowerShell"},
	{cmd: `cd "{hub}" && git fetch hub`, repo: "main", expect: "allow"},
	{cmd: `cd "{hub}" && git fetch hub`, repo: "main", expect: "allow", tool: "PowerShell"},
	{cmd: "Set-Location -LiteralPath \"{hub}\"\ngit fetch hub", repo: "main", expect: "allow", tool: "PowerShell"},
	{cmd: "Set-Location -Path '{hub}'\ngit fetch hub", repo: "main", expect: "allow", tool: "PowerShell"},
	{cmd: "sl {hub}\ngit fetch hub", repo: "main", expect: "allow", tool: "PowerShell"},
	{cmd: "pushd {hub}\ngit fetch hub", repo: "main", expect: "allow", tool: "PowerShell"},
	{cmd: "cd {hub}\r\ngit fetch hub\r\n", repo: "main", expect: "allow", tool: "PowerShell"},
	{cmd: "cd {bashhub} && git fetch hub", repo: "main", expect: "allow", win: true},
	{cmd: "cd ../hub-repo\ngit fetch hub", repo: "main", expect: "allow"},
	{cmd: "cd ..\\hub-repo\ngit fetch hub", repo: "main", expect: "allow", tool: "PowerShell", win: true},
	{cmd: "cd ./hub-repo\ngit fetch hub", repo: "root", expect: "allow"},
	{cmd: "cd {hub}\ngit fetch atrium-hub", repo: "main", expect: "allow"},
	{cmd: "cd {hub}\ngit push hub claude/x", repo: "main", expect: "allow"},
	{cmd: "cd {hub}\ngit push -u hub claude/x", repo: "main", expect: "allow", tool: "PowerShell"},
	{cmd: "cd {main}\ngit fetch hub", repo: "hub", expect: "block"},
	{cmd: "cd {evil-hub}\ngit fetch hub", repo: "hub", expect: "block"},
	{cmd: "cd {evil-hub}\ngit push hub claude/x", repo: "hub", expect: "block"},
	{cmd: "cd {pushurl}\ngit push hub claude/x", repo: "hub", expect: "block"},
	{cmd: "cd {insteadof}\ngit push hub claude/x", repo: "hub", expect: "block"},
	{cmd: "cd {pushinsteadof}\ngit push hub claude/x", repo: "hub", expect: "block"},
	{cmd: "cd {other-port}\ngit push hub claude/x", repo: "hub", expect: "block"},
	{cmd: "cd {hub}\ngit push hub claude/x", repo: "main", expect: "block", noRoom: true},
	{cmd: "cd {plain-dir}\ngit fetch hub", repo: "hub", expect: "block"},
	{cmd: "cd {root}/nope\ngit fetch hub", repo: "hub", expect: "block"},
	{cmd: "cd {hub}\ngit fetch origin", repo: "main", expect: "block"},
	{cmd: "cd {hub} && git fetch origin", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit pull", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit pull hub claude/x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit push origin claude/x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit push", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit fetch hub main", repo: "main", expect: "allow"},
	{cmd: "cd {hub}\ngit p hub claude/x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit -c http.extraHeader=x push hub claude/x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit push -f hub x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit push --force hub x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit push hub +x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit push hub :x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit push hub x:main", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit push hub x --force", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit fetch hub && rm x", repo: "main", expect: "block"},
	{cmd: "cd {hub} && git fetch hub && rm x", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "cd {hub}\ngit fetch hub; git push origin x", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "cd {hub}\ngit fetch hub\ngit push origin x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ngit fetch hub | git push origin x", repo: "main", expect: "block"},
	{cmd: "cd {hub}\ncd {evil-hub}\ngit push hub x", repo: "main", expect: "block"},
	{cmd: "cd {hub}; git fetch hub", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: `cd "{hub}" & git fetch hub`, repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "git push origin x\ncd {hub}\ngit fetch hub", repo: "main", expect: "block"},
	{cmd: "cd {hub} && cd {evil-hub} && git push hub x", repo: "main", expect: "block"},
	{cmd: "cd \"{glob}\"\ngit push hub x", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "cd '{subst}'\ngit push hub x", repo: "main", expect: "block", tool: "PowerShell", win: true},
	{cmd: "cd \"{subst}\"\ngit push hub x", repo: "main", expect: "block", tool: "PowerShell", win: true},
	{cmd: "cd hub-repo\ngit fetch hub", repo: "root", expect: "block"},
	{cmd: "cd -\ngit fetch hub", repo: "hub", expect: "block"},
	{cmd: "cd ~\ngit fetch hub", repo: "hub", expect: "block"},
	{cmd: "cd C:hub-repo\ngit fetch hub", repo: "hub", expect: "block"},
	{cmd: "cd \"FileSystem::{hub}\"\ngit fetch hub", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "cd (\"{hub}\")\ngit fetch hub", repo: "main", expect: "block", tool: "PowerShell"},

	// --- aliases anywhere in the command, and in any repo it changes into ---
	{cmd: "echo hi\ngit p origin main", repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: "git status\ngit p origin main", repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: "git status && git p origin main", repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: "git status; git p origin main", repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: "Write-Output (git p origin main)", repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: "echo $(git p origin main)", repo: "claude", expect: "block"},
	{cmd: "GIT p origin main", repo: "claude", expect: "block", tool: "PowerShell"},
	{cmd: "cd {alias-repo}\ngit zz origin main", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "Set-Location \"{alias-repo}\"; git zz origin main", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "pushd ../alias-repo\ngit zz hub claude/x", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "git a1 origin main", repo: "claude", expect: "block"},
	{cmd: "git l1", repo: "claude", expect: "block"},
	{cmd: "git lg -5", repo: "claude", expect: "allow"},
	{cmd: "git status\ngit lg -5", repo: "claude", expect: "allow", tool: "PowerShell"},
	{cmd: "git zz origin main", repo: "main", expect: "block"},
	{cmd: "cd $env:TEMP\ngit zz origin main", repo: "main", expect: "block", tool: "PowerShell"},
	{cmd: "git flow feature publish x", repo: "claude", expect: "block"},
	{cmd: "git lfs push origin main", repo: "claude", expect: "block"},
	{cmd: "git lfs fetch", repo: "claude", expect: "block"},
	{cmd: "git lfs pull", repo: "claude", expect: "block"},
	{cmd: "git lfs ls-files", repo: "claude", expect: "allow"},
	{cmd: "echo git is fun", repo: "claude", expect: "allow"},

	// --- misfires of the old hook: these hold the RIGHT answer ---
	// 1. It checked the session's directory, not the one the command changes to.
	{cmd: "cd {claude}\ngit commit -m x", repo: "main", expect: "allow", note: "cwd"},
	{cmd: "cd {main}\ngit commit -m x", repo: "claude", expect: "block", note: "cwd"},
	{cmd: "Set-Location {claude}; git add .", repo: "main", expect: "allow", tool: "PowerShell", note: "cwd"},
	{cmd: "cd {main}; git add .", repo: "claude", expect: "block", tool: "PowerShell", note: "cwd"},
	{cmd: "cd $HOME\ngit commit -m x", repo: "claude", expect: "block", note: "cwd: a directory the guard cannot follow is not the session's"},
	{cmd: "git checkout -b claude/x && git commit -m y", repo: "main", expect: "block", note: "every git command is checked, not the first"},
	// 2. It read 2>&1 as a branch name.
	{cmd: "git branch -a 2>&1", repo: "main", expect: "allow", note: "2>&1"},
	{cmd: "git switch claude/other 2>&1", repo: "claude", expect: "allow", note: "2>&1"},
	{cmd: "git switch claude/other 2>&1", repo: "claude", expect: "allow", tool: "PowerShell", note: "2>&1"},
	{cmd: "git checkout -b claude/n 2>&1", repo: "claude", expect: "allow", note: "2>&1"},
	{cmd: "git branch claude/foo 2>&1", repo: "claude", expect: "allow", tool: "PowerShell", note: "2>&1"},
	{cmd: "git push hub fix/x 2>&1", repo: "hub", expect: "allow", note: "2>&1"},
	// 3. git -C and --git-dir are refused, matching the ps1 gate.
	{cmd: "git -C {main} status", repo: "claude", expect: "block", note: "git -C is blocked, as the ps1 gate does"},
	{cmd: "git -C {main} log --oneline -5", repo: "claude", expect: "block", tool: "PowerShell", note: "git -C is blocked, as the ps1 gate does"},
	{cmd: "git -C {claude} commit -m x", repo: "main", expect: "block", note: "git -C is blocked, as the ps1 gate does"},
	{cmd: "git -C {main} commit -m x", repo: "claude", expect: "block", note: "git -C runs in that repo"},
	{cmd: "git -C {hub} fetch hub", repo: "main", expect: "block", note: "git -C is blocked, as the ps1 gate does"},
	{cmd: "git -C {evil-hub} fetch hub", repo: "hub", expect: "block", note: "git -C is a directory change"},
	{cmd: "git --git-dir=x/.git commit -m y", repo: "claude", expect: "block", note: "--git-dir: repository unknown"},
	// The Bash tool's own reading of a backslash path: bash removes the
	// backslashes, so cd lands nowhere and the check moves with it.
	{cmd: "cd {hub-backslash}\ngit fetch hub", repo: "main", expect: "block", win: true, note: "bash eats backslashes"},
}

func TestGitGuard(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real git subprocess")
	}
	rp := buildRepos(t)
	rp["bashhub"] = bashDrive(rp["hub"])
	rp["hub-backslash"] = rp["hub"]
	rules, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	memo := &gitMemo{m: map[string]gitAnswer{}}
	groups := map[string][]gitCase{}
	var order []string
	for _, c := range gitCases {
		if _, ok := groups[c.repo]; !ok {
			order = append(order, c.repo)
		}
		groups[c.repo] = append(groups[c.repo], c)
	}
	for _, repo := range order {
		cases := groups[repo]
		t.Run(repo, func(t *testing.T) {
			t.Parallel()
			for _, c := range cases {
				if c.win && runtime.GOOS != "windows" {
					continue
				}
				tool := c.tool
				if tool == "" {
					tool = "Bash"
				}
				cmd := render(c.cmd, rp, tool)
				if strings.Contains(c.cmd, "{hub-backslash}") {
					cmd = strings.ReplaceAll(c.cmd, "{hub-backslash}", rp["hub"])
				}
				in := Input{ToolName: tool, CWD: rp[c.repo]}
				in.ToolInput.Command = cmd
				env := testEnv{agent: fakeAgent, memo: memo}
				if c.noRoom {
					env.agent = ""
				}
				d := rules.Evaluate(in, env)
				got := "allow"
				if d.Action == "deny" {
					got = "block"
				}
				if got != c.expect {
					t.Errorf("[%s/%s] %q: want %s, got %s (%s: %s)", c.repo, tool, cmd, c.expect, got, d.Rule, d.Reason)
				}
			}
		})
	}
}

func TestInsideFoldsCaseOnlyWhereTheMachineDoes(t *testing.T) {
	folds := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if got := inside("C:/Work", "c:/work/x"); got != folds {
		t.Errorf("inside of two spellings = %v, this machine folds case = %v", got, folds)
	}
}

// Two rooms on one clone, as daemon.scopeHubRemote leaves it: no shared `hub` url, the main worktree keeps room A's in
// its config.worktree, and room B's card worktree has its own. Each room's guard allows `git push hub` in its own
// worktree and refuses the other room's.
func TestHubPushTwoRoomsShareOneClone(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real git subprocess")
	}
	rules, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	main := t.TempDir()
	initRepo(t, template(t), main, "")
	const path = "/git/hub/github/o/r.git"
	roomA, roomB := "http://127.0.0.1:7787", "http://127.0.0.1:7777"
	git(t, main, "remote", "add", "hub", roomA+path)
	wtB := filepath.Join(t.TempDir(), "b")
	git(t, main, "worktree", "add", "-q", "-b", "claude/b", wtB)
	wtA := filepath.Join(t.TempDir(), "a")
	git(t, main, "worktree", "add", "-q", "-b", "claude/a", wtA)
	git(t, main, "config", "extensions.worktreeConfig", "true")
	git(t, main, "config", "--worktree", "remote.hub.url", roomA+path)
	git(t, wtA, "config", "--worktree", "remote.hub.url", roomA+path)
	git(t, wtB, "config", "--worktree", "remote.hub.url", roomB+path)
	git(t, main, "config", "--unset-all", "remote.hub.url")

	for _, c := range []struct {
		dir, agent, branch string
		want               string
	}{
		{wtA, roomA, "claude/a", "allow"},
		{main, roomA, "main", "allow"},
		{wtB, roomB, "claude/b", "allow"},
		{wtB, roomA, "claude/b", "block"},
		{wtA, roomB, "claude/a", "block"},
	} {
		in := Input{ToolName: "Bash", CWD: c.dir}
		in.ToolInput.Command = "git push hub " + c.branch
		d := rules.Evaluate(in, testEnv{agent: c.agent})
		got := "allow"
		if d.Action == "deny" {
			got = "block"
		}
		if got != c.want {
			t.Errorf("%s as room %s: want %s, got %s (%s: %s)", c.dir, c.agent, c.want, got, d.Rule, d.Reason)
		}
	}
}
