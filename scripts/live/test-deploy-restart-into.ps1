# Proves claude-sg4 and sg4-control deploy by restart-into: the build is copied beside the room's own binary, the room
# is asked through the hub with the token from its config folder, nothing on this machine is stopped or started, and
# the verdict is the hub's. Also that the local link check reads the room's day file since its last start. Fakes
# every call, starts nothing.
# Usage: pwsh -NoProfile -File scripts/live/test-deploy-restart-into.ps1
$ErrorActionPreference = 'Stop'
$fail = 0
function Check([string]$What, [bool]$Ok) {
  if ($Ok) { Write-Host "PASS  $What" } else { Write-Host "FAIL  $What"; $script:fail++ }
}
$said = [System.Collections.Generic.List[string]]::new()
function Say($m) { $said.Add("$m") }

$deployAst = [System.Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot\atrium-deploy.ps1", [ref]$null, [ref]$null)
$commonAst = [System.Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot\live-common.ps1", [ref]$null, [ref]$null)
foreach ($p in @(@($deployAst, 'Request-LocalRestartInto'), @($commonAst, 'Invoke-Step'), @($commonAst, 'Get-RoomLink'), @($commonAst, 'Test-RoomBackOnHub'), @($commonAst, 'Get-BinCommit'), @($commonAst, 'Get-RoomDayLog'), @($commonAst, 'Get-AtriumLogsDir'))) {
  $def = $p[0].FindAll({ param($x) $x -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $x.Name -eq $p[1] }, $true) |
    Select-Object -First 1
  . ([scriptblock]::Create($def.Extent.Text))
}

$tmp = Join-Path ([IO.Path]::GetTempPath()) "restart-into-$PID"
New-Item -ItemType Directory $tmp | Out-Null
try {
  $AtriumRoot = Join-Path $tmp 'root'
  $bin = Join-Path $tmp 'bin'
  $ctlBin = Join-Path $tmp 'ctl-bin'
  New-Item -ItemType Directory $bin, $ctlBin, (Join-Path $AtriumRoot 'claude-sg4\config') | Out-Null
  Set-Content (Join-Path $AtriumRoot 'claude-sg4\config\restart.token') "tok123`n"
  $AtriumNew = Join-Path $tmp 'atrium.exe'
  Set-Content $AtriumNew 'new build'
  $selfSwap = @{ 'claude-sg4' = @{ Bin = $bin; Serves = 'http://127.0.0.1:7781/v1/settings' }
    'sg4-control' = @{ Bin = $ctlBin; Serves = 'http://127.0.0.1:7791/v1/settings' } }
  $commit = 'abcdef1234567890'; $WhatIf = $false; $ReattachBudget = 600; $RoomName = 'claude-sg4'
  $heldMsg = 'failed - held'

  $script:asked = $null; $script:answer = $null; $script:back = $true; $script:waitedFor = $null
  $script:preflight = $null
  function Invoke-RestartInto([string]$Room, [string]$Exe, [string]$Token, [string]$Why) {
    $script:asked = @{ Room = $Room; Exe = $Exe; Token = $Token; Why = $Why }; $script:answer
  }
  function Wait-RoomAttached($After, $Seconds) { $script:waitedFor = $RoomName; if ($script:back) { @{ since = 'now' } } }
  function Test-RunnersSurvive([string]$Url) { $script:preflight = $Url; $true }
  function Get-StoppedCards([string]$Url) { '' }
  function Test-Unheld([string]$Url) { $script:unheldUrl = $Url; $true }
  foreach ($n in 'Stop-Room', 'Stop-Control', 'Start-Room', 'Start-Jobless', 'Install-Atrium', 'Stop-Hub') {
    Set-Item "Function:$n" ([scriptblock]::Create("`$script:started += '$n'"))
  }
  $script:started = @()

  $script:answer = [pscustomobject]@{ Ok = $true; Code = 202; Out = '{"scheduled":true}' }
  $r = Request-LocalRestartInto 'claude-sg4'
  Check 'claude-sg4 is asked through the hub by its own name' ($script:asked.Room -eq 'claude-sg4')
  Check 'with the build copied beside its binary as atrium.new.exe' (
    $script:asked.Exe -eq (Join-Path $bin 'atrium.new.exe') -and (Get-Content $script:asked.Exe) -eq 'new build')
  Check 'with the token from its config folder, trimmed' ($script:asked.Token -eq 'tok123')
  Check 'the ask names the commit' ($script:asked.Why -eq 'deploy abcdef12')
  Check 'the runners are read from its own preflight' ($script:preflight -eq 'http://127.0.0.1:7781/v1/preflight')
  Check 'the wait is for that room on the hub' ($script:waitedFor -eq 'claude-sg4')
  Check 'the hold is read from its own port' ($script:unheldUrl -eq 'http://127.0.0.1:7781/v1/hold')
  Check 'a room that keeps its runners reads success (runners kept)' ($r -eq 'success (runners kept)')
  Check 'nothing on this machine is stopped or started' ($script:started.Count -eq 0)
  Check 'the outer room name is left as it was' ($RoomName -eq 'claude-sg4')

  $script:asked = $null
  $r = Request-LocalRestartInto 'sg4-control'
  Check 'sg4-control with no token is not asked, and says where it looked' (
    $null -eq $script:asked -and $r -like "failed - could not read the room's restart token at*sg4-control*restart.token*")
  Check 'its build goes beside its own binary' (Test-Path (Join-Path $ctlBin 'atrium.new.exe'))

  $script:answer = [pscustomobject]@{ Ok = $false; Code = 404; Out = 'not found' }
  $r = Request-LocalRestartInto 'claude-sg4'
  Check 'a room too old for restart-into says to deploy it once by deploy-batch' ($r -like '*deploy it once with deploy-batch.ps1*404*')
  $script:answer = [pscustomobject]@{ Ok = $true; Code = 202; Out = '{}' }
  $script:back = $false
  $r = Request-LocalRestartInto 'claude-sg4'
  Check 'a room not back on the hub fails and points at restart.log' ($r -like 'failed - asked to restart but not back*restart.log')

  $WhatIf = $true; $script:asked = $null
  $r = Request-LocalRestartInto 'claude-sg4'
  Check 'under -WhatIf the room is not asked' ($null -eq $script:asked -and $r -eq 'success (WhatIf)')

  $wtRoot = $env:WORKTREE_ROOT
  $env:WORKTREE_ROOT = 'D:\worktrees\'
  Check 'the logs folder is WORKTREE_ROOT\hub\logs when it is set, as cardroot.StateDir' ((Get-AtriumLogsDir) -eq 'D:\worktrees\hub\logs')
  $env:WORKTREE_ROOT = ''
  Check 'else it is the atrium dir logs folder' ((Get-AtriumLogsDir) -eq 'C:\Users\claude\.atrium\logs')
  $env:WORKTREE_ROOT = $wtRoot

  $AtriumLogs = Join-Path $tmp 'logs'
  $RoomLogs = Join-Path $tmp 'roomlogs'
  New-Item -ItemType Directory $AtriumLogs, $RoomLogs | Out-Null
  $day = Join-Path $AtriumLogs "room-claude-sg4-$(Get-Date -Format yyyy-MM-dd).log"
  Check 'with no log at all the link has said nothing' ((Get-RoomLink) -eq '')
  $err = Join-Path $RoomLogs 'room.err'
  Set-Content $err @('2026/12/04 21:00:00 [room] start pid=1 reason="atrium room" by="" level=info',
    '2026/12/04 21:00:01 [link] attached to hub h as "claude-sg4"')
  Check 'a room on a build older than the day files is read from room.err' ((Get-RoomLink) -eq 'up')
  Add-Content $err '=== 2026-12-04T21:05:00.000-05:00 start pid=2'
  Check 'a new build that has only marked room.err has said nothing yet' ((Get-RoomLink) -eq '')
  (Get-Item $err).LastWriteTimeUtc = (Get-Date).ToUniversalTime().AddMinutes(-5)
  Check 'with no day file the link has said nothing' ((Get-RoomLink) -eq '')
  Set-Content $day @('t INFO [room] start pid=1 reason="atrium room" by="" level=info', 't INFO [link] attached to hub h as "claude-sg4"',
    't INFO [room] start pid=2 reason="atrium room" by="" level=info')
  Check 'an attach line from before the room last started is not read' ((Get-RoomLink) -eq '')
  Add-Content $day 't INFO [link] hub 127.0.0.1:7779: refused (trying again in 1s)'
  Check 'a fresh start that was refused reads down' ((Get-RoomLink) -eq 'down')
  Add-Content $day 't INFO [link] attached to hub h as "claude-sg4"'
  Set-Content (Join-Path $AtriumLogs "room-claude-sg4-two-$(Get-Date -Format yyyy-MM-dd).log") 't INFO [link] hub h: refused'
  Check 'a fresh room start finds its attach line in its own day file' ((Get-RoomLink) -eq 'up')

  $localRoomLink = ${function:Get-RoomLink}; $remote = @{}; $script:swapStart = (Get-Date).AddMinutes(-1)
  $localCommit = '1111111aaaaaaa'; $commit = '2222222bbbbbbb'; $HubRooms = 'http://hub/rooms'
  function Invoke-RestMethod { [pscustomobject]@{ rooms = @([pscustomobject]@{ name = 'sg4-control'; since = Get-Date; commit = '1111111aaaaaaa' }) } }
  $deployAst.FindAll({ param($x) $x -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $x.Name -eq 'Get-RoomLink' }, $true) |
    ForEach-Object { . ([scriptblock]::Create($_.Extent.Text)) }
  $RoomName = 'sg4-control'
  Check 'a local room built before HEAD is back when it runs the binary commit, not HEAD' ((Get-RoomLink) -eq 'up')
  $bin1 = Join-Path $tmp 'v.cmd'; Set-Content $bin1 "@echo off`r`necho commit   3333333ccccccc (modified)"
  Check 'Get-BinCommit reads the commit line of a binary' ((Get-BinCommit $bin1) -eq '3333333ccccccc')

  $deploy = Get-Content -Raw "$PSScriptRoot\atrium-deploy.ps1"
  Check 'claude-sg4 deploys by restart-into, and deploy-batch only for a service room' (
    $deploy -match "Request-LocalRestartInto 'claude-sg4'" -and $deploy -match '(?s)if \(Get-RoomService\) \{\s*&"\$PSScriptRoot\\deploy-batch\.ps1"')
  Check 'sg4-control deploys by restart-into unless it is a service' ($deploy -match "-not \(Get-ControlService\)\) \{\s*\`$results\['sg4-control'\] = Request-LocalRestartInto 'sg4-control'")
  Check 'claude-sg4 restarts before the hub' ($deploy.IndexOf("Request-LocalRestartInto 'claude-sg4'") -lt $deploy.IndexOf('deploy-hub-only.ps1" -WhatIf'))
  $hubOnly = Get-Content -Raw "$PSScriptRoot\deploy-hub-only.ps1"
  Check 'new contexts are waited out before the heads-up covers the boards' (
    $deploy.IndexOf('Wait-NewContextsDone') -ge 0 -and $deploy.IndexOf('Wait-NewContextsDone') -lt $deploy.IndexOf('Invoke-HeadsUp') -and
    $hubOnly.IndexOf('Wait-NewContextsDone') -lt $hubOnly.IndexOf('Invoke-HeadsUp'))
  Check 'nothing waits between the hub-only gate and the stop' (
    $hubOnly.Substring($hubOnly.IndexOf('Invoke-HeadsUp'), $hubOnly.IndexOf('Stop-Hub') - $hubOnly.IndexOf('Invoke-HeadsUp')) -notmatch 'Wait-')
} finally {
  Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
if ($fail) { Write-Host "$fail FAILED"; exit 1 }
Write-Host 'all passed'
