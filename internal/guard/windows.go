package guard

import (
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// windowsRoom says the room is on Windows, the only place a command here can
// open a window on the human's desktop. An Env that has OnWindows answers it.
func windowsRoom(env Env) bool {
	if e, ok := env.(interface{ OnWindows() bool }); ok {
		return e.OnWindows()
	}
	return runtime.GOOS == "windows"
}

// windowFix is one command that would open a window, and the flag that stops
// it. An empty add means it cannot be fixed safely.
type windowFix struct {
	name  string
	token string
	add   string
	note  string
}

// checkVisibleWindow matches a command that would open a visible window. The
// rule's one name says which kind: start-process, cmd-start or wmi. When every
// match can be fixed it leaves the fixed command in c.rewrite. It matches
// narrowly, and a check that breaks allows the call.
func checkVisibleWindow(c *evalCtx, r *Rule) (hit bool, name string) {
	defer func() {
		if recover() != nil {
			hit, name = false, ""
			c.rewrite, c.note = "", ""
		}
	}()
	if !windowsRoom(c.env) || len(r.Params.Names) != 1 {
		return false, ""
	}
	s := c.Script()
	var fixes []windowFix
	for _, cmd := range s.Cmds {
		if len(cmd.Words) > 2 && cmd.Shell == "pwsh" && strings.HasPrefix(cmd.Words[0].Lit, "$") && cmd.Words[1].Lit == "=" {
			n := *cmd
			n.Words = cmd.Words[2:]
			cmd = &n
		}
		var f windowFix
		var ok bool
		switch r.Params.Names[0] {
		case "start-process":
			ok, f = startProcessVisible(cmd)
		case "cmd-start":
			ok, f = cmdStartVisible(cmd, c.env)
		case "wmi":
			ok, f.name = wmiVisible(cmd, s)
		}
		if ok {
			fixes = append(fixes, f)
		}
	}
	if len(fixes) == 0 {
		return false, ""
	}
	c.rewrite, c.note = applyWindowFixes(c.in.ToolInput.Command, fixes)
	return true, fixes[0].name
}

// startProcessVisible is Start-Process, or its pwsh aliases, with neither
// -WindowStyle Hidden nor -NoNewWindow. A splat or a value only known when it
// runs could carry either, so it passes. /b and /min are cmd's start, which
// cmd-start reads. It is fixed only when neither flag is there at all.
func startProcessVisible(cmd *Cmd) (bool, windowFix) {
	n := cmd.Name()
	if n != "start-process" && !(cmd.Shell == "pwsh" && (n == "start" || n == "saps")) {
		return false, windowFix{}
	}
	fixable := true
	args := cmd.Args()
	for i, a := range args {
		l := strings.ToLower(a.Lit)
		if len(l) > 1 && l[0] == '@' && l[1] != '{' && l[1] != '(' || cmdStartFlag(l) {
			return false, windowFix{}
		}
		flag, val, colon := strings.Cut(l, ":")
		if len(flag) >= 4 && strings.HasPrefix("-windowstyle", flag) {
			dyn := a.Dyn
			if !colon && i+1 < len(args) {
				val, dyn = strings.ToLower(args[i+1].Lit), args[i+1].Dyn
			}
			if dyn || strings.HasSuffix(strings.Trim(val, `'"`), "hidden") {
				return false, windowFix{}
			}
			fixable = false
		}
		if len(flag) >= 4 && strings.HasPrefix("-nonewwindow", flag) {
			if val != "$false" {
				return false, windowFix{}
			}
			fixable = false
		}
	}
	w := cmd.Words[0].Lit
	f := windowFix{name: w, token: strings.ToLower(w)}
	if fixable {
		f.add = "-WindowStyle Hidden"
		f.note = "atrium added -WindowStyle Hidden after " + w + " so it opens no window on the human's desktop."
	}
	return true, f
}

func cmdStartFlag(l string) bool {
	if !strings.HasPrefix(l, "/") {
		return false
	}
	l = strings.TrimPrefix(l[1:], "/")
	return l == "b" || l == "min"
}

// cmdStartVisible is `cmd /c start ...` with neither /b nor /min. Git Bash
// spells /c as //c, and turns a bare /b into a drive path, so the fix there is
// //b.
func cmdStartVisible(cmd *Cmd, env Env) (bool, windowFix) {
	if cmd.Name() != "cmd" {
		return false, windowFix{}
	}
	args := cmd.Args()
	for i, a := range args {
		switch strings.ToLower(a.Lit) {
		case "/c", "//c", "/k", "//k":
		default:
			continue
		}
		parts := make([]string, 0, len(args)-i-1)
		for _, w := range args[i+1:] {
			parts = append(parts, w.Lit)
		}
		for _, in := range Parse(strings.Join(parts, " "), "pwsh", "", env).Cmds {
			if in.Name() != "start" {
				continue
			}
			visible := true
			for _, w := range in.Args() {
				if cmdStartFlag(strings.ToLower(w.Lit)) {
					visible = false
				}
			}
			if visible {
				add := "/b"
				if cmd.Shell == "bash" && i+1 < len(args) && strings.EqualFold(args[i+1].Lit, "start") {
					add = "//b"
				}
				name := "cmd " + a.Lit + " start"
				return true, windowFix{name: name, token: "start", add: add,
					note: "atrium added " + add + " after start in " + name + " so it opens no window on the human's desktop."}
			}
		}
		return false, windowFix{}
	}
	return false, windowFix{}
}

// applyWindowFixes puts each fix's flag after its command's name. It gives up,
// returning "", unless the name appears in command position exactly as many
// times as there are fixes for it, so a flag never lands in some other word.
func applyWindowFixes(src string, fixes []windowFix) (string, string) {
	type group struct {
		add   string
		n     int
		notes []string
	}
	groups := map[string]*group{}
	var order []string
	for _, f := range fixes {
		if f.add == "" {
			return "", ""
		}
		g := groups[f.token]
		if g == nil {
			g = &group{add: f.add}
			groups[f.token] = g
			order = append(order, f.token)
		}
		if g.add != f.add {
			return "", ""
		}
		g.n++
		if !contains(g.notes, f.note) {
			g.notes = append(g.notes, f.note)
		}
	}
	type insert struct {
		at  int
		add string
	}
	var ins []insert
	var notes []string
	for _, tok := range order {
		g := groups[tok]
		at := commandPositions(src, tok)
		if len(at) != g.n {
			return "", ""
		}
		for _, p := range at {
			ins = append(ins, insert{p + len(tok), " " + g.add})
		}
		notes = append(notes, g.notes...)
	}
	sort.Slice(ins, func(i, j int) bool { return ins[i].at > ins[j].at })
	for _, in := range ins {
		src = src[:in.at] + in.add + src[in.at:]
	}
	return src, strings.Join(notes, " ")
}

// commandPositions is where tok starts a command in src: at the start, after
// a statement break, an opening bracket or quote, an `=`, or cmd's /c, and
// followed by a space or the end.
func commandPositions(src, tok string) []int {
	var at []int
	for i := 0; i+len(tok) <= len(src); i++ {
		if !strings.EqualFold(src[i:i+len(tok)], tok) {
			continue
		}
		if e := i + len(tok); e < len(src) && !strings.ContainsRune(" \t\r\n", rune(src[e])) {
			continue
		}
		before := strings.TrimRight(src[:i], " \t")
		if before == "" || strings.ContainsRune("\n\r;|&{(\"'=", rune(before[len(before)-1])) {
			at = append(at, i)
			continue
		}
		word := strings.ToLower(before[strings.LastIndexAny(before, " \t\r\n")+1:])
		switch word {
		case "/c", "//c", "/k", "//k":
			at = append(at, i)
		}
	}
	return at
}

var showWindow0 = regexp.MustCompile(`(?i)showwindow\s*=\s*0\b`)

// wmiVisible is Win32_Process Create, through Invoke-CimMethod,
// Invoke-WmiMethod or ([wmiclass]'Win32_Process').Create(), when no command in
// the call sets ShowWindow to 0.
func wmiVisible(cmd *Cmd, s *Script) (bool, string) {
	if len(cmd.Words) == 0 {
		return false, ""
	}
	n := cmd.Name()
	first := strings.ToLower(cmd.Words[0].Lit)
	visible := false
	if n == "invoke-cimmethod" || n == "invoke-wmimethod" {
		class, create := false, false
		for _, a := range cmd.Args() {
			l := strings.ToLower(a.Lit)
			class = class || strings.HasSuffix(l, "win32_process")
			create = create || l == "create"
		}
		visible, n = class && create, cmd.Words[0].Lit+" Win32_Process Create"
	} else if strings.HasPrefix(first, "[wmiclass]") && strings.HasSuffix(first, "win32_process") {
		for _, o := range s.Cmds {
			for _, w := range o.Words {
				visible = visible || strings.Contains(strings.ToLower(w.Lit), ").create(")
			}
		}
		n = "Win32_Process.Create()"
	}
	if !visible {
		return false, ""
	}
	for _, o := range s.Cmds {
		parts := make([]string, len(o.Words))
		for i, w := range o.Words {
			parts[i] = w.Lit
		}
		if showWindow0.MatchString(strings.Join(parts, " ")) {
			return false, ""
		}
	}
	return true, n
}
