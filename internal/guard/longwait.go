package guard

import (
	"strconv"
	"strings"
)

// longWaitSecs is the longest a foreground call may block on a wait or a sleep.
const longWaitSecs = 60

// checkLongWait refuses a foreground command that blocks on another process or a flat sleep. A call with
// run_in_background is exempt.
func checkLongWait(c *evalCtx, r *Rule) (bool, string) {
	if c.in.ToolInput.Background {
		return false, ""
	}
	cmds := c.Script().Cmds
	probe, sleeps := "", false
	for _, cmd := range cmds {
		args := cmd.Args()
		switch cmd.Name() {
		case "wait-process":
			if t, ok := flagSecs(args, "timeout"); !ok || t > longWaitSecs {
				return true, "Wait-Process"
			}
		case "start-sleep", "sleep":
			sleeps = true
			if sleepSecs(args, cmd.Name() == "start-sleep") > longWaitSecs {
				return true, cmd.Name()
			}
		case "wait":
			if cmd.Shell == "bash" && len(args) > 0 {
				return true, "wait"
			}
		case "tail":
			for _, a := range args {
				if strings.HasPrefix(a.Lit, "--pid") {
					return true, "tail --pid"
				}
			}
		case "timeout":
			if len(args) > 1 && numSecs(strings.TrimLeft(args[0].Lit, "-")) > longWaitSecs && pidPoll(args[1:]) != "" {
				return true, "timeout"
			}
		}
		if p := pidPoll(cmd.Words); p != "" {
			probe = p
		}
	}
	if probe != "" && sleeps {
		return true, "a sleep loop on " + probe
	}
	return false, ""
}

// pidPoll names a command that asks whether a process is still alive.
func pidPoll(ws []Word) string {
	if len(ws) == 0 {
		return ""
	}
	switch cmdName(ws[0].Lit) {
	case "kill":
		if len(ws) > 1 && ws[1].Lit == "-0" {
			return "kill -0"
		}
	case "get-process", "gps", "ps":
		for _, w := range ws[1:] {
			l := strings.ToLower(w.Lit)
			if l == "-id" || l == "-p" || l == "p" {
				return "a pid"
			}
		}
	case "tail":
		for _, w := range ws[1:] {
			if strings.HasPrefix(w.Lit, "--pid") {
				return "tail --pid"
			}
		}
	}
	return ""
}

// flagSecs reads `-Name N` or `-Name:N`, the way PowerShell takes it, with any unambiguous prefix of the name.
func flagSecs(args []Word, name string) (float64, bool) {
	for i, a := range args {
		l := strings.ToLower(a.Lit)
		if !strings.HasPrefix(l, "-") || len(l) < 2 {
			continue
		}
		key, val, hasVal := strings.Cut(l[1:], ":")
		if key == "" || !strings.HasPrefix(name, key) {
			continue
		}
		if !hasVal && i+1 < len(args) {
			val = args[i+1].Lit
		}
		if a.Dyn || (i+1 < len(args) && !hasVal && args[i+1].Dyn) {
			return 0, false
		}
		if n, err := strconv.ParseFloat(val, 64); err == nil {
			return n, true
		}
		return 0, false
	}
	return 0, false
}

// sleepSecs is the length of a sleep. A value it cannot read counts as short, since a guard that guesses long
// would refuse sleeps it does not understand.
func sleepSecs(args []Word, pwsh bool) float64 {
	if !pwsh {
		total := 0.0
		for _, w := range args {
			total += numSecs(strings.ToLower(w.Lit))
		}
		return total
	}
	if n, ok := flagSecs(args, "milliseconds"); ok {
		return n / 1000
	}
	if n, ok := flagSecs(args, "seconds"); ok {
		return n
	}
	if len(args) > 0 && !strings.HasPrefix(args[0].Lit, "-") {
		return numSecs(strings.ToLower(args[0].Lit))
	}
	return 0
}

// numSecs reads 90, 1.5, 2m, 1h or 1d as seconds, and 0 for anything else.
func numSecs(s string) float64 {
	mult := 1.0
	if s != "" {
		switch s[len(s)-1] {
		case 's':
			s = s[:len(s)-1]
		case 'm':
			mult, s = 60, s[:len(s)-1]
		case 'h':
			mult, s = 3600, s[:len(s)-1]
		case 'd':
			mult, s = 86400, s[:len(s)-1]
		}
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return n * mult
}
