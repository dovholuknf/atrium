package guard

import (
	"strings"
	"testing"
)

const (
	vwStart = "visible-window-start-process"
	vwCmd   = "visible-window-cmd-start"
	vwWMI   = "visible-window-wmi"
)

type windowCase struct {
	tool, cmd string
	// action is "" for no answer, "allow" for a rewrite to fix, "deny" for a refusal.
	action, rule, fix, note string
}

var windowCases = []windowCase{
	{tool: "PowerShell", cmd: `Start-Process notepad`, action: "allow", rule: vwStart, fix: `Start-Process -WindowStyle Hidden notepad`},
	{tool: "PowerShell", cmd: `start notepad`, action: "allow", rule: vwStart, fix: `start -WindowStyle Hidden notepad`},
	{tool: "PowerShell", cmd: `saps notepad.exe -ArgumentList x`, action: "allow", rule: vwStart,
		fix: `saps -WindowStyle Hidden notepad.exe -ArgumentList x`},
	{tool: "PowerShell", cmd: `$p = Start-Process x -PassThru`, action: "allow", rule: vwStart,
		fix: `$p = Start-Process -WindowStyle Hidden x -PassThru`},
	{tool: "PowerShell", cmd: `if ($a) { Start-Process x }`, action: "allow", rule: vwStart,
		fix: `if ($a) { Start-Process -WindowStyle Hidden x }`},
	{tool: "PowerShell", cmd: "Start-Process a\nstart-process b", action: "allow", rule: vwStart,
		fix: "Start-Process -WindowStyle Hidden a\nstart-process -WindowStyle Hidden b"},
	{tool: "Bash", cmd: `pwsh -Command "Start-Process notepad"`, action: "allow", rule: vwStart,
		fix: `pwsh -Command "Start-Process -WindowStyle Hidden notepad"`},
	{tool: "Bash", cmd: `powershell -NoProfile -Command 'start notepad'`, action: "allow", rule: vwStart,
		fix: `powershell -NoProfile -Command 'start -WindowStyle Hidden notepad'`},
	{tool: "PowerShell", cmd: `Start-Process pwsh -WindowStyle Normal`, action: "deny", rule: vwStart, note: "a style to replace, not add"},
	{tool: "PowerShell", cmd: `Start-Process pwsh -WindowStyle Minimized`, action: "deny", rule: vwStart},
	{tool: "PowerShell", cmd: `Start-Process pwsh -NoNewWindow:$false`, action: "deny", rule: vwStart},
	{tool: "PowerShell", cmd: `start notepad; Write-Host "start x"`, action: "deny", rule: vwStart,
		note: "the name twice in command position, so no safe place"},
	{tool: "PowerShell", cmd: `Start-Process notepad -WindowStyle Hidden`},
	{tool: "PowerShell", cmd: `Start-Process notepad -windowstyle hidden`},
	{tool: "PowerShell", cmd: `Start-Process notepad -WindowStyle 'Hidden'`},
	{tool: "PowerShell", cmd: `Start-Process notepad -WindowStyle:Hidden`},
	{tool: "PowerShell", cmd: `Start-Process notepad -Win Hidden`},
	{tool: "PowerShell", cmd: `Start-Process x -WindowStyle ([System.Diagnostics.ProcessWindowStyle]::Hidden)`,
		note: "a value only known when it runs"},
	{tool: "PowerShell", cmd: `Start-Process go -ArgumentList test -NoNewWindow -Wait`},
	{tool: "PowerShell", cmd: "Start-Process atrium `\n  -ArgumentList run `\n  -WindowStyle Hidden", note: "split over lines with backticks"},
	{tool: "PowerShell", cmd: `Start-Process @splat`, note: "a splat may carry the flag"},
	{tool: "PowerShell", cmd: `start -FilePath x -WindowStyle Hidden`},
	{tool: "PowerShell", cmd: `Write-Host "start notepad"`, note: "the word in a string"},
	{tool: "PowerShell", cmd: `Write-Host start`, note: "the word as an argument"},
	{tool: "Bash", cmd: `echo "start Start-Process notepad"`},
	{tool: "Bash", cmd: `grep -rn Start-Process docs`},
	{tool: "PowerShell", cmd: `Select-String -Pattern 'Start-Process' -Path *.ps1`},
	{tool: "Bash", cmd: `start notepad`, note: "only pwsh aliases start"},
	{tool: "PowerShell", cmd: `pwsh -File scripts/x.ps1`},
	{tool: "PowerShell", cmd: `& build.claude/atrium.exe run`},
	{tool: "Bash", cmd: `npm start`},

	{tool: "PowerShell", cmd: `cmd /c start notepad`, action: "allow", rule: vwCmd, fix: `cmd /c start /b notepad`},
	{tool: "Bash", cmd: `cmd //c start notepad`, action: "allow", rule: vwCmd, fix: `cmd //c start //b notepad`,
		note: "Git Bash would turn /b into a drive path"},
	{tool: "Bash", cmd: `cmd.exe /C "start x"`, action: "allow", rule: vwCmd, fix: `cmd.exe /C "start /b x"`},
	{tool: "PowerShell", cmd: `cmd /c "cd x && start y"`, action: "allow", rule: vwCmd, fix: `cmd /c "cd x && start /b y"`},
	{tool: "PowerShell", cmd: `cmd /c start /b notepad`},
	{tool: "PowerShell", cmd: `cmd /c start /B notepad`},
	{tool: "Bash", cmd: `cmd //c start //min notepad`},
	{tool: "PowerShell", cmd: `cmd /c "start /min notepad"`},
	{tool: "PowerShell", cmd: `cmd /c echo start`},
	{tool: "PowerShell", cmd: `cmd /c dir`},

	{tool: "PowerShell", cmd: `Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{CommandLine='notepad'}`,
		action: "deny", rule: vwWMI},
	{tool: "PowerShell", cmd: `Invoke-WmiMethod -Class Win32_Process -Name Create -ArgumentList notepad`, action: "deny", rule: vwWMI},
	{tool: "PowerShell", cmd: `([wmiclass]"Win32_Process").Create("notepad")`, action: "deny", rule: vwWMI},
	{tool: "PowerShell", cmd: `$r = ([WMIClass]'\\.\root\cimv2:Win32_Process').Create('notepad')`, action: "deny", rule: vwWMI},
	{tool: "PowerShell", cmd: `$si = New-CimInstance -ClassName Win32_ProcessStartup -ClientOnly -Property @{ShowWindow=0}; ` +
		`Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{CommandLine='notepad'; ProcessStartupInformation=$si}`},
	{tool: "PowerShell", cmd: "$si = ([wmiclass]'Win32_ProcessStartup').CreateInstance()\n$si.ShowWindow = 0\n" +
		`([wmiclass]'Win32_Process').Create('notepad', $null, $si)`},
	{tool: "PowerShell", cmd: `Get-CimInstance Win32_Process | Select-Object Name`},
	{tool: "PowerShell", cmd: `Invoke-CimMethod -ClassName Win32_Process -MethodName GetOwner`},
	{tool: "Bash", cmd: `grep -n "Win32_Process').Create(" x.ps1`},
}

func TestVisibleWindows(t *testing.T) {
	rules, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	rules.windowsRoom = true
	for _, c := range windowCases {
		d := rules.Evaluate(call{tool: c.tool, cmd: c.cmd}.input(), env0)
		if d.Action != c.action || d.Rule != c.rule || d.Command != c.fix {
			t.Errorf("%s %q (%s): want %q %q %q, got %q %q %q (%s)", c.tool, c.cmd, c.note,
				c.action, c.rule, c.fix, d.Action, d.Rule, d.Command, d.Reason)
		}
		if c.action != "" && strings.Count(d.Reason, ". ") != 0 {
			t.Errorf("%q: the reason is more than one sentence: %s", c.cmd, d.Reason)
		}
	}
}

func TestVisibleWindowsOnlyOnWindows(t *testing.T) {
	rules, _ := Builtin()
	rules.windowsRoom = false
	if d := rules.Evaluate(call{tool: "PowerShell", cmd: `Start-Process notepad`}.input(), env0); d.Action != "" {
		t.Fatalf("answered off Windows: %+v", d)
	}
}

func TestVisibleWindowReasonNamesCommandAndFlag(t *testing.T) {
	rules, _ := Builtin()
	rules.windowsRoom = true
	for cmd, want := range map[string][]string{
		`saps notepad`:                            {"saps", "-WindowStyle Hidden"},
		`Start-Process x -WindowStyle Normal`:     {"'Start-Process'", "-WindowStyle Hidden"},
		`cmd /c start x`:                          {"cmd /c start", "/b"},
		`([wmiclass]"Win32_Process").Create("x")`: {"Win32_Process", "ShowWindow = 0"},
	} {
		d := rules.Evaluate(call{tool: "PowerShell", cmd: cmd}.input(), env0)
		for _, w := range want {
			if !strings.Contains(d.Reason, w) {
				t.Errorf("%q: reason lacks %q: %s", cmd, w, d.Reason)
			}
		}
	}
}

// The fixed command still goes through every other rule.
func TestVisibleWindowFixIsCheckedAgain(t *testing.T) {
	rules, _ := Builtin()
	rules.windowsRoom = true
	d := rules.Evaluate(call{tool: "PowerShell", cmd: "Start-Process notepad\nfind . -name x"}.input(), env0)
	if d.Action != "deny" || d.Rule != "no-find" || d.Command != "" {
		t.Fatalf("got %+v", d)
	}
}

// panicEnv panics in Stat, so a check that reads a directory breaks by an explicit panic, not a hardware fault.
type panicEnv struct {
	fakeEnv
	reached *bool
}

func (e panicEnv) Stat(string) (bool, bool) {
	*e.reached = true
	panic("env broke")
}

func TestVisibleWindowCheckThatBreaksAllows(t *testing.T) {
	reached := false
	r := &Rule{Params: Params{Names: []string{"cmd-start"}}}
	c := &evalCtx{in: call{tool: "PowerShell", cmd: `cmd /c cd C:\x; start y`}.input(), windowsRoom: true, env: panicEnv{reached: &reached}}
	hit, _ := checkVisibleWindow(c, r)
	if !reached {
		t.Fatal("the check never read a directory, so nothing broke")
	}
	if hit || c.rewrite != "" {
		t.Fatal("a broken check answered")
	}
}
