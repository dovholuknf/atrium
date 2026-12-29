//go:build ignore

// check-imports pins the import graph of every package but the root to the layer table below. It fails when a package
// imports one its row does not list, and when a package has no row, so the table stays complete.
//
// Usage: go run scripts/check-imports.go
// Exit 1 when any is found.
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
)

const modPath = "github.com/dovholuknf/atrium"

type row struct {
	layer int
	pkg   string
	// allowed is every atrium package pkg imports today, tests included. Adding to it widens the graph.
	allowed []string
}

// Layer is one above the highest layer a package imports, so a new edge to the same layer or above is a cycle risk.
var table = []row{
	{0, "internal/zitijoin", nil},
	{1, "internal/roommove", []string{"internal/base/atomicfile", "internal/base/text"}},
	{0, "internal/base/addrfile", nil},
	{0, "internal/base/atomicfile", nil},
	{0, "docs/runtime/contract", nil},
	{0, "internal/base/address", nil},
	{0, "internal/base/cardcolors", nil},
	{1, "internal/base/cardroot", []string{"internal/base/safepath"}},
	{0, "internal/base/cardurl", nil},
	{0, "internal/base/codeid", nil},
	{0, "internal/base/dblock", nil},
	{0, "internal/base/docshare", nil},
	{0, "internal/base/edge", nil},
	{0, "internal/base/forge", nil},
	{0, "internal/base/inputlag", nil},
	{0, "internal/base/itemgate", nil},
	{0, "internal/base/linkfetch", nil},
	{0, "internal/base/mcprule", nil},
	{0, "internal/base/nowindow", nil},
	{0, "internal/base/winproc", nil},
	{0, "internal/base/oslog", nil},
	{0, "internal/base/endoflife", nil},
	{0, "internal/base/packlayout", nil},
	{0, "internal/base/launchreq", nil},
	{0, "internal/base/prreview/render", nil},
	{1, "internal/base/remoteaccess", []string{"internal/base/atomicfile"}},
	{0, "internal/base/requirements", nil},
	{0, "internal/base/rules", nil},
	{0, "internal/base/resources", nil},
	{0, "internal/base/rolebin", nil},
	{0, "internal/base/safepath", nil},
	{0, "internal/sqlguard", nil},
	{1, "internal/base/scratch", []string{"internal/base/text"}},
	{0, "internal/base/seenhost", nil},
	{0, "internal/base/calllog", nil},
	{1, "internal/base/setupcheck", []string{"internal/base/nowindow"}},
	{0, "internal/base/shellpick", nil},
	{1, "internal/base/sshcfg", []string{"internal/base/atomicfile"}},
	{0, "internal/base/sshkey", nil},
	{1, "internal/base/sshtarget", []string{"internal/base/atomicfile"}},
	{0, "internal/base/apilog", nil},
	{0, "internal/base/boardflags", nil},
	{0, "internal/base/procstart", nil},
	{0, "internal/base/testdiag", nil},
	{0, "internal/base/text", nil},
	{2, "internal/base/testguard", []string{"internal/base/cardproc", "internal/base/testwait"}},
	{0, "internal/base/testwait", nil},
	{0, "internal/base/tokenprice", nil},
	{0, "internal/base/userenv", nil},
	{0, "internal/base/webasset", nil},
	{0, "internal/daemon/launch", nil},
	{0, "internal/daemon/promptline", nil},
	{0, "internal/link/wire", nil},
	{0, "internal/zitictx", nil},
	{1, "internal/statusline", []string{"internal/base/addrfile", "internal/base/gitdisk"}},
	{1, "internal/capability", []string{"internal/base/nowindow", "internal/base/userenv"}},
	{1, "internal/base/cardproc", []string{"internal/base/nowindow", "internal/base/safepath", "internal/base/winproc"}},
	{1, "internal/base/claudeconf", []string{"internal/base/atomicfile", "internal/base/mcprule", "internal/base/rolebin"}},
	{1, "internal/base/detach", []string{"internal/base/nowindow"}},
	{1, "internal/base/gitdisk", []string{"internal/base/safepath"}},
	{1, "internal/base/gitexec", []string{"internal/base/nowindow", "internal/base/oslog"}},
	{1, "internal/link/ctl", []string{"internal/base/endoflife", "internal/link/wire"}},
	{1, "internal/link/transport", []string{"internal/base/testwait", "internal/link/wire", "internal/zitictx"}},
	{1, "internal/daemon/dictate", []string{"internal/base/nowindow", "internal/base/winproc", "internal/base/oslog"}},
	{1, "internal/ptyhost", []string{"internal/base/winproc", "internal/base/testguard", "internal/base/detach", "internal/base/nowindow", "internal/base/oslog", "internal/base/rolebin"}},
	{2, "internal/sshwizard", []string{"internal/base/atomicfile",
		"internal/base/nowindow", "internal/base/remoteaccess", "internal/base/sshcfg", "internal/base/sshkey",
	}},
	{1, "internal/store", []string{"internal/base/atomicfile", "internal/base/dblock", "internal/base/gitdisk", "internal/base/mcprule", "internal/base/rules", "internal/base/safepath", "internal/sqlguard", "internal/base/text"}},
	{1, "tools/codeid", []string{"internal/base/codeid"}},
	{2, "internal/cardreview", []string{"internal/base/gitexec", "internal/base/safepath", "internal/store"}},
	{2, "internal/guard", []string{"internal/base/gitexec", "internal/base/safepath"}},
	{2, "internal/deployready", []string{"internal/base/gitexec", "internal/base/text"}},
	{2, "internal/gitsync", []string{"internal/base/text", "internal/base/atomicfile",
		"internal/base/cardproc", "internal/base/claudeconf", "internal/base/gitdisk", "internal/base/gitexec", "internal/base/nowindow", "internal/base/oslog", "internal/base/safepath", "internal/base/testguard", "internal/base/winproc",
		"internal/base/testwait",
	}},
	{2, "internal/daemon/screen", []string{"internal/store"}},
	{2, "internal/roomstats", []string{"internal/base/nowindow", "internal/base/winproc", "internal/store", "internal/zitictx"}},
	{2, "internal/runnerprofile", []string{"internal/store"}},
	{2, "internal/small", []string{"internal/store"}},
	{2, "internal/base/land", []string{"internal/base/gitexec", "internal/base/text"}},
	{2, "internal/wtfree", []string{"internal/base/gitexec", "internal/base/safepath"}},
	{2, "tools/devloop", []string{"internal/base/gitexec", "internal/base/text"}},
	{2, "scripts/recognisers", []string{"internal/base/rules", "internal/store"}},
	{3, "internal/hubstore", []string{"internal/base/text", "internal/base/atomicfile",
		"internal/base/cardcolors", "internal/base/dblock", "internal/base/docshare", "internal/gitsync", "internal/base/itemgate",
		"internal/base/rules", "internal/base/sshkey", "internal/base/tokenprice", "internal/sqlguard",
	}},
	{3, "internal/link/conn", []string{"internal/base/text",
		"internal/base/forge", "internal/base/remoteaccess", "internal/base/testwait", "internal/gitsync", "internal/link/transport",
		"internal/link/wire",
	}},
	{3, "internal/runnersetup", []string{"internal/base/packlayout", "internal/base/atomicfile", "internal/base/claudeconf", "internal/base/safepath", "internal/base/setupcheck", "internal/runnerprofile", "internal/store"}},
	{3, "internal/shepherd", []string{"internal/base/gitexec", "internal/gitsync", "internal/base/nowindow"}},
	{3, "internal/worktrees", []string{"internal/base/gitexec", "internal/gitsync", "internal/base/text"}},
	{4, "internal/api", []string{"internal/base/text", "internal/roomspec", "internal/base/atomicfile", "internal/base/boardflags", "internal/base/rolebin",
		"internal/base/seenhost", "internal/daemon/dictate", "internal/base/address", "internal/small",
		"internal/base/cardcolors", "internal/base/cardproc", "internal/cardreview", "internal/base/cardroot", "internal/base/cardurl",
		"internal/base/claudeconf", "internal/base/edge", "internal/base/forge", "internal/base/gitdisk", "internal/base/gitexec", "internal/gitsync", "internal/base/inputlag",
		"internal/base/mcprule", "internal/base/nowindow", "internal/base/oslog", "internal/base/userenv", "internal/base/prreview/render", "internal/runnersetup",
		"internal/base/rules", "internal/base/safepath", "internal/base/scratch", "internal/base/setupcheck", "internal/base/shellpick", "internal/store",
		"internal/base/testguard", "internal/base/webasset", "internal/wtfree",
		"internal/zitijoin", "internal/link/wire",
	}},
	{4, "internal/link/deploy", []string{"internal/link/jsonio", "internal/base/rolebin",
		"internal/base/address", "internal/base/edge", "internal/base/nowindow", "internal/deployready", "internal/gitsync", "internal/link/ctl",
		"internal/link/wire",
	}},
	{4, "internal/link/docs", []string{
		"internal/base/docshare", "internal/base/edge", "internal/hubstore", "internal/link/ctl", "internal/link/jsonio", "internal/link/wire",
	}},
	{4, "internal/link/notify", []string{"internal/base/boardflags", "internal/base/text", "internal/link/jsonio",
		"internal/base/edge", "internal/base/nowindow", "internal/base/testguard", "internal/base/testwait", "internal/hubstore",
		"internal/link/conn", "internal/link/ctl", "internal/link/wire",
	}},
	{4, "internal/journal", []string{"internal/hubstore"}},
	{4, "internal/link/jsonio", []string{"internal/hubstore"}},
	{4, "internal/link/forge", []string{"internal/base/text",
		"internal/base/edge", "internal/base/forge", "internal/base/land", "internal/base/linkfetch", "internal/base/nowindow", "internal/base/rules",
		"internal/base/testguard", "internal/base/testwait", "internal/gitsync", "internal/hubstore", "internal/link/conn", "internal/link/ctl",
		"internal/link/jsonio", "internal/link/notify", "internal/link/wire", "scripts/recognisers",
	}},
	{4, "internal/link/settings", []string{
		"internal/base/inputlag", "internal/base/rules", "internal/link/jsonio", "internal/link/wire",
	}},
	{4, "internal/link", []string{"internal/base/text", "internal/journal", "internal/roomspec", "internal/base/boardflags",
		"internal/capability", "internal/daemon/dictate",
		"internal/base/seenhost", "internal/base/calllog",
		"internal/base/address", "internal/base/cardcolors", "internal/base/cardurl", "internal/deployready", "internal/base/docshare",
		"internal/base/edge", "internal/base/forge", "internal/base/gitexec", "internal/gitsync", "internal/hubstore", "internal/base/inputlag", "internal/base/itemgate", "internal/base/land",
		"internal/base/linkfetch", "internal/link/conn", "internal/link/ctl", "internal/link/deploy", "internal/link/docs", "internal/link/forge", "internal/link/jsonio", "internal/link/notify", "internal/link/settings", "internal/link/transport", "internal/link/wire", "internal/base/nowindow", "internal/base/remoteaccess", "internal/base/resources", "internal/base/rules", "internal/base/safepath",
		"internal/base/testguard", "internal/base/tokenprice", "internal/base/webasset", "internal/roommove", "internal/zitictx", "scripts/recognisers",
	}},
	{3, "internal/daemon/shared", []string{"internal/base/endoflife", "internal/base/launchreq", "internal/base/gitexec", "internal/base/safepath", "internal/daemon/screen", "internal/store"}},
	{2, "internal/roomspec", []string{"internal/base/packlayout", "internal/base/safepath", "internal/base/text"}},
	{5, "internal/daemon/pulls", []string{
		"internal/api", "internal/base/forge", "internal/base/gitexec", "internal/base/nowindow", "internal/base/oslog", "internal/base/prreview/render", "internal/base/safepath",
		"internal/daemon/promptline", "internal/gitsync", "internal/small", "internal/store",
	}},
	{5, "internal/daemon/publish", []string{"internal/base/atomicfile",
		"internal/api", "internal/base/docshare", "internal/base/edge", "internal/base/nowindow", "internal/base/oslog", "internal/base/safepath",
		"internal/store", "internal/zitictx",
		"internal/link/transport",
	}},
	{5, "internal/daemon/roomconf", []string{"internal/base/rolebin",
		"internal/api", "internal/base/addrfile", "internal/base/rules", "internal/daemon/publish", "internal/small", "internal/store",
	}},
	{5, "internal/daemon/hublink", []string{
		"internal/base/address", "internal/daemon/publish", "internal/daemon/shared", "internal/roomstats", "internal/small", "internal/store",
	}},
	{5, "internal/daemon/home", []string{
		"internal/api", "internal/base/cardroot", "internal/base/forge", "internal/base/gitexec", "internal/base/safepath", "internal/daemon/shared", "internal/gitsync", "internal/roomstats", "internal/small", "internal/store", "internal/wtfree",
	}},
	{5, "internal/daemon/cycle", []string{"internal/base/rolebin",
		"internal/api", "internal/base/cardroot", "internal/base/nowindow", "internal/base/oslog", "internal/base/rules", "internal/daemon/home", "internal/daemon/shared", "internal/small", "internal/store",
	}},
	{5, "internal/daemon", []string{"internal/base/endoflife", "internal/base/text", "internal/base/boardflags", "internal/base/winproc", "internal/base/atomicfile", "internal/base/apilog", "internal/base/rolebin",
		"internal/capability",
		"internal/base/seenhost", "internal/base/calllog",
		"internal/base/address", "internal/api", "internal/base/cardproc", "internal/base/cardroot", "internal/base/cardurl", "internal/base/claudeconf",
		"internal/base/docshare", "internal/base/detach",
		"internal/daemon/cycle", "internal/daemon/dictate", "internal/daemon/home", "internal/daemon/hublink", "internal/daemon/launch", "internal/daemon/promptline", "internal/daemon/publish", "internal/daemon/pulls",
		"internal/daemon/roomconf", "internal/daemon/screen", "internal/daemon/shared", "internal/small",
		"internal/base/edge", "internal/base/forge", "internal/base/gitexec", "internal/gitsync", "internal/base/inputlag", "internal/base/linkfetch", "internal/base/mcprule",
		"internal/base/nowindow", "internal/base/oslog", "internal/base/userenv", "internal/base/prreview/render", "internal/ptyhost", "internal/roomstats",
		"internal/base/rules", "internal/runnerprofile", "internal/runnersetup", "internal/base/safepath",
		"internal/base/scratch", "internal/base/shellpick", "internal/store", "internal/base/testguard", "internal/worktrees", "internal/wtfree",
		"internal/zitictx", "internal/link/ctl",
	}},
	{6, "internal/cli", []string{"internal/base/text", "internal/base/boardflags", "internal/base/endoflife", "internal/base/launchreq", "internal/base/atomicfile", "internal/base/apilog", "internal/base/procstart", "internal/base/rolebin",
		"internal/capability",
		"internal/base/addrfile", "internal/base/seenhost", "internal/statusline", "internal/link/ctl",
		"docs/runtime/contract", "internal/base/dblock", "internal/base/testwait", "internal/worktrees",
		"internal/base/address", "internal/api", "internal/base/cardcolors", "internal/base/cardproc", "internal/base/cardroot", "internal/base/claudeconf",
		"internal/daemon", "internal/daemon/roomconf", "internal/daemon/screen", "internal/deployready", "internal/base/detach", "internal/base/docshare", "internal/base/edge", "internal/base/forge", "internal/base/gitexec", "internal/gitsync",
		"internal/guard", "internal/hubstore", "internal/link", "internal/link/conn", "internal/link/transport", "internal/link/wire",
		"internal/base/nowindow", "internal/base/oslog", "internal/ptyhost", "internal/base/remoteaccess", "internal/base/requirements", "internal/base/resources", "internal/base/safepath", "internal/roomspec",
		"internal/roomstats", "internal/runnersetup", "internal/base/setupcheck", "internal/shepherd", "internal/base/sshcfg", "internal/base/sshtarget", "internal/sshwizard",
		"internal/store", "internal/base/testguard", "internal/roommove", "internal/zitictx",
		"internal/daemon/publish", "internal/zitijoin",
	}},
	{7, "cmd/atrium", []string{"internal/base/rolebin", "internal/cli"}},
}

// forbidden names the edges the module plan rules out for good, so a violation says why and not only that.
var forbidden = []struct{ from, to, why string }{
	{"internal/link", "internal/daemon", "the hub holds no work"},
	{"internal/link", "internal/api", "the hub holds no work"},
	{"internal/daemon", "internal/link", "the room never reaches into the hub"},
	{"internal/hubstore", "internal/store", "the hub's database and the room's stay apart"},
	{"internal/hubstore", "internal/api", "the hub's database and the room's stay apart"},
	{"internal/store", "internal/hubstore", "the hub's database and the room's stay apart"},
	{"internal/ptyhost", "internal/daemon", "the pty host is a leaf the daemon calls"},
	{"internal/cli", "cmd/atrium", "cli is the top"},
}

func main() {
	byPkg := map[string]row{}
	for _, r := range table {
		byPkg[r.pkg] = r
	}
	layerOf := func(p string) int {
		if r, ok := byPkg[p]; ok {
			return r.layer
		}
		return -1
	}

	mods, err := exec.Command("go", "list", "-m", "-f", "{{.Path}}/...").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "go list -m:", err)
		os.Exit(2)
	}
	var out []byte
	for _, goos := range []string{"linux", "darwin", "windows"} {
		cmd := exec.Command("go", "list", "-f",
			`{{.ImportPath}}|{{join .Imports " "}}|{{join .TestImports " "}}|{{join .XTestImports " "}}`)
		cmd.Args = append(cmd.Args, strings.Fields(string(mods))...)
		cmd.Env = append(os.Environ(), "GOOS="+goos)
		o, err := cmd.Output()
		if err != nil {
			fmt.Fprintln(os.Stderr, "go list:", err)
			os.Exit(2)
		}
		out = append(out, o...)
	}

	var bad []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "|")
		pkg := rel(parts[0])
		if pkg == "." {
			continue
		}
		seen[pkg] = true
		r, ok := byPkg[pkg]
		if !ok {
			bad = append(bad, pkg+" is not in the table in scripts/check-imports.go: add it with its layer and allowed imports")
			continue
		}
		allowed := map[string]bool{}
		for _, a := range r.allowed {
			allowed[a] = true
		}
		imported := map[string]bool{}
		for _, f := range strings.Fields(strings.Join(parts[1:], " ")) {
			if strings.HasPrefix(f, modPath+"/") {
				imported[rel(f)] = true
			}
		}
		for imp := range imported {
			if imp == pkg || allowed[imp] {
				continue
			}
			bad = append(bad, fmt.Sprintf("%s -> %s (not allowed: %s)", pkg, imp, reason(r, imp, layerOf(imp))))
		}
	}
	for _, r := range table {
		if !seen[r.pkg] {
			bad = append(bad, r.pkg+" is in the table in scripts/check-imports.go but no longer exists: remove its row")
		}
	}

	sort.Strings(bad)
	for i, b := range bad {
		if i == 0 || b != bad[i-1] {
			fmt.Println(b)
		}
	}
	if len(bad) > 0 {
		os.Exit(1)
	}
	fmt.Printf("ok: %d packages match the layer table\n", len(seen))
}

func reason(r row, imp string, impLayer int) string {
	for _, f := range forbidden {
		if f.from == r.pkg && f.to == imp {
			return f.why
		}
	}
	switch {
	case impLayer < 0:
		return imp + " has no row in the table, add it"
	case impLayer >= r.layer:
		return fmt.Sprintf("layer %d may not import layer %d", r.layer, impLayer)
	}
	return fmt.Sprintf("layer %d does not list it, widen the table only with a plan step", r.layer)
}

func rel(p string) string {
	if p == modPath {
		return "."
	}
	return strings.TrimPrefix(p, modPath+"/")
}
