//go:build integration

package deployready

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// reproPwsh runs body after loading the named functions from scripts/live/live-common.ps1 alone, never its top level,
// which looks at the machine. Everything a function would do to the machine is a fake in body or a file in $Dir.
func reproPwsh(t *testing.T, body string, funcs ...string) string {
	t.Helper()
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("no pwsh")
	}
	live, err := filepath.Abs("../../scripts/live")
	if err != nil {
		t.Fatal(err)
	}
	script := `$ErrorActionPreference = 'Stop'
$Live = $env:REPRO_LIVE; $Dir = $env:REPRO_DIR; $WhatIf = $false
function Say($m) { "SAID $m" | Out-Host }
function Start-Sleep { }
$ast = [System.Management.Automation.Language.Parser]::ParseFile("$Live/live-common.ps1", [ref]$null, [ref]$null)
foreach ($n in ($env:REPRO_FUNCS -split ',')) {
  $def = $ast.FindAll({ param($a) $a -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $a.Name -eq $n }, $true) |
    Select-Object -First 1
  . ([scriptblock]::Create($def.Extent.Text))
}
` + body
	dir := t.TempDir()
	file := filepath.Join(dir, "repro.ps1")
	if err := os.WriteFile(file, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pwsh, "-NoProfile", "-File", file)
	cmd.Env = append(os.Environ(), "REPRO_LIVE="+live, "REPRO_DIR="+dir, "REPRO_FUNCS="+strings.Join(funcs, ","))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pwsh: %v\n%s", err, out)
	}
	return string(out)
}

// renameOnce lets the first rename, the old binary going aside, through and fails every one after it.
// Report: pass 2 example 4, "The Linux swap has no rollback at all".
func TestReproLinuxSwapNoRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the swap is a sh line")
	}
	out := reproPwsh(t, `
$dep = [System.Management.Automation.Language.Parser]::ParseFile("$Live/atrium-deploy.ps1", [ref]$null, [ref]$null)
$isTable = { param($a) $a -is [System.Management.Automation.Language.HashtableAst] }
function Get-Value($Table, $Key) { ($Table.KeyValuePairs | Where-Object { $_.Item1.Extent.Text -eq $Key }).Item2 }
$rooms = $dep.FindAll($isTable, $true) | Where-Object { Get-Value $_ "'sg5vm'" } | Select-Object -First 1
$room = (Get-Value $rooms "'sg5vm'").Find($isTable, $true)
"SWAP " + (& ([scriptblock]::Create((Get-Value $room 'Swap').Extent.Text)))
`, "Invoke-Step")
	_, swap, ok := strings.Cut(strings.TrimSpace(out), "SWAP ")
	if !ok || !strings.Contains(swap, "systemctl --user stop atrium") {
		t.Fatalf("not the Linux swap: %q", out)
	}
	home, stub := t.TempDir(), t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// systemctl is a fake that writes down its arguments. There is no atrium.new, so moving it into place fails.
	for path, body := range map[string]string{
		filepath.Join(bin, "atrium"):     "old",
		filepath.Join(stub, "systemctl"): "#!/bin/sh\necho \"$@\" >> \"$HOME/systemctl.log\"\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", swap)
	cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+stub+":"+os.Getenv("PATH"))
	_ = cmd.Run()
	log, _ := os.ReadFile(filepath.Join(home, "systemctl.log"))
	if !strings.Contains(string(log), "stop atrium") {
		t.Fatalf("the fake systemctl was not used: %q", log)
	}
	if _, err := os.Stat(filepath.Join(bin, "atrium")); err != nil || !strings.Contains(string(log), "start atrium") {
		t.Errorf("the swap failed, the room is stopped and its binary is gone: %v, systemctl saw only %q", err != nil, log)
	}
}
