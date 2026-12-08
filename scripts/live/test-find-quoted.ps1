# Proves Find-Atrium, Find-Control, Get-RoomService, Get-ControlService and the store wait find a room, run or ptyhost
# whether its command line quotes every argument (what restart-into starts) or not. Fakes the process list, starts
# nothing. Also pins the same match in the other scripts that find a process by its subcommand.
# Usage: pwsh -NoProfile -File scripts/live/test-find-quoted.ps1
$ErrorActionPreference = 'Stop'
$fail = 0
function Check([string]$What, [bool]$Ok) {
  if ($Ok) { Write-Host "PASS  $What" } else { Write-Host "FAIL  $What"; $script:fail++ }
}

$ast = [System.Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot\live-common.ps1", [ref]$null, [ref]$null)
foreach ($n in 'Find-Atrium', 'Find-Control', 'Get-RoomService', 'Get-ControlService', 'New-StoreWaitScript') {
  $def = $ast.FindAll({ param($a) $a -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $a.Name -eq $n }, $true) |
    Select-Object -First 1
  . ([scriptblock]::Create($def.Extent.Text))
}

$AtriumBin = 'C:\Users\claude\.atrium\bin\atrium.exe'
$AtriumBinDir = 'C:\Users\claude\.atrium\bin'
$CtlBinDir = 'C:\Users\claude\.atrium\ctl-bin'
Remove-Item Env:ATRIUM_ROOM_SERVICE, Env:ATRIUM_CONTROL_SERVICE, Env:ATRIUM_LIVE_FAKE_CONTROL -ErrorAction SilentlyContinue
$procs = @()
$services = @()
function Get-CimInstance { param($ClassName, $ErrorAction) if ($ClassName -eq 'Win32_Service') { $services } else { $procs } }
function Proc($exe, $cmd) { [pscustomobject]@{ ProcessId = 1; ExecutablePath = $exe; CommandLine = $cmd } }

$forms = @{
  plain  = { param($exe, $sub) "`"$exe`" $sub --dir D:\atrium\claude-sg4\config" }
  quoted = { param($exe, $sub) "`"$exe`"  `"$sub`" `"--dir`" `"D:\atrium\claude-sg4\config`"" }
}
foreach ($form in 'plain', 'quoted') {
  $line = $forms[$form]
  foreach ($sub in 'run', 'room', 'ptyhost') {
    $procs = @(Proc $AtriumBin (& $line $AtriumBin $sub), (Proc $AtriumBin (& $line $AtriumBin 'hook')))
    $hit = @(Find-Atrium $sub)
    Check "$form`: Find-Atrium $sub finds it and nothing else" ($hit.Count -eq 1 -and $hit[0].CommandLine -match $sub)
    $other = @('run', 'room', 'ptyhost') | Where-Object { $_ -ne $sub }
    Check "$form`: Find-Atrium does not take $sub for $($other -join ' or ')" (-not (@($other | ForEach-Object { Find-Atrium $_ }).Count))
  }
  $procs = @(Proc "$CtlBinDir\atrium.exe" (& $line "$CtlBinDir\atrium.exe" 'room'))
  Check "$form`: Find-Control finds the control room" (@(Find-Control).Count -eq 1)
  $procs = @(Proc "$CtlBinDir\atrium.exe" (& $line "$CtlBinDir\atrium.exe" 'control'))
  Check "$form`: Find-Control skips a control command" (-not @(Find-Control).Count)

  $services = @([pscustomobject]@{ Name = 'atrium-room'; PathName = (& $line $AtriumBin 'room') },
    [pscustomobject]@{ Name = 'atrium-ctl'; PathName = (& $line "$CtlBinDir\atrium.exe" 'room') })
  Check "$form`: Get-RoomService finds the room service" ((Get-RoomService) -eq 'atrium-room')
  Check "$form`: Get-ControlService finds the control service" ((Get-ControlService) -eq 'atrium-ctl')

  $wait = New-StoreWaitScript 'windows' '$env:USERPROFILE\.atrium\atrium.db' 5
  $re = [regex]::Match($wait, "-match '([^']*)'").Groups[1].Value
  Check "$form`: the store wait's pattern matches the room" ((& $line $AtriumBin 'room') -match $re)
  Check 'the store wait carries no double quote' ($wait -notmatch '-match ''[^'']*"')

  $hub = & $line $AtriumBin 'run'
  foreach ($f in 'scripts/provision-room.ps1', 'scripts/room-check.ps1') {
    $src = Get-Content (Join-Path $PSScriptRoot "../../$f") -Raw
    $m = [regex]::Match($src, "CommandLine -match '([^']*run[^']*)'").Groups[1].Value
    Check "$form`: $f Find-Hub pattern matches run" ($m -and $hub -match $m -and (& $line $AtriumBin 'room') -notmatch $m)
  }
  $src = Get-Content (Join-Path $PSScriptRoot 'cutover-room-layout.ps1') -Raw
  $m = [regex]::Match($src, "CommandLine -match '([^']*ptyhost[^']*)'").Groups[1].Value
  Check "$form`: cutover-room-layout matches ptyhost" ($m -and (& $line $AtriumBin 'ptyhost') -match $m)
}

if ($fail) { Write-Host "$fail FAILED"; exit 1 }
Write-Host 'all passed'
