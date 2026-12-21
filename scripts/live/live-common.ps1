# Shared by the live scripts in this directory. Dot-source it:
#
#   . "$PSScriptRoot\live-common.ps1"
#
# These are this machine's deploy scripts, kept in the repo so they are reviewed and versioned. They are deployed by
# copying them over C:\Users\claude\.atrium2\scripts\.
#
# THE ONE BINARY IS ALSO THE HOOK BINARY. C:\Users\claude\.atrium\bin\atrium.exe is what every hook line in
# settings.json runs, several times a second, as well as the atrium (`run --no-room`) and the room (`room`). Two rules
# follow, and every script here keeps them:
#
#   1. A process is matched by its image directory AND its subcommand, never by image name. `Name='atrium.exe'` alone
#      would stop every hook in flight.
#   2. A new binary goes in by staging it as atrium.next.exe and swapping with two renames. A copy over the live name
#      fails while anything runs it, and would widen the gap a hook can land in from microseconds to the whole copy.

$AtriumBin    = 'C:\Users\claude\.atrium\bin\atrium.exe'
$AtriumBinDir = Split-Path $AtriumBin
$Repo         = 'D:\git\github\dovholuknf\atrium'
$AtriumNew    = [IO.Path]::Combine($Repo, 'build.claude\atrium.exe')
# Where the deploy looks for go when it is not on PATH. The one place to change it.
$GoFallbackBin = 'V:\work\tools\go\current\bin'
# A different build to deploy, for a -WhatIf rehearsal from another worktree.
if ($env:ATRIUM_NEW_BUILD) { $AtriumNew = $env:ATRIUM_NEW_BUILD }
$Base         = 'C:\Users\claude\.atrium2'
$HubDir       = Join-Path $Base 'hub'
# Every room on this machine is <root>\<room>: config (keys, database, what the room keeps beside it), logs, cards.
# `atrium room --root --name` finds it there. See internal/cli/roomlayout.go.
$AtriumRoot   = 'D:\atrium'
$HubHealth   = 'http://127.0.0.1:7778/_hub/health'
$HubRooms     = 'http://127.0.0.1:7778/_hub/rooms'
$HubInventory = 'http://127.0.0.1:7778/_hub/inventory'
# What the hub calls the room these scripts restart. A room COUNT says nothing about it: m1mini and sg4-wsl attach to
# the same hub, so "rooms >= 1" passed on 2026-09-29 17:05 while this room was being refused.
$RoomName     = 'claude-sg4'
$RoomLogs     = [IO.Path]::Combine($AtriumRoot, "$RoomName\logs")
# The atrium dir's logs folder, where the hub, each room and the pty host write their day files. Same rule as
# cardroot.StateDir: $WORKTREE_ROOT\hub when it is set.
function Get-AtriumLogsDir {
  if ($env:WORKTREE_ROOT) { return [IO.Path]::Combine($env:WORKTREE_ROOT.TrimEnd('\', '/'), 'hub\logs') }
  'C:\Users\claude\.atrium\logs'
}
$AtriumLogs   = Get-AtriumLogsDir
$RoomShutdown = 'http://127.0.0.1:7781/v1/shutdown'
$RoomHealth   = 'http://127.0.0.1:7781/v1/health'
# A request the room answers from its store. `/v1/health` and the hub's view of the room both answer while the store is
# frozen, which is how a deadlocked room was reported healthy on 2026-09-29.
$RoomServes   = 'http://127.0.0.1:7781/v1/settings'

# The sg4-control room: a second room on this machine, for the orchestrator. Its own binary directory on purpose, so
# Find-Atrium never matches it and a deploy of claude-sg4 never stops it. start-atrium-control.ps1 starts it.
$CtlBinDir    = 'C:\Users\claude\.atrium\ctl-bin'
$CtlName      = 'sg4-control'
$CtlLogs      = [IO.Path]::Combine($AtriumRoot, "$CtlName\logs")
$CtlHealth    = 'http://127.0.0.1:7791/v1/health'
$CtlShutdown  = 'http://127.0.0.1:7791/v1/shutdown'
$CtlServes    = 'http://127.0.0.1:7791/v1/settings'
# How each remote room is started, detached, over ssh: atrium-deploy.ps1 after a swap, start-atrium-remote.ps1 after a
# failure. A start that finds the room's port answering leaves it alone and exits. Each runs in the room's own folder,
# which the detached room inherits, never the ssh session's.
$winEnv ='$e = Join-Path $HOME ''.atrium\toolchain\room-env.ps1'' ; if (Test-Path $e) { . $e } ; ' +
  '$b = Join-Path $HOME ''.atrium\bin\atrium.exe'' ; Set-Location (Join-Path $HOME ''.atrium'') ; '
$sg3Detach = 'Set-Location C:/Users/claude/.atrium ; ' +
  'C:/Users/claude/.atrium/bin/atrium.exe room --detach --dir C:/Users/claude/.atrium/room ' +
  '--db C:/Users/claude/.atrium/atrium.db'
$macDetach = 'cd ~/.atrium && ~/.local/bin/atrium room --detach --dir /Users/claude/.atrium/room --db /Users/claude/.atrium/atrium.db ' +
  '--agent 127.0.0.1:7777 --http 127.0.0.1:7781'
$zrokEnv = '$e = Join-Path $HOME ''.atrium\toolchain\room-env.ps1'' ; if (Test-Path $e) { . $e } ; ' +
  '$b = Join-Path $HOME ''.atrium-zrok\bin\atrium.exe'' ; Set-Location (Join-Path $HOME ''.atrium-zrok'') ; '
$zrokDetach = '& $b room --detach --isolated --dir (Join-Path $HOME ''.atrium-zrok\room'') ' +
  '--db (Join-Path $HOME ''.atrium-zrok\atrium.db'') --agent 127.0.0.1:7787 --http 127.0.0.1:7791'
$RemoteStart = [ordered]@{
  'sg3'      = @{ Ssh = 'sg3'; Cmd = $sg3Detach }
  'sgg'      = @{ Ssh = 'sgg'; Cmd = $winEnv + '& $b room --detach' }
  'sgg-zrok' = @{ Ssh = 'sgg'; Cmd = $zrokEnv + $zrokDetach }
  'm1mini'   = @{ Ssh = 'm1mini'; Cmd = 'zsh -lic "' + $macDetach + '"' }
}
# The room's own PATH record, written by room-toolchain.ps1, so a start never leans on the profile of whoever ran it.
$ToolchainDir = Join-Path (Split-Path $AtriumBinDir) 'toolchain'

# The exact command lines. The hub's directory flag is --atrium-dir, because `run` also takes the room's --dir.
# The address rooms are told to dial: ATRIUM_LINK_ADVERTISE (host:port) when set, else this machine's IPv4 address on the
# interface of the default route, so a changed LAN address needs no edit here. A fixed address went stale on 2026-10-14.
function Get-LinkAdvertise {
  if ($env:ATRIUM_LINK_ADVERTISE) { return $env:ATRIUM_LINK_ADVERTISE }
  try {
    # Default routes by cost, skipping a tunnel (the ziti-edge-tunnel adapter, addresses in 100.64.0.0/10).
    $routes = Get-NetRoute -DestinationPrefix '0.0.0.0/0' -ErrorAction Stop |
      Sort-Object { $_.RouteMetric + $_.InterfaceMetric }
    foreach ($r in $routes) {
      if ((Get-NetAdapter -InterfaceIndex $r.InterfaceIndex -ErrorAction SilentlyContinue).Name -match 'ziti') { continue }
      $ip = Get-NetIPAddress -InterfaceIndex $r.InterfaceIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
        Where-Object { $_.IPAddress -notlike '169.254.*' -and $_.IPAddress -notmatch '^100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.' } |
        Select-Object -First 1 -ExpandProperty IPAddress
      if ($ip) { return "${ip}:7779" }
    }
  } catch { }
  # Not fatal: every live script dot-sources this, and only a direct room on another machine needs the address.
  Write-Warning 'cannot derive the hub link address from the default route; advertising 127.0.0.1:7779 (set ATRIUM_LINK_ADVERTISE=host:7779)'
  return '127.0.0.1:7779'
}
$LinkAdvertise = Get-LinkAdvertise
$HubArgs = @('run', '--no-room', '--addr', '127.0.0.1:7778', '--link', '0.0.0.0:7779',
  '--link-advertise', $LinkAdvertise, '--atrium-dir', $HubDir)
# The hub serves the board from the main checkout, so a board change merged to claude/main is live on a browser
# refresh with no build. The operator 2026-10-07: "i'd like this hub to be switched over to allowing live edits".
$HubArgs += @('--board', [IO.Path]::Combine($Repo, 'internal\api\web'))
# One board view per worker worktree under D:\worktrees, at http://<worktree-folder>.localhost:7778/, so several UI changes
# are live side by side.
$HubArgs += @('--board-views', 'D:\worktrees')
# The hub's ziti transports are settings in the gear, and these flags SEED them: a flag wins for that run, and the first
# change made in the gear replaces it. They stay here so a hub with no stored settings still binds all three, since
# m1mini and sg3 attach over ziti only. The identity is enrolled outside the repo and never committed. Only added while
# it is there, and a controller that is down leaves the hub up on direct. See docs/changes/f-hub-transport-settings.md.
$HubZitiIdentity = 'C:\Users\claude\.ziti\identities\atrium\atrium-hub-sg4.json'
if (Test-Path $HubZitiIdentity) {
  $HubArgs += @('--transport', 'direct,ziti', '--atrium-identity', $HubZitiIdentity, '--atrium-service', 'atrium-hub')
  $HubArgs += @('--board-transport', 'ziti', '--board-service', 'atrium-board')
  $HubArgs += @('--ci-hook-service', 'ziti-hook')
}
$RoomArgs = @('room', '--root', $AtriumRoot, '--name', $RoomName, '--http', '127.0.0.1:7781', '--agent', '127.0.0.1:7777')

# $WhatIf is set by the script that dot-sources this, from its own -WhatIf switch.
if (-not (Test-Path variable:WhatIf)) { $WhatIf = $false }

# Say logs a line and shows it. To the host, not the pipeline, so a function that says something still returns
# only what it returns.
function Say($m) {
  $line = "$(Get-Date -Format o)  $LiveTag $m"
  if ($WhatIf) { Write-Host $line; return }
  $line | Tee-Object -FilePath $LiveLog -Append | Write-Host
}

# Send-CardSay says $Text to a card through the hub, which routes `card@room`, and answers whether it was heard. A bare
# card id means the local room. Retried while the hub or the room is coming back: a 4xx is an answer, not an outage.
# ATRIUM_LIVE_SAY_URL stands in for the hub's /v1/say, for tests.
function Send-CardSay([string]$To, [string]$Text, [int]$Tries = 30, [int]$Delay = 10) {
  $card, $room = $To -split '@', 2
  if (-not $room) { $room = 'sg4-control' }
  $uri = if ($env:ATRIUM_LIVE_SAY_URL) { $env:ATRIUM_LIVE_SAY_URL } else { 'http://127.0.0.1:7778/v1/say' }
  $body = @{ to = $card; from = 'atrium-deploy'; text = $Text; kind = 'fyi'; wake = $true } | ConvertTo-Json -Compress
  $last = ''
  for ($i = 0; $i -lt $Tries; $i++) {
    try {
      $null = Invoke-RestMethod -Method Post -Uri $uri -ContentType 'application/json' `
        -Headers @{ 'X-Atrium-Room' = $room } -Body $body -TimeoutSec 15
      Say "result said to $To"
      return $true
    } catch {
      $last = $_.Exception.Message
      $code = if ($_.Exception.Response) { [int]$_.Exception.Response.StatusCode } else { 0 }
      if ($code -ge 400 -and $code -lt 500) { break }
      if ($i -lt $Tries - 1) { Start-Sleep -Seconds $Delay }
    }
  }
  Say "could not say the result to ${To}: $last"
  return $false
}

# Get-DetachedArgv is the argv of the hidden child that carries on a deploy after the card that started it ends its turn.
# It forwards every parameter that was bound, so a switch added later is not dropped. -Rooms is the resolved list, and
# -WhatIf is never forwarded: a dry run does not detach.
function Get-DetachedArgv([string]$Script, [string[]]$Rooms, [string]$ReportTo, [hashtable]$Bound) {
  $argv = @('-NoProfile', '-File', $Script, '-Rooms', ($Rooms -join ','), '-Detached')
  if ($ReportTo) { $argv += '-ReportTo', $ReportTo }
  foreach ($k in ($Bound.Keys | Sort-Object)) {
    if ($k -in 'Rooms', 'ReportTo', 'Detached', 'WhatIf') { continue }
    $v = $Bound[$k]
    if ($v -is [switch]) { if ($v.IsPresent) { $argv += "-$k" } }
    else { $argv += "-$k", [string]$v }
  }
  return $argv
}

# Wait-NewContextsDone holds a deploy while any card has a new context under way, the way the restart gate holds it
# for a busy board. A restart cuts a clear off between its steps and leaves the card half cycled. Names each card
# while it waits. Returns $true when none is left, $false when -MaxSeconds ran out, and $true when the hub does not
# answer, since a hub that is down is not running a clear and a deploy held forever by it is worse.
$HubNewContexts = 'http://127.0.0.1:7778/_hub/new-contexts'
function Wait-NewContextsDone([int]$MaxSeconds = 1200) {
  $deadline = (Get-Date).AddSeconds($MaxSeconds)
  $said = ''
  while ($true) {
    try { $r = Invoke-RestMethod -Uri $HubNewContexts -TimeoutSec 15 } catch { return $true }
    $runs = @($r.under_way)
    if ($runs.Count -eq 0) { return $true }
    $names = ($runs | ForEach-Object { "$($_.name)@$($_.room) step $($_.n) of 3 ($($_.step))" }) -join ', '
    if ($names -ne $said) { Say "waiting for a new context to finish on: $names"; $said = $names }
    if ((Get-Date) -gt $deadline) { return $false }
    Start-Sleep -Seconds 5
  }
}

# Set-DeployHold sets the room's deploy hold, so every card's next gated call is refused with "end your turn and
# wait", and the room that comes back lifts it and types a continue line into each card that was working. A card idle
# at the time is left alone. Returns $true when the hold is on (or was already), $false when it could not be set.
$RoomHoldUrl = 'http://127.0.0.1:7781/v1/hold'
function Set-DeployHold([string]$Why = 'deploy-batch') {
  $body = @{ action = 'start'; by = 'deploy-batch'; whys = @($Why) } | ConvertTo-Json -Compress
  try {
    $null = Invoke-RestMethod -Method Post -Uri $RoomHoldUrl -ContentType 'application/json' -Body $body -TimeoutSec 15
    return $true
  } catch {
    if ($_.Exception.Response -and [int]$_.Exception.Response.StatusCode -eq 409) { Say 'the room is already held for a deploy'; return $true }
    Say "could not set the deploy hold: $($_.Exception.Message)"
    return $false
  }
}

# Test-RunnersSurvive says whether a stop of this room leaves every runner running, so a deploy hold has nothing to
# protect. It reads GET /v1/preflight: the pty host is on, it would not die with the room's task (in_job false), and no
# runner lives in the room's own process (one started before the setting went on does, and ends with it). Any doubt,
# an old room with no such route included, answers $false and the hold is kept.
$RoomPreflightUrl = 'http://127.0.0.1:7781/v1/preflight'
function Test-RunnersSurvive([string]$Url = $RoomPreflightUrl, [hashtable]$Headers = @{}) {
  try { $r = Invoke-RestMethod $Url -Headers $Headers -TimeoutSec 10 } catch { return $false }
  return [bool]($r.pty_host -and $r.pty_host.on -and -not $r.pty_host.in_job -and $r.runners -and $r.runners.in_process -eq 0)
}

# Get-StoppedCards says which cards a stop of this room ends, from GET /v1/preflight: the cards whose runner lives in
# the room's own process. A room too old to name them gives the count. Empty when none, or the room did not answer.
function Get-StoppedCards([string]$Url = $RoomPreflightUrl, [hashtable]$Headers = @{}) {
  try { $r = Invoke-RestMethod $Url -Headers $Headers -TimeoutSec 10 } catch { return '' }
  if (-not $r.runners -or -not $r.runners.in_process) { return '' }
  if ($r.runners.in_process_cards) { return "runners stopped: $(@($r.runners.in_process_cards) -join ', ')" }
  "$($r.runners.in_process) runner(s) stopped"
}

# Test-StopWouldRefuse says whether the room's plain shutdown would answer 409, which is what Stop-Room reports as
# REFUSED: the pty host is in the room task's job, so it would die with the room, and at least one runner lives in it.
# Asked before any hold is set, so a deploy that is going to refuse never holds the room. -KillRunners is not refused.
# An unreadable preflight answers $false: the stop itself still decides.
function Test-StopWouldRefuse([string]$Url = $RoomPreflightUrl, [hashtable]$Headers = @{}) {
  if ($KillRunners) { return $false }
  try { $r = Invoke-RestMethod $Url -Headers $Headers -TimeoutSec 10 } catch { return $false }
  return [bool]($r.pty_host -and $r.pty_host.on -and $r.pty_host.in_job -and $r.runners -and $r.runners.host -gt 0)
}

# Get-HostInJobLines is what a refused stop says, from a /v1/preflight body: the cause, the runner counts, and what to do.
# The cause is the room's own words when it gave them (it names the process that started it), else the plain one.
function Get-HostInJobLines($pf) {
  $cause = 'the pty host is inside a job object that refused breakaway, inherited from the process that started the room'
  if ($pf.pty_host -and $pf.pty_host.in_job_cause) { $cause = $pf.pty_host.in_job_cause }
  $held = 'unknown'; $local = 'unknown'
  if ($pf.runners) { $held = $pf.runners.host; $local = $pf.runners.in_process }
  @(
    "REFUSED: $cause, so this stop would end every runner and lose any text typed and not sent. nothing was stopped.",
    "  runners held by the pty host: $held, in the room's own process: $local. typed text is not exposed, so ask whoever is at the terminals.",
    '  to fix it for good: restart the room ONCE from a jobless start (start-atrium-room.ps1 from a shell atrium does not supervise), which ends the runners once and leaves the next pty host outside any job.',
    '  to end the runners now and restart anyway, run again with -KillRunners'
  )
}

# Wait-HoldQuiet waits for every held card to end its turn, the way `atrium deploy wait` does, up to -MaxSeconds.
# Names the cards still working while it waits. Returns $true when the room is quiet, $false when the bound ran out.
function Wait-HoldQuiet([int]$MaxSeconds = 300) {
  $deadline = (Get-Date).AddSeconds($MaxSeconds)
  $said = ''
  while ($true) {
    try { $r = Invoke-RestMethod -Uri $RoomHoldUrl -TimeoutSec 15 } catch { Say "could not read the hold: $($_.Exception.Message)"; return $false }
    $busy = @($r.busy)
    if ($busy.Count -eq 0) { return $true }
    $names = ($busy | ForEach-Object { $_.title }) -join ', '
    if ($names -ne $said) { Say "waiting for held cards to end their turn: $names"; $said = $names }
    if ((Get-Date) -gt $deadline) { Say "gave up waiting after $MaxSeconds seconds, still working: $names"; return $false }
    Start-Sleep -Seconds 5
  }
}

# Invoke-Step runs one step that changes something, or under -WhatIf says what it would do and changes nothing.
function Invoke-Step([string]$What, [scriptblock]$Do) {
  if ($WhatIf) { Say "WHATIF: $What"; return }
  Say $What
  & $Do
}

# Find-Atrium finds the atrium (`run`) or the room (`room`) by image directory and subcommand.
#
# THE DIRECTORY, NOT THE FILE. A hub-only deploy renames the file the room is running to atrium.old-<ts>.exe, and
# what Windows reports as that process's image path is not something to bet a second room on. Every image in
# .atrium\bin named atrium*.exe counts, and the subcommand picks which. atrium-control.exe runs ` control`, which
# matches neither.
function Find-Atrium([ValidateSet('run', 'room', 'ptyhost')][string]$Sub) {
  Get-CimInstance Win32_Process |
    Where-Object {
      $_.ExecutablePath -and
      ((Split-Path $_.ExecutablePath) -eq $AtriumBinDir) -and
      ((Split-Path $_.ExecutablePath -Leaf) -like 'atrium*.exe') -and
      ($_.CommandLine -match " `"?$Sub`"?( |$)")
    }
}

# Get-RoomService is the name of the Windows service that runs this room (`atrium service install`), or $null. A room
# that is a service is stopped and started through the SCM: a process kill would make the SCM restart or report it failed.
# $env:ATRIUM_ROOM_SERVICE names it, else the service whose command is this $AtriumBin running `room`.
function Get-RoomService {
  if ($env:ATRIUM_ROOM_SERVICE) { return $env:ATRIUM_ROOM_SERVICE }
  try {
    $bin = $AtriumBin -replace '/', '\'
    $s = Get-CimInstance Win32_Service -ErrorAction Stop |
      Where-Object { $_.PathName -like "*$bin*" -and $_.PathName -match ' "?room"?( |$)' } | Select-Object -First 1
    return $s.Name
  } catch { return $null }
}

# Get-ControlService is Get-RoomService for sg4-control: $env:ATRIUM_CONTROL_SERVICE, else the service whose command is
# ctl-bin's atrium.exe running `room`, or $null.
function Get-ControlService {
  if ($env:ATRIUM_CONTROL_SERVICE) { return $env:ATRIUM_CONTROL_SERVICE }
  try {
    $bin = (Join-Path $CtlBinDir 'atrium.exe') -replace '/', '\'
    $s = Get-CimInstance Win32_Service -ErrorAction Stop |
      Where-Object { $_.PathName -like "*$bin*" -and $_.PathName -match ' "?room"?( |$)' } | Select-Object -First 1
    return $s.Name
  } catch { return $null }
}

# Find-Control finds the sg4-control room by its own binary directory and the `room` subcommand.
function Find-Control {
  # ATRIUM_LIVE_FAKE_CONTROL=0 means none is running, for tests on a host where the real one is.
  if ($env:ATRIUM_LIVE_FAKE_CONTROL -eq '0') { return }
  Get-CimInstance Win32_Process |
    Where-Object {
      $_.ExecutablePath -and
      ((Split-Path $_.ExecutablePath) -eq $CtlBinDir) -and
      ($_.CommandLine -match ' "?room"?( |$)')
    }
}

# Find-Go puts go on this process's PATH and answers $null, or answers the one line that says where it looked. PATH first,
# then $GoFallbackBin. A caller with no go on its PATH (a detached worker) is told at once, not once per room later.
function Find-Go {
  if (Get-Command go -ErrorAction SilentlyContinue) { return $null }
  $exe = Join-Path $GoFallbackBin 'go.exe'
  if (Test-Path $exe) { $env:PATH = "$GoFallbackBin$([IO.Path]::PathSeparator)$env:PATH"; return $null }
  return "go not found: not on PATH, not at $exe"
}

# Clear-SessionEnv drops what a supervised session exports, so the processes started here do not inherit the
# session that ran the script. ATRIUM_LOCATION above all: a room keeps an inherited one, and would write its address
# to that file instead of the machine's one place.
function Clear-SessionEnv {
  foreach ($n in 'ATRIUM_LOCATION', 'ATRIUM_SHARED_LOCATION', 'ATRIUM_AGENT_NAME', 'ATRIUM_TASK_ID', 'ATRIUM_ROOM',
    'ATRIUM_RUNNER', 'ATRIUM_HOOK_EXE', 'ATRIUM_HUB_URL') {
    Remove-Item "Env:$n" -ErrorAction SilentlyContinue
  }
}

function Test-Up([string]$Url) {
  try { Invoke-RestMethod $Url -TimeoutSec 3 | Out-Null; return $true } catch { return $false }
}

# Wait-Hub waits for the atrium's health, and with -Rooms for at least that many attached rooms.
function Wait-Hub([int]$Seconds = 25, [int]$Rooms = 0) {
  $dl = (Get-Date).AddSeconds($Seconds)
  while ((Get-Date) -lt $dl) {
    try {
      $h = Invoke-RestMethod $HubHealth -TimeoutSec 3
      if ($h.ok -and $h.rooms -ge $Rooms) { return $h }
    } catch {}
    Start-Sleep -Milliseconds 600
  }
  return $null
}

# Get-BinLabel names a binary by what the FILE says it is, from `atrium version`: its commit (7 characters) and its
# board hash (8). Returns '' when the file cannot answer: it will not run, it is an old build with no `version`, or it
# reports no board hash. Never ask the hub. The hub reports the build it RUNS, and the file on disk can be newer when
# the room was deployed after the hub.
function Get-BinLabel([string]$Path) {
  $commit = ''; $board = ''
  try {
    foreach ($line in (& $Path version 2>$null)) {
      if ($line -match '^commit\s+([0-9a-f]{7,})') { $commit = $Matches[1].Substring(0, 7) }
      elseif ($line -match '^board\s+([0-9a-f]{8,})') { $board = $Matches[1].Substring(0, 8) }
    }
  } catch { return '' }
  if (-not $board) { return '' }
  if ($commit) { return "$commit-$board" }
  return $board
}

# Get-BinCommit is the commit a binary was stamped with, from its `version` output, or '' when it cannot say.
function Get-BinCommit([string]$Path) {
  try { foreach ($line in (& $Path version 2>$null)) { if ($line -match '^commit\s+([0-9a-f]{7,})') { return $Matches[1] } } } catch {}
  return ''
}

# Save-Revert keeps one copy of the outgoing binary under its own identity, for going back. A file that cannot say
# what it is gets unknown-<timestamp> and a warning, since a wrong name is worse than a plain one and a snapshot that
# cannot be labelled must not fail the deploy.
function Save-Revert {
  $label = Get-BinLabel $AtriumBin
  if (-not $label) {
    $label = "unknown-$(Get-Date -Format yyyyMMddHHmmss)"
    Say "WARNING: $AtriumBin did not answer 'atrium version'. revert snapshot is named $label"
  }
  $revert = Join-Path $AtriumBinDir "atrium.revert-$label.exe"
  Invoke-Step "copy $AtriumBin -> $revert (revert snapshot, $label)" { Copy-Item $AtriumBin $revert -Force }
  Get-ChildItem (Join-Path $AtriumBinDir 'atrium.revert-*.exe') | Where-Object FullName -ne $revert |
    ForEach-Object { $f = $_.FullName; Invoke-Step "remove old revert $f" { Remove-Item $f -Force } }
  return $revert
}

# Test-NewBuildStamped refuses a build that cannot name its commit. An unstamped build reports only its board hash,
# which does not change for a Go-only fix, so the deploy log and the next revert snapshot could not tell it from the
# build it replaced. That is how the snapshot taken on 2026-09-29 09:36 held the deadlocked build.
function Test-NewBuildStamped([string]$Path = $AtriumNew) {
  $label = Get-BinLabel $Path
  if ($label -notmatch '^[0-9a-f]{7}-') {
    Say "FATAL: $Path does not report a commit ('$label'). build it with -ldflags -X ...cli.Commit=<sha>"
    return $false
  }
  # A MODIFIED BUILD IS NOT ITS COMMIT, so the label above would name code that was never committed. Build with
  # build-deploy.ps1, which refuses anything but a clean claude/main and stamps the tree state. A build from before
  # that stamp existed counts untracked files and says modified regardless: rebuild it.
  $commitLine = @(& $Path version 2>$null) | Where-Object { $_ -match '^commit\s' } | Select-Object -First 1
  if ($commitLine -match '\(modified\)') {
    Say "FATAL: $Path says '$commitLine'. it carries uncommitted code, or predates the tree stamp and counted untracked files. build it with build-deploy.ps1"
    return $false
  }
  Say "new build is $label"
  return $true
}

# Get-RoomLink reads what the room says about its own link, from the last [link] attach or failure line since the room
# last started, in the newest of its day file, room.err and room.log: a build older than the day files logs to the
# latter two. Returns 'up', 'down' or '' when it has said neither yet. The room has no endpoint for this: /v1/settings
# and /v1/health answer from the room itself whether or not the hub has it.
function Get-RoomLink {
  $log = @((Get-RoomDayLog), (Join-Path $RoomLogs 'room.err'), (Join-Path $RoomLogs 'room.log')) |
    Where-Object { $_ -and (Test-Path -LiteralPath $_) } | Get-Item | Sort-Object LastWriteTimeUtc |
    Select-Object -Last 1 -ExpandProperty FullName
  if (-not $log) { return '' }
  $lines = @(Select-String -LiteralPath $log -Pattern '\[room\] start pid=|^=== \S+ start pid=|\[link\] (attached to hub|hub \S+: )')
  $last = $lines | Where-Object { $_.Line -match '\[link\] ' } | Select-Object -Last 1
  $start = $lines | Where-Object { $_.Line -match '\[room\] start pid=|^=== \S+ start pid=' } | Select-Object -Last 1
  if (-not $last -or ($start -and $start.LineNumber -gt $last.LineNumber)) { return '' }
  if ($last.Line -match '\[link\] attached to hub') { return 'up' }
  return 'down'
}

# Get-RoomDayLog is the newest of the room's day files, room-<name>-YYYY-MM-DD[.N].log under $AtriumLogs, or $null.
function Get-RoomDayLog {
  Get-ChildItem -LiteralPath $AtriumLogs -Filter "room-$RoomName-*.log" -ErrorAction SilentlyContinue |
    Where-Object { $_.Name -match "^room-$([regex]::Escape($RoomName))-\d{4}-\d{2}-\d{2}(\.\d+)?\.log$" } |
    Sort-Object LastWriteTimeUtc | Select-Object -Last 1 -ExpandProperty FullName
}

# Show-RoomLogTail says the last 20 lines of the room's newest day file, then of room.err, which keeps a crash, and
# room.log, where an older build logged.
function Show-RoomLogTail {
  foreach ($f in @((Get-RoomDayLog), (Join-Path $RoomLogs 'room.err'), (Join-Path $RoomLogs 'room.log'))) {
    if (-not $f -or -not (Test-Path -LiteralPath $f)) { continue }
    Say "  -- $f"
    Get-Content -LiteralPath $f -Tail 20 | ForEach-Object { Say "  $_" }
  }
}

# Get-HubRoom is this room's entry in the hub's own connection list, or $null.
function Get-HubRoom {
  try {
    (Invoke-RestMethod $HubRooms -TimeoutSec 3).rooms | Where-Object { $_.name -eq $RoomName } | Select-Object -First 1
  } catch { $null }
}

# Wait-RoomLinked polls the hub's connection list until the named room is on it, up to $Seconds. Returns '' when it is
# linked, else the sentence that says why not: the hub did not answer (the room is not to blame) or the room is absent.
function Wait-RoomLinked([string]$Name, [int]$Seconds = 30, [string]$Url = $HubRooms) {
  $dl = (Get-Date).AddSeconds($Seconds)
  $why = ''
  do {
    try {
      $on = @((Invoke-RestMethod $Url -TimeoutSec 3).rooms | ForEach-Object { $_.name })
      if ($on -contains $Name) { return '' }
      $why = "the hub is up but does not list it (it lists: $($on -join ', '))"
    } catch { $why = "the hub did not answer at $Url, so the link could not be checked" }
    if ((Get-Date) -lt $dl) { Start-Sleep 1 }
  } while ((Get-Date) -lt $dl)
  return $why
}

# How long a room must stay attached, and how long before its second health check. One constant for both.
$StaySeconds = 10

# How long a deploy waits for a room to reattach to the hub. A ziti reattach after a hub restart took about five minutes
# (sg3, 2026-10-15), so this accepts minutes and a verdict of failed means this budget ran out. The one place it is named.
$ReattachBudget = 600
$ReattachSayEvery = 15

# How long a deploy waits for a restarted hub to answer, per try. A hub merging branches or repacking answers late.
$HubBudget = 180
$HubTries = 3

# Confirm-HubUp answers the hub's health, waiting $Budget seconds per try. A hub process that is running is waited on
# again, never restarted: only a hub that is not running is started, through the task scheduler. $null when every try ran out.
function Confirm-HubUp([int]$Budget = $HubBudget, [int]$Tries = $HubTries) {
  for ($i = 1; $i -le $Tries; $i++) {
    $h = Wait-Hub $Budget
    if ($h) { return $h }
    if (Find-Atrium run | Select-Object -First 1) { Say "hub is running but not healthy after ${Budget}s (try $i of $Tries), waiting again" }
    elseif ($i -lt $Tries) { Say "hub is not running (try $i of $Tries), starting it again"; Start-Hub -ViaTask }
  }
  return $null
}

# How long a swap waits for the old room to let go of its store (atrium.db) after `atrium stop`. The port check passes
# while the process still holds the file, and the new room then exits "store held by another process" (sgg).
$StoreBudget = 120

# New-StoreWaitScript builds the remote snippet that waits for the old room to let go of its store, which is what
# matters, not the board port. $Kind is 'windows' (PowerShell) or 'mac' (zsh). $DbExpr is the db path as that shell
# writes it. It names what it waits on, and past $Budget seconds prints $StoreTimeout with the pid still holding the
# store and exits 4. Windows: the db opens exclusively. Mac: lsof lists no holder.
$StoreTimeout = 'STORE-WAIT-TIMEOUT'
function New-StoreWaitScript([string]$Kind, [string]$DbExpr, [int]$Budget = $StoreBudget) {
  if ($Kind -eq 'mac') {
    # No double quotes, $ or backticks: the Swap this lands in is itself inside zsh -lic "...", which the ssh shell
    # would expand first. $DbExpr is a plain path, ~ allowed.
    return 'echo ''waiting for the old room to release ' + $DbExpr + ' (up to ' + $Budget + 's)'' ; ' +
      'for i in {1..' + $Budget + '}; do lsof ' + $DbExpr + ' >/dev/null 2>&1 || break ; sleep 1 ; done ; ' +
      'if lsof ' + $DbExpr + ' >/dev/null 2>&1 ; then echo -n ''' + $StoreTimeout + ' '' ; ' +
      'lsof -t ' + $DbExpr + ' | tr ''\n'' '' '' ; echo ; exit 4 ; fi ; '
  }
  return '$db = ' + $DbExpr + ' ; $held = $true ; $n = 0 ; ' +
    '$pids = @(Get-CimInstance Win32_Process -Filter "Name like ''atrium%''" -EA SilentlyContinue | ' +
    'Where-Object { $_.CommandLine -match '' \x22?room'' } | ForEach-Object { $_.ProcessId }) ; ' +
    '"waiting for the old room (pid $($pids -join '','')) to release $db (up to ' + $Budget + 's)" ; ' +
    'while ($n -lt ' + $Budget + ') { ' +
    'if (-not (Test-Path -LiteralPath $db)) { $held = $false ; break } ; ' +
    'try { $f = [IO.File]::Open($db, ''Open'', ''ReadWrite'', ''None'') ; $f.Dispose() ; $held = $false ; break } catch {} ; ' +
    'Start-Sleep 1 ; $n++ } ; ' +
    'if ($held) { $still = @($pids | Where-Object { Get-Process -Id $_ -EA SilentlyContinue }) ; ' +
    '''' + $StoreTimeout + ' pid '' + ($still -join '','') ; exit 4 } ; '
}

# Wait-RoomAttached waits for THIS room to be attached, by name, on a connection made after $After, as the hub sees it
# AND as the room sees it, and then for it to STAY that way for $Hold seconds on the same connection. A five-second
# attach that the hub then refused passed the old check at 17:05:43 on 2026-09-29. Returns the hub's entry or $null.
function Wait-RoomAttached([datetime]$After, [int]$Seconds = 150, [int]$Hold = $StaySeconds) {
  $t0 = Get-Date
  $dl = $t0.AddSeconds($Seconds)
  $afterUtc = $After.ToUniversalTime()
  $nextSay = $t0
  while ((Get-Date) -lt $dl) {
    # Polling the hub is silent, and a ziti reattach takes minutes, so say where the wait stands every $ReattachSayEvery s.
    if ((Get-Date) -ge $nextSay) {
      Say "waiting for $RoomName to reattach ($([int]((Get-Date) - $t0).TotalSeconds)s of ${Seconds}s)"
      $nextSay = (Get-Date).AddSeconds($ReattachSayEvery)
    }
    $r = Get-HubRoom
    if ($r -and ([datetime]$r.since).ToUniversalTime() -ge $afterUtc -and (Get-RoomLink) -eq 'up') {
      $since = $r.since
      Say "room $RoomName attached since $since. holding ${Hold}s to see it stay"
      $held = $true
      $end = (Get-Date).AddSeconds($Hold)
      while ((Get-Date) -lt $end) {
        Start-Sleep -Seconds 5
        $now = Get-HubRoom
        $link = Get-RoomLink
        if (-not $now -or $now.since -ne $since -or $link -ne 'up') {
          Say "room $RoomName did not stay attached (hub: $(if ($now) { $now.since } else { 'gone' }), room link: $link)"
          $held = $false
          break
        }
      }
      if ($held) { Say "$RoomName reattached after $([int]((Get-Date) - $t0).TotalSeconds)s"; return $r }
    }
    Start-Sleep -Seconds 2
  }
  return $null
}

# Test-RoomServes asks the room for something it reads from its store, $Tries times over a few seconds.
function Test-RoomServes([int]$Tries = 3) {
  for ($i = 0; $i -lt $Tries; $i++) {
    try { Invoke-RestMethod $RoomServes -TimeoutSec 5 | Out-Null; return $true } catch { Start-Sleep -Seconds 1 }
  }
  return $false
}

# Install-Control puts the same build beside atrium.exe as atrium-control.exe, the copy `atrium control` runs from. An
# MCP client holds it open for as long as a session lives, so it is swapped as atrium.exe is: stage, rename the old one
# aside, rename the new one in. Best effort, because a deploy that already put the room's binary in place must not fail
# on it, and the control server says itself when it is older than its room. Returns $true when it is in place.
function Install-Control([string]$From = $AtriumNew) {
  $ctl = Join-Path $AtriumBinDir 'atrium-control.exe'
  $next = Join-Path $AtriumBinDir 'atrium-control.next.exe'
  $aside = Join-Path $AtriumBinDir "atrium-control.old-$(Get-Date -Format yyyyMMddHHmmss).exe"
  if (-not (Test-Path $From)) { Say "WARNING: no build at $From for atrium-control.exe"; return $false }
  Invoke-Step "copy $From -> $next (staged, nothing has it open)" { Copy-Item $From $next -Force }
  if ($WhatIf) {
    Say "WHATIF: rename $ctl -> $aside"
    Say "WHATIF: rename $next -> $ctl"
    return $true
  }
  if (Test-Path $ctl) {
    $moved = $false
    for ($i = 0; $i -lt 20 -and -not $moved; $i++) {
      try { Rename-Item $ctl $aside -ErrorAction Stop; $moved = $true } catch { Start-Sleep -Milliseconds 400 }
    }
    if (-not $moved) {
      Remove-Item $next -Force -ErrorAction SilentlyContinue
      Say "WARNING: could not rename $ctl aside. atrium-control.exe is left as it was"
      return $false
    }
  }
  $placed = $false
  for ($i = 0; $i -lt 20 -and -not $placed; $i++) {
    try { Rename-Item $next (Split-Path $ctl -Leaf) -ErrorAction Stop; $placed = $true }
    catch { Start-Sleep -Milliseconds 400 }
  }
  if (-not $placed) {
    if (Test-Path $aside) { Rename-Item $aside (Split-Path $ctl -Leaf) -ErrorAction SilentlyContinue }
    Say "WARNING: could not rename $next into place. the old atrium-control.exe is back"
    return $false
  }
  Say "renamed $ctl -> $aside, and $next -> $ctl"
  Get-ChildItem (Join-Path $AtriumBinDir 'atrium-control.old-*.exe') | Sort-Object LastWriteTime -Descending |
    Select-Object -Skip 3 | ForEach-Object { Remove-Item $_.FullName -Force -ErrorAction SilentlyContinue }
  return $true
}

# Install-Atrium stages the new build and swaps it in with two renames. Returns $true when it is in place.
#
# Retries each rename, because a hook starting at that instant can hold the name for a moment. The file moved aside is
# left for the prune below: a running room or a hook may still be executing it, which a rename permits and a delete
# would not.
function Install-Atrium([string]$From = $AtriumNew) {
  if (-not (Test-Path $From)) { Say "FATAL: no new build at $From"; return $false }
  $next = Join-Path $AtriumBinDir 'atrium.next.exe'
  $aside = Join-Path $AtriumBinDir "atrium.old-$(Get-Date -Format yyyyMMddHHmmss).exe"
  Invoke-Step "copy $From -> $next (staged, nothing has it open)" { Copy-Item $From $next -Force }
  if ($WhatIf) {
    Say "WHATIF: rename $AtriumBin -> $aside"
    Say "WHATIF: rename $next -> $AtriumBin"
    return $true
  }
  $moved = $false
  for ($i = 0; $i -lt 20 -and -not $moved; $i++) {
    try { Rename-Item $AtriumBin $aside -ErrorAction Stop; $moved = $true } catch { Start-Sleep -Milliseconds 400 }
  }
  if (-not $moved) { Say "FATAL: could not rename $AtriumBin aside. nothing changed"; return $false }
  $placed = $false
  for ($i = 0; $i -lt 20 -and -not $placed; $i++) {
    try { Rename-Item $next (Split-Path $AtriumBin -Leaf) -ErrorAction Stop; $placed = $true }
    catch { Start-Sleep -Milliseconds 400 }
  }
  if (-not $placed) {
    # Put the old one back. No file at the hook path is an outage for every hook on the machine.
    Rename-Item $aside (Split-Path $AtriumBin -Leaf) -ErrorAction SilentlyContinue
    Say "FATAL: could not rename $next into place. the old binary is back"
    return $false
  }
  Say "renamed $AtriumBin -> $aside, and $next -> $AtriumBin"
  # Best effort: an aside file something still runs cannot be deleted, and is left for next time.
  Get-ChildItem (Join-Path $AtriumBinDir 'atrium.old-*.exe') | Sort-Object LastWriteTime -Descending |
    Select-Object -Skip 3 | ForEach-Object { Remove-Item $_.FullName -Force -ErrorAction SilentlyContinue }
  $null = Install-Control $From
  return $true
}

# Stop-Room asks the room to wind down so it parks its runners and saves what to reopen, and forces only after the wait.
# The room first asks each working card to wrap up and queues a wake on it (r-graceful-room-restart), bounded by its
# restart_wrap_wait_s setting, so the force waits that long plus 45s. -Immediate on the calling script ($Immediate)
# posts ?now=1 and skips the wrap-up.
function Get-WrapWait([string]$Url = $RoomServes) {
  try { return [int](Invoke-RestMethod $Url -TimeoutSec 5).restart_wrap_wait_s } catch { return 300 }
}
#
# A 409 from the room, with preflight saying in_job, means the pty host would die with the room's task, so this stop
# would end every runner and whatever is typed and unsent in them. That is never done on its own: Stop-Room says so,
# changes nothing and returns $false, and the caller stops. Only -KillRunners on the calling script ($KillRunners) posts
# {"runners":true}. Any other 409 is refused the same way, with the room's own words.
function Invoke-ShutdownPost([string]$Uri, [string]$Body) {
  if ($Body) { Invoke-RestMethod $Uri -Method Post -ContentType 'application/json' -Body $Body -TimeoutSec 8 | Out-Null }
  else { Invoke-RestMethod $Uri -Method Post -TimeoutSec 8 | Out-Null }
}
function Get-ShutdownStatus($err) {
  if ($err.Exception.Response) { return [int]$err.Exception.Response.StatusCode }
  return 0
}
function Stop-Room {
  $svc = Get-RoomService
  if ($svc) {
    Invoke-Step "stop room service ${svc}: net stop, which is the room's own graceful stop" { net.exe stop $svc | ForEach-Object { Say $_ } }
    return $true
  }
  $room = Find-Atrium room
  if (-not $room) { Say 'no running room found'; return $true }
  $post = $RoomShutdown
  $wait = 45
  if ($Immediate) { $post = "$RoomShutdown`?now=1" } else { $wait = 45 + (Get-WrapWait) }
  $script:StopRoomRefused = $false
  foreach ($p in $room) {
    Invoke-Step "stop room pid $($p.ProcessId): POST $post, wait up to ${wait}s, then force" {
      try { Invoke-ShutdownPost $post '' }
      catch {
        Say "room shutdown post: $($_.Exception.Message)"
        if ((Get-ShutdownStatus $_) -eq 409) {
          if ($_.ErrorDetails -and $_.ErrorDetails.Message) { Say "the room answered: $($_.ErrorDetails.Message.Trim())" }
          try {
            $pf = Invoke-RestMethod $RoomPreflightUrl -TimeoutSec 5
          } catch {
            $pf = $null
            Say "could not read $RoomPreflightUrl for the runner counts: $($_.Exception.Message)"
          }
          # A 409 is also a pty host restart or another stop in flight, which --runners would join.
          if (-not ($pf -and $pf.pty_host -and $pf.pty_host.in_job)) {
            $script:StopRoomRefused = $true
            Say 'REFUSED: the room answered 409 and its preflight does not say the pty host is in a job, so it is busy with what it named above. nothing was stopped. let that finish, then run this again'
          } elseif ($KillRunners) {
            Say 'the pty host would die with the room. -KillRunners was passed, stopping with --runners'
            try { Invoke-ShutdownPost $post '{"runners":true}' }
            catch { Say "room shutdown post: $($_.Exception.Message)" }
          } else {
            $script:StopRoomRefused = $true
            foreach ($line in (Get-HostInJobLines $pf)) { Say $line }
          }
        }
      }
      if ($script:StopRoomRefused) { return }
      Say "waiting up to ${wait}s for room pid $($p.ProcessId) to exit while its cards wrap up"
      try { Wait-Process -Id $p.ProcessId -Timeout $wait -ErrorAction Stop } catch {}
      if (Get-Process -Id $p.ProcessId -ErrorAction SilentlyContinue) {
        Say "room still up after ${wait}s, force stop"
        Stop-Process -Id $p.ProcessId -Force
      }
    }
    if ($script:StopRoomRefused) { return $false }
  }
  return $true
}

# Stop-Control winds the sg4-control room down the same way Stop-Room does claude-sg4.
function Stop-Control {
  $svc = Get-ControlService
  if ($svc) {
    Invoke-Step "stop sg4-control service ${svc}: net stop, which is the room's own graceful stop" { net.exe stop $svc | ForEach-Object { Say $_ } }
    return
  }
  $ctl = Find-Control
  if (-not $ctl) { Say 'no running sg4-control room found'; return }
  $post = $CtlShutdown
  $wait = 45
  if ($Immediate) { $post = "$CtlShutdown`?now=1" } else { $wait = 45 + (Get-WrapWait $CtlServes) }
  foreach ($p in $ctl) {
    Invoke-Step "stop sg4-control pid $($p.ProcessId): POST $post, wait up to ${wait}s, then force" {
      try { Invoke-RestMethod $post -Method Post -TimeoutSec 8 | Out-Null }
      catch { Say "sg4-control shutdown post: $($_.Exception.Message)" }
      try { Wait-Process -Id $p.ProcessId -Timeout $wait -ErrorAction Stop } catch {}
      if (Get-Process -Id $p.ProcessId -ErrorAction SilentlyContinue) {
        Say "sg4-control still up after ${wait}s, force stop"
        Stop-Process -Id $p.ProcessId -Force
      }
    }
  }
}

# Stop-Hub stops the atrium. It holds nothing, so a hard stop is fine.
# Invoke-HeadsUp tells every open board the hub restarts in 10 seconds and returns $true on go. It does not wait for an idle
# board, and a pause from a board holds it until resumed. A board shows it only with the restart heads-up switched on.
function Invoke-HeadsUp {
  try { $st = Invoke-RestMethod -Uri 'http://127.0.0.1:7778/_hub/restart' -TimeoutSec 5 } catch { $st = $null }
  if (-not ($st -and $st.watching)) { Say 'gate: no board has the restart heads-up on, restarting as before'; return $true }
  &'D:\git\github\dovholuknf\atrium\scripts\hub-restart-gate.ps1' -Idle 0.001 -Countdown 10 | ForEach-Object { Say "gate: $_" }
  return ($LASTEXITCODE -eq 0)
}

function Stop-Hub {
  $hub = Find-Atrium run
  if (-not $hub) { Say 'no running hub found'; return }
  foreach ($p in $hub) {
    Invoke-Step "stop hub pid $($p.ProcessId)" {
      Stop-Process -Id $p.ProcessId -Force
      try { Wait-Process -Id $p.ProcessId -Timeout 10 -ErrorAction Stop } catch {}
    }
  }
}

# Backup moves the previous run's log aside, so the next one starts empty and no copy repeats the history. -Keep prunes
# to the newest that many rotations.
function Backup([string]$Name, [string]$Dir = $Base, [int]$Keep = 0) {
  $p = Join-Path $Dir $Name
  if (Test-Path $p) {
    Invoke-Step "move $p to $Name.<timestamp>" {
      Move-Item $p (Join-Path $Dir "$Name.$(Get-Date -Format yyyyMMdd-HHmmss)") -Force
      if ($Keep -gt 0) {
        Get-ChildItem $Dir -Filter "$Name.*" | Sort-Object LastWriteTime -Descending | Select-Object -Skip $Keep |
          ForEach-Object { Remove-Item $_.FullName -Force -ErrorAction SilentlyContinue }
      }
    }
  }
}

# Get-LiveHosts reads ATRIUM_HOSTS for a hub or room the deploy starts: the User value, else the Machine one, never the
# caller's. It returns the value ($null when unset at both) and the scope it came from. -Read is a seam for the test.
function Get-LiveHosts([scriptblock]$Read) {
  if (-not $Read) { $Read = { param($scope) [Environment]::GetEnvironmentVariable('ATRIUM_HOSTS', $scope) } }
  foreach ($scope in 'User', 'Machine') {
    $v = & $Read $scope
    if ($v) { return [pscustomobject]@{ Value = $v; Scope = $scope } }
  }
  return [pscustomobject]@{ Value = $null; Scope = $null }
}

# Get-LiveHostsSaid is the line the deploy log and hub.err carry for what Get-LiveHosts found.
function Get-LiveHostsSaid($h) {
  if ($h.Value) { return "ATRIUM_HOSTS=$($h.Value), from the $($h.Scope) environment" }
  return 'ATRIUM_HOSTS unset in the User and Machine environments'
}

# Set-LiveHosts applies Get-LiveHosts to this process, which a child inherits.
function Set-LiveHosts($h) {
  if ($h.Value) { $env:ATRIUM_HOSTS = $h.Value } else { Remove-Item Env:ATRIUM_HOSTS -ErrorAction SilentlyContinue }
}

# Initialize-LiveSpawn loads the Win32 calls the starts and the job checks below make.
function Initialize-LiveSpawn {
  if (-not ('AtriumLive.Spawn' -as [type])) {
    Add-Type -Namespace AtriumLive -Name Spawn -MemberDefinition @'
[StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
public struct STARTUPINFO { public int cb; public string lpReserved, lpDesktop, lpTitle; public int dwX, dwY, dwXSize,
  dwYSize, dwXCountChars, dwYCountChars, dwFillAttribute, dwFlags; public short wShowWindow, cbReserved2;
  public System.IntPtr lpReserved2, hStdInput, hStdOutput, hStdError; }
[StructLayout(LayoutKind.Sequential)]
public struct PROCESS_INFORMATION { public System.IntPtr hProcess, hThread; public int dwProcessId, dwThreadId; }
[DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
public static extern bool CreateProcessW(string app, System.Text.StringBuilder cmd, System.IntPtr pa, System.IntPtr ta,
  bool inherit, uint flags, System.IntPtr env, string cwd, ref STARTUPINFO si, out PROCESS_INFORMATION pi);
[DllImport("kernel32.dll")] public static extern bool CloseHandle(System.IntPtr h);
[DllImport("kernel32.dll", SetLastError = true)]
public static extern System.IntPtr OpenProcess(uint access, bool inherit, int pid);
[DllImport("kernel32.dll", SetLastError = true)]
public static extern bool IsProcessInJob(System.IntPtr process, System.IntPtr job, out bool result);
'@
  }
  # A .NET type cannot be redefined in a running shell, so one that compiled an older Spawn keeps its old members.
  if (-not [AtriumLive.Spawn].GetMethod('IsProcessInJob')) {
    throw 'AtriumLive.Spawn in this shell is from an older live-common.ps1 and cannot be reloaded. open a fresh pwsh and run this again'
  }
}

# Start-Breakaway starts a command line OUTSIDE any job object this process is in: CREATE_BREAKAWAY_FROM_JOB, no
# window, its own process group, this process's environment. Start-Process cannot do it, so a hub started that way
# belonged to the job of the room whose shell ran the script, and died when that room was stopped (2026-10-14).
# Returns the new pid. Throws when the job does not allow breakaway, rather than start something that would not
# outlive it. Dir is its working directory.
function Start-Breakaway([string]$CommandLine, [string]$Dir) {
  Initialize-LiveSpawn
  $si = New-Object AtriumLive.Spawn+STARTUPINFO
  $si.cb = [Runtime.InteropServices.Marshal]::SizeOf($si)
  $pi = New-Object AtriumLive.Spawn+PROCESS_INFORMATION
  # CREATE_BREAKAWAY_FROM_JOB | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW
  $flags = 0x01000000 -bor 0x00000200 -bor 0x08000000
  $sb = New-Object Text.StringBuilder $CommandLine
  if (-not [AtriumLive.Spawn]::CreateProcessW([NullString]::Value, $sb, [IntPtr]::Zero, [IntPtr]::Zero, $false, $flags, [IntPtr]::Zero,
      $Dir, [ref]$si, [ref]$pi)) {
    throw "could not start outside the job object, Win32 error $([Runtime.InteropServices.Marshal]::GetLastWin32Error()): $CommandLine"
  }
  [AtriumLive.Spawn]::CloseHandle($pi.hProcess) | Out-Null
  [AtriumLive.Spawn]::CloseHandle($pi.hThread) | Out-Null
  return $pi.dwProcessId
}

# Test-ProcessInJob says whether a process is inside ANY job object, which is what ending the terminal tab that started it
# ends. $null when it cannot be asked. CREATE_BREAKAWAY_FROM_JOB leaves only the innermost job, so a process it started
# can still be in the one above (2026-10-20: the room and its pty host, started from a Windows Terminal tab).
function Test-ProcessInJob([int]$ProcId) {
  Initialize-LiveSpawn
  $h = [AtriumLive.Spawn]::OpenProcess(0x1000, $false, $ProcId)
  if ($h -eq [IntPtr]::Zero) { return $null }
  try {
    $in = $false
    if ([AtriumLive.Spawn]::IsProcessInJob($h, [IntPtr]::Zero, [ref]$in)) { return $in }
    return $null
  } finally { [AtriumLive.Spawn]::CloseHandle($h) | Out-Null }
}

# Get-StartRoute picks how a detached process is started. A caller already inside a job starts it through the task
# scheduler, then WMI: CreateProcess with breakaway only escapes the innermost job, and on 2026-11-09 a start from a
# card on sg4 still landed in that card's job, so the deployed sg4-control died with it. Outside any job the cheaper
# breakaway start is enough.
function Get-StartRoute($InJob) { if ($InJob -or $null -eq $InJob) { 'task' } else { 'breakaway' } }

# Start-Task runs the launch script once, now, as the scheduled task atrium-live-<Tag>: this user, no trigger (never at
# boot, logon or on a repeat, which rooms must not have), no time limit, and a headless console so no window opens. The
# task is deleted once its run has begun, which leaves the run going. The process belongs to the scheduler and never to
# the shell that ran this. schtasks, not the ScheduledTasks cmdlets, which go through CIM as WMI does. Throws when the
# task could not be registered or started.
function Start-Task([string]$Launch, [string]$Tag) {
  $name = "atrium-live-$Tag"
  $who = [Security.SecurityElement]::Escape([Security.Principal.WindowsIdentity]::GetCurrent().Name)
  $arg = [Security.SecurityElement]::Escape("--headless cmd.exe /c `"$Launch`"")
  $xml = [IO.Path]::ChangeExtension($Launch, 'xml')
  Set-Content -LiteralPath $xml -Encoding Unicode -Value @"
<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Principals><Principal id="Author"><UserId>$who</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>Parallel</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Hidden>true</Hidden>
    <Enabled>true</Enabled>
  </Settings>
  <Actions Context="Author"><Exec><Command>conhost.exe</Command><Arguments>$arg</Arguments></Exec></Actions>
</Task>
"@
  try {
    $o = schtasks.exe /Create /F /TN $name /XML $xml 2>&1
    if ($LASTEXITCODE -ne 0) { throw "schtasks /Create: $o" }
    $o = schtasks.exe /Run /TN $name 2>&1
    if ($LASTEXITCODE -ne 0) { throw "schtasks /Run: $o" }
    # 267011 is "has not yet run": an interactive-only task waits forever when this user is not logged on at the console.
    $st = $null
    for ($i = 0; $i -lt 40; $i++) {
      $st = schtasks.exe /Query /TN $name /V /FO CSV 2>$null | ConvertFrom-Csv | Select-Object -First 1
      if ($st.Status -eq 'Running' -or ($st.'Last Result' -and $st.'Last Result' -ne '267011')) { break }
      Start-Sleep -Milliseconds 250
    }
    if ($st.Status -ne 'Running' -and (-not $st -or -not $st.'Last Result' -or $st.'Last Result' -eq '267011')) {
      throw "task $name did not run in 10s (status '$($st.Status)', last result '$($st.'Last Result')'). it runs only while this user is logged on at the console"
    }
  } finally {
    $null = schtasks.exe /Delete /TN $name /F 2>&1
    Remove-Item -LiteralPath $xml -ErrorAction SilentlyContinue
  }
  return $name
}

# Test-InteractiveLogon says whether this user is logged on interactively, which Start-Task's InteractiveToken task needs
# to run at all. Without it the task sits at 267011 for the whole 10s Start-Task waits, and a hub stays down that long.
# A host with no quser answers $true, so the task is still tried.
function Test-InteractiveLogon {
  try { $null = & quser.exe $env:USERNAME 2>&1 } catch { return $true }
  return $LASTEXITCODE -eq 0
}

# Start-Wmi starts a command line through Win32_Process Create: WmiPrvSE is its parent, so it is in no job of ours and
# survives the terminal that ran the script. Hidden. Returns the pid, throws when WMI refuses.
function Start-Wmi([string]$CommandLine) {
  # CREATE_BREAKAWAY_FROM_JOB | CREATE_NEW_PROCESS_GROUP, so the child leaves any job WMI's host or the caller put it in.
  foreach ($flags in 0x01000200, 0) {
    $prop = @{ ShowWindow = [uint16]0 }
    if ($flags) { $prop.CreateFlags = [uint32]$flags }
    $si = New-CimInstance -ClassName Win32_ProcessStartup -ClientOnly -Property $prop
    $r = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{ CommandLine = $CommandLine; ProcessStartupInformation = $si }
    if ($r.ReturnValue -eq 0) { return [int]$r.ProcessId }
    if ($flags) { Say "WARNING: WMI refused breakaway from the job ($($r.ReturnValue)). starting without it" }
  }
  throw "Win32_Process Create returned $($r.ReturnValue): $CommandLine"
}

# New-LaunchScript writes the .cmd a WMI start runs: WMI hands the child no copy of this process's environment, so the
# ATRIUM_* variables it needs (ATRIUM_HOSTS, ATRIUM_DEBUG_INPUTLAG, ATRIUM_PRIORITY) are set in the script, and nothing
# else is, so no credential in this shell is written to disk. A value that cannot sit inside set "..." is skipped. Dir,
# when given, is where the command runs.
function New-LaunchScript([string]$Path, [string]$Command, [string[]]$PathRecord = @(), [string]$Dir) {
  $lines = @('@echo off')
  if ($Dir) { $lines += ('cd /d "{0}"' -f $Dir) }
  foreach ($e in (Get-ChildItem Env: | Where-Object { $_.Name -like 'ATRIUM_*' })) {
    if ($e.Value -match '["\r\n]') { continue }
    $lines += ('set "{0}={1}"' -f $e.Name, ($e.Value -replace '%', '%%'))
  }
  $dirs = @($PathRecord | Where-Object { $_ -notmatch '["\r\n]' } | ForEach-Object { $_ -replace '%', '%%' })
  if ($dirs) { $lines += ('set "PATH={0};%PATH%"' -f ($dirs -join ';')) }
  $lines += $Command
  Set-Content -Path $Path -Value $lines -Encoding ASCII
}

# Get-PathRecord answers the folders in the room's path.txt, go and jq among them, or none when there is no record.
function Get-PathRecord([string]$Dir = $ToolchainDir) {
  $f = Join-Path $Dir 'path.txt'
  if (-not (Test-Path -LiteralPath $f)) { return @() }
  return @(Get-Content -LiteralPath $f | ForEach-Object { $_.Trim() } | Where-Object { $_ })
}

# Get-LoginPath answers Machine then User PATH from the registry, expanded and deduped, because a WMI child's %PATH% is
# Machine only and claude and codex live on the User one.
function Get-LoginPath {
  $out = @()
  foreach ($k in 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment', 'HKCU:\Environment') {
    $v = (Get-Item -LiteralPath $k -ErrorAction SilentlyContinue).GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    $out += @($v -split ';' | ForEach-Object { [Environment]::ExpandEnvironmentVariables($_.Trim()) } | Where-Object { $_ })
  }
  return @($out | Select-Object -Unique)
}

# Start-Jobless starts "<exe> args" with no job object over it, by the route Get-StartRoute picks, and says when the
# result is still in one. The process writes its own logs (--log-dir) and runs in Dir, its root folder and never the
# caller's, since a card launch with no usable repo falls back to it. Returns the pid of what it started, 0 for a task.
# Throws when there is no Dir or no route could start it.
function Start-Jobless([string]$Command, [string]$Tag, [string]$Dir, [switch]$ViaTask) {
  if (-not $Dir) { throw "no working directory given for $Tag" }
  $route = if ($ViaTask) { 'task' } else { Get-StartRoute (Test-ProcessInJob $PID) }
  if ($route -eq 'task' -and -not (Test-InteractiveLogon)) {
    Say "$env:USERNAME is not logged on interactively, so a task would never run. starting $Tag through WMI"
    $route = 'wmi'
  }
  $record = Get-PathRecord
  if ($record) {
    Say "$Tag gets the room's PATH record first: $($record -join ';')"
    $env:Path = (@($record) + @($env:Path -split ';' | Where-Object { $_ -and $record -notcontains $_ })) -join ';'
  } else {
    Say "no PATH record at $(Join-Path $ToolchainDir 'path.txt'), so $Tag gets no go or jq it did not inherit. room-toolchain.ps1 writes one"
  }
  $procId = $null
  # A new name per start, the old ones gone: cmd.exe rereads a running batch file at its byte offset, so a rewrite in
  # place had the previous start's cmd run the new command line once its room stopped, from the binary not yet swapped.
  Get-ChildItem -LiteralPath $Base -Filter "launch-$Tag*.cmd" -ErrorAction SilentlyContinue |
    Where-Object { $_.Name -match "^launch-$([regex]::Escape($Tag))(-\d{17})?\.cmd$" } |
    ForEach-Object { Remove-Item -LiteralPath $_.FullName -Force -ErrorAction SilentlyContinue }
  $launch = Join-Path $Base "launch-$Tag-$(Get-Date -Format yyyyMMddHHmmssfff).cmd"
  if ($route -ne 'breakaway') {
    $login = @(Get-LoginPath | Where-Object { $record -notcontains $_ })
    New-LaunchScript $launch $Command (@($record) + $login) $Dir
  }
  if ($route -eq 'task') {
    try {
      $task = Start-Task $launch $Tag
      Say "$Tag started through the task scheduler as task $task, outside this shell's job"
      return 0
    } catch {
      Say "WARNING: could not start $Tag through the task scheduler ($($_.Exception.Message)). trying WMI"
      $route = 'wmi'
    }
  }
  if ($route -eq 'wmi') {
    try {
      $procId = Start-Wmi "cmd.exe /c `"$launch`""
    } catch {
      Say "WARNING: could not start $Tag through WMI ($($_.Exception.Message)). falling back to breakaway, which leaves it in any outer job"
    }
  }
  if ($null -eq $procId) { $procId = Start-Breakaway $Command $Dir }
  $in = Test-ProcessInJob $procId
  if ($in) {
    Say "$Tag started as pid $procId (route $route), in a job object. whether that job can end it is what the room's /v1/preflight pty_host.in_job says"
  } elseif ($null -eq $in) {
    Say "$Tag started as pid $procId (route $route). whether it is in a job could not be read"
  } else {
    Say "$Tag started as pid $procId (route $route), in no job object"
  }
  return $procId
}

# Start-Hub starts the atrium detached, which appends to hub.out and hub.err itself so the caller's output can end.
#
# ATRIUM_HOSTS FROM THE USER ENVIRONMENT (Machine when User is unset), never the caller's. It names the extra
# hosts the board answers to, the zrok share's among them, and a deploy started from a session that lacks it
# brought the hub up without it (2026-09-30 19:09, the share broke). Unset in both environments means unset for the
# hub too. The value used is logged here and in hub.err. @runtime's r-new-hosts-setting, a stored setting, replaces
# this.
function Start-Hub([switch]$ViaTask) {
  $line = "`"$AtriumBin`" $($HubArgs -join ' ') --log-dir $Base"
  $h = Get-LiveHosts
  $said = Get-LiveHostsSaid $h
  Say $said
  Invoke-Step "start hub: $AtriumBin $($HubArgs -join ' ')" {
    Clear-SessionEnv
    Set-LiveHosts $h
    Add-Content (Join-Path $Base 'hub.err') ("===== hub start {0} ({1}) =====" -f (Get-Date -Format o), $said)
    $null = Start-Jobless $line 'hub' $HubDir -ViaTask:$ViaTask
  }
}

# Start-Room starts the room detached, and refuses when one already answers: two rooms on one database is the one
# thing the store is not built for.
function Start-Room {
  # Under -WhatIf nothing was stopped, so the live room answering says nothing about the real run.
  if (-not $WhatIf -and (Test-Up $RoomHealth)) {
    Say "a room already answers at $RoomHealth. not starting another"
    return $false
  }
  $svc = Get-RoomService
  if ($svc) {
    Invoke-Step "start room service ${svc}: net start" { net.exe start $svc | ForEach-Object { Say $_ } }
    return $true
  }
  $h = Get-LiveHosts
  Say (Get-LiveHostsSaid $h)
  Invoke-Step "start room: $AtriumBin $($RoomArgs -join ' ')" {
    Clear-SessionEnv
    Set-LiveHosts $h
    # In no job object, so stopping a room never takes this one with it and closing the terminal never takes the room.
    New-Item -ItemType Directory -Force $RoomLogs | Out-Null
    $null = Start-Jobless "`"$AtriumBin`" $($RoomArgs -join ' ') --log-dir $RoomLogs" 'room' $AtriumRoot
  }
  return $true
}

# Write-DeployQueue prints the hub's deploy queue, the landed commits not yet live and which deploy each needs, and saves
# it as DEPLOY-QUEUE.md under $Base for HANDOFF to carry. Read BEFORE the deploy, while the hub still reports what is
# live. Never stops a deploy: a hub that does not answer is said and the deploy goes on.
$HubDeployQueue = 'http://127.0.0.1:7778/_hub/deploy-queue?format=md'
function Write-DeployQueue {
  try { $md = (Invoke-WebRequest -Uri $HubDeployQueue -TimeoutSec 20 -UseBasicParsing).Content }
  catch { Say "deploy queue not read: $($_.Exception.Message)"; return }
  if ($md -is [byte[]]) { $md = [Text.Encoding]::UTF8.GetString($md) }
  $out = Join-Path $Base 'DEPLOY-QUEUE.md'
  if (-not $WhatIf) { Set-Content -Path $out -Value $md -Encoding utf8 }
  foreach ($l in ($md -split "`r?`n")) { if ($l.Trim()) { Say "queue: $l" } }
  Say "deploy queue saved to $out for HANDOFF"
}

# Test-OnCommit says whether a running commit is the one a deploy would put live. One that is unknown is never on it.
function Test-OnCommit([string]$Running, [string]$Commit) {
  if ($Running.Length -lt 7 -or $Commit.Length -lt 7) { return $false }
  $n = [Math]::Min($Running.Length, $Commit.Length)
  return $Running.Substring(0, $n) -eq $Commit.Substring(0, $n)
}

# Get-LiveCommits is the commit each target runs, by name, as the hub says: the hub's own from its deploy queue and each
# attached room's from its connection. A target the hub cannot place is left out, and so is never skipped.
$HubQueueJson = 'http://127.0.0.1:7778/_hub/deploy-queue'
function Get-LiveCommits {
  $live = @{}
  try {
    foreach ($a in @((Invoke-RestMethod $HubRooms -TimeoutSec 5).rooms)) {
      $c = if ($a.commit) { [string]$a.commit } elseif ($a.setup -and $a.setup.commit) { [string]$a.setup.commit } else { '' }
      if ($c) { $live[[string]$a.name] = $c }
    }
  } catch {}
  try { $h = [string](Invoke-RestMethod $HubQueueJson -TimeoutSec 10).hub; if ($h) { $live['hub'] = $h } } catch {}
  return $live
}

# Invoke-Capped runs one process with a wall-clock cap and returns @{ Code; Out; TimedOut }. ssh's ConnectTimeout bounds
# only the connect: a session that connects and then stalls has no bound (2026-10-14: an `echo ok` hung 26 minutes and
# a log tail 46, both on m1mini). A process still running at the cap is killed with its whole tree. Output is read
# asynchronously so a full pipe cannot hold it, and stderr is folded into Out.
function Invoke-Capped([string]$Exe, [string[]]$ArgList, [int]$TimeoutSec) {
  $psi = [System.Diagnostics.ProcessStartInfo]::new($Exe)
  foreach ($a in $ArgList) { $psi.ArgumentList.Add($a) }
  $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  $psi.UseShellExecute = $false
  $p = [System.Diagnostics.Process]::Start($psi)
  $p.StandardInput.Close()
  $o = $p.StandardOutput.ReadToEndAsync(); $e = $p.StandardError.ReadToEndAsync()
  $timedOut = -not $p.WaitForExit($TimeoutSec * 1000)
  if ($timedOut) {
    try { $p.Kill($true) } catch {}
    $null = $p.WaitForExit(5000)
  }
  # A killed ssh can leave a grandchild holding the pipes, so the reads are bounded too.
  $null = [System.Threading.Tasks.Task]::WaitAll(@($o, $e), 5000)
  $text = $(if ($o.IsCompleted) { $o.Result } else { '' }) + $(if ($e.IsCompleted) { $e.Result } else { '' })
  [pscustomobject]@{ Code = $(if ($timedOut) { -1 } else { $p.ExitCode }); TimedOut = $timedOut; Out = $text }
}

# Invoke-CappedRetry is Invoke-Capped that, on a cap overrun only, runs the call once more. A call that exits non-zero
# is an answer and is not retried. A second overrun comes back with TimedOut set, for the caller to fail the step on,
# naming $Label. The attempts are said, so a log shows the hang rather than a silent minute.
function Invoke-CappedRetry([string]$Label, [string]$Exe, [string[]]$ArgList, [int]$TimeoutSec) {
  for ($try = 1; $try -le 2; $try++) {
    $r = Invoke-Capped $Exe $ArgList $TimeoutSec
    if (-not $r.TimedOut) { return $r }
    Say "$Label hung past ${TimeoutSec}s (attempt $try of 2), killed$(if ($try -eq 1) { '. retrying once' })"
  }
  return $r
}

# Test-RoomBackOnHub is the verdict on a room that was restarted, from the hub alone: attached on a connection made
# after $After and, when $Commit is given, running that commit. Never from an ssh call's exit or output.
function Test-RoomBackOnHub([string]$Name, [datetime]$After, [string]$Commit = '') {
  try { $r = (Invoke-RestMethod $HubRooms -TimeoutSec 3).rooms | Where-Object { $_.name -eq $Name } | Select-Object -First 1 }
  catch { return $false }
  if (-not $r -or ([datetime]$r.since).ToUniversalTime() -lt $After.ToUniversalTime()) { return $false }
  if ($Commit -and $r.commit -and -not ($r.commit.StartsWith($Commit.Substring(0, [Math]::Min(7, $Commit.Length))))) { return $false }
  return $true
}

# Get-RoomSkew is one row per room the hub knows (the inventory, as the board's rooms tab reads it), judged against
# $HubCommit by the commit each attached room says it runs (the same field the "set up inconsistently" tooltip compares).
# A room never connected is inventory, not a room, and is left out. State is ok, STALE, reattaching or offline.
# Reattaching is a room not attached that the hub heard within $RecentSeconds: a hub restart drops every remote room,
# and each comes back on its own backoff, so right after a deploy it is on its way back, not down.
function Get-RoomSkew($Attached, $Inventory, [string]$HubCommit, [int]$RecentSeconds = 300) {
  $live = @{}
  foreach ($a in @($Attached)) { $live[$a.name] = $a }
  $seen = @{}
  foreach ($i in @($Inventory)) { if ($i.last_seen) { $seen[$i.name] = ([datetime]$i.last_seen).ToUniversalTime() } }
  $now = (Get-Date).ToUniversalTime()
  $names = @(@($Inventory) | Where-Object { $_.attached -or $_.first_seen } | ForEach-Object { $_.name }) + @($live.Keys)
  foreach ($n in ($names | Sort-Object -Unique)) {
    $a = $live[$n]
    if (-not $a) {
      $ago = if ($seen.ContainsKey($n)) { [int]($now - $seen[$n]).TotalSeconds } else { -1 }
      $state = if ($ago -ge 0 -and $ago -le $RecentSeconds) { 'reattaching' } else { 'offline' }
      [pscustomobject]@{ Name = $n; Commit = ''; State = $state; Ago = $ago }; continue
    }
    $c = if ($a.commit) { [string]$a.commit } elseif ($a.setup -and $a.setup.commit) { [string]$a.setup.commit } else { '' }
    $same = $c -and $HubCommit -and $c.StartsWith($HubCommit.Substring(0, [Math]::Min(7, $HubCommit.Length)))
    [pscustomobject]@{ Name = $n; Commit = $c; State = $(if ($same) { 'ok' } else { 'STALE' }) }
  }
}

# Format-RoomSkew is the line for one Get-RoomSkew row: `<room>  <commit>  ok`, `... STALE (hub <commit>)`,
# `<room>  reattaching (last seen <n>s ago)` or `<room>  offline`.
function Format-RoomSkew($Row, [string]$HubCommit) {
  $short = { param($c) if ($c) { $c.Substring(0, [Math]::Min(8, $c.Length)) } else { 'unknown' } }
  switch ($Row.State) {
    'offline' { "$($Row.Name)  offline" }
    'reattaching' { "$($Row.Name)  reattaching (last seen $($Row.Ago)s ago)" }
    'ok' { "$($Row.Name)  $(& $short $Row.Commit)  ok" }
    default { "$($Row.Name)  $(& $short $Row.Commit)  STALE (hub $(& $short $HubCommit))" }
  }
}

# Get-DeployNext is the command that deploys the rooms Get-RoomSkew found stale or offline. sg4-control takes the
# opt-in form and a room deploy does not know is named on its own line, to be done by hand.
function Get-DeployNext([string[]]$Names, [string]$Script) {
  $deployable = 'hub', 'claude-sg4', 'sg3', 'm1mini', 'oldmini-vm', 'sg5vm', 'sgg', 'sgg-zrok'
  $rooms = @($Names | Where-Object { $_ -in $deployable })
  $cmds = @()
  if ($rooms.Count) { $cmds += "pwsh -NoProfile -File $Script -Rooms $($rooms -join ',')" }
  if ($Names -contains 'sg4-control') { $cmds += "pwsh -NoProfile -File $Script -Control -IKnowItKillsMyShell" }
  foreach ($n in ($Names | Where-Object { $_ -notin $deployable -and $_ -ne 'sg4-control' })) {
    $cmds += "$n has no deploy target in atrium-deploy.ps1, redeploy it by hand"
  }
  $cmds
}

# Get-RoomSkewReport reads the hub and answers the lines, the rooms to deploy next and whether all is well. The hub's
# commit is its local room's when it has one, else $Fallback (the commit just built).
function Get-RoomSkewReport([string]$Fallback = '') {
  try {
    $att = @((Invoke-RestMethod $HubRooms -TimeoutSec 5).rooms)
    $inv = @((Invoke-RestMethod $HubInventory -TimeoutSec 5).rooms)
  } catch { return [pscustomobject]@{ Ok = $false; Lines = @("hub unreachable, rooms not checked: $($_.Exception.Message)"); Bad = @() } }
  $hubCommit = $Fallback
  $loc = $att | Where-Object { $_.local -and $_.commit } | Select-Object -First 1
  if ($loc) { $hubCommit = [string]$loc.commit }
  $rows = @(Get-RoomSkew $att $inv $hubCommit)
  [pscustomobject]@{
    Ok = -not ($rows | Where-Object { $_.State -ne 'ok' })
    Lines = @($rows | ForEach-Object { Format-RoomSkew $_ $hubCommit })
    Bad = @($rows | Where-Object { $_.State -notin 'ok', 'reattaching' } | ForEach-Object { $_.Name })
    Reattaching = @($rows | Where-Object { $_.State -eq 'reattaching' } | ForEach-Object { $_.Name })
  }
}

# Get-RoomSshUser is the ssh login a room needs when it is not the caller's own, or '' to let ssh choose. The hub's room
# record wins when it carries ssh_user, then room-ssh.json beside this script. One place, so no script lists users.
function Get-RoomSshUser([string]$Name, $HubRoom = $null, [string]$File = '') {
  if (-not $File) { $File = Join-Path $PSScriptRoot 'room-ssh.json' }
  if ($HubRoom -and $HubRoom.ssh_user) { return [string]$HubRoom.ssh_user }
  if (-not (Test-Path $File)) { return '' }
  $e = (Get-Content -Raw $File | ConvertFrom-Json).$Name
  if ($e -and $e.user) { return [string]$e.user }
  return ''
}

# Resolve-SshRoute finds the ssh name that reaches a room: the bare name first, then "<name>.atrium", which rides the
# hub and still works when the bare name does not resolve or times out. With $User each candidate is "<user>@<name>".
# $Probe is called with one candidate and returns an object with Code, TimedOut and optionally Out. The result carries
# the candidate that answered (Host, empty when none did), the answers seen in order (Results) and what was Tried, so
# the caller keeps to one route for every later call.
function Resolve-SshRoute([string]$Name, [scriptblock]$Probe, [string]$User = '') {
  $tried = @()
  $results = @()
  $at = if ($User) { "$User@" } else { '' }
  foreach ($cand in @("$at$Name", "$at$Name.atrium")) {
    $tried += $cand
    $r = & $Probe $cand
    $results += $r
    if (-not $r.TimedOut -and $r.Code -eq 0) {
      return [pscustomobject]@{ Host = $cand; Tried = $tried; Results = $results }
    }
  }
  return [pscustomobject]@{ Host = ''; Tried = $tried; Results = $results }
}

# Get-SshFailure words a route that found no host. A host that answered and refused the key is not offline.
function Get-SshFailure($Route, [string]$User = '') {
  $who = if ($User) { $User } else { $env:USERNAME }
  if (@($Route.Results | Where-Object { $_.Out -match 'Permission denied' }).Count -gt 0) {
    $key = @($Route.Results | ForEach-Object { [regex]::Match([string]$_.Out, 'Offering public key: (\S+)').Groups[1].Value } |
      Where-Object { $_ })[0]
    $from = if ($key) { ", local account $env:USERNAME offered key $key" } else { ", local account $env:USERNAME" }
    return "failed - ssh refused as $who, the host answered and rejected the key$from"
  }
  return 'failed - offline, ssh could not connect by any route'
}

# The Windows account whose ssh key the remote rooms trust. Test-RemoteAccount answers '' when $Who is it, else the one
# line that says who ran the script, which account it needs and the command to run as that account.
$RemoteAccount = 'claude'
function Test-RemoteAccount([string]$Script, [string]$Who = $env:USERNAME) {
  if ($Who -eq $RemoteAccount) { return '' }
  return "run as $Who, but the remote rooms trust only the $RemoteAccount account's ssh key. run it as ${RemoteAccount}: " +
    "runas /user:$RemoteAccount `"pwsh -NoProfile -File $Script`""
}

# The swap stops the room, and over "<room>.atrium" the ssh session rides that room, so it can die mid-swap. On mac
# New-DetachedCommand builds the ssh command that writes $Script to a file on the room machine and starts it there under
# nohup, its output going to ~/.atrium/<Tag>.out and ending in $SwapDone. Read-DetachedCommand reads that file back.
# A Windows room swaps itself instead, see Invoke-RestartInto.
$SwapDone = 'SWAP-DONE'
function ConvertTo-Base64Utf8([string]$Text) { [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Text)) }
function New-DetachedCommand([string]$Os, [string]$Script, [string]$Tag = 'deploy-swap') {
  if ($Os -ne 'mac') { throw "New-DetachedCommand is for mac, not ${Os}, a windows room swaps itself" }
  $body = $Script + ' ; echo ' + $SwapDone
  return 'mkdir -p ~/.atrium ; echo ' + (ConvertTo-Base64Utf8 $body) + ' | base64 --decode > ~/.atrium/' + $Tag + '.sh ; ' +
    'rm -f ~/.atrium/' + $Tag + '.out ; nohup sh ~/.atrium/' + $Tag + '.sh > ~/.atrium/' + $Tag + '.out 2>&1 < /dev/null & echo detached'
}
function Read-DetachedCommand([string]$Os, [string]$Tag = 'deploy-swap') {
  return 'cat ~/.atrium/' + $Tag + '.out 2>/dev/null'
}

# A Windows room started from an ssh session stays a child of sshd and spins a core once the client is gone (sg3), so a
# Windows room swaps itself. New-RestartIntoRead is the ssh command that answers, as one line of JSON, the copied
# build's full path and the token the room wrote beside its keys. Invoke-RestartInto then asks the room through the
# hub to restart into that build (POST /v1/restart-into). The room runs the build once, starts it detached from
# itself, and keeps the old binary when the new one never answers. No double quote: sshd hands it to powershell.
$HubRestartInto = 'http://127.0.0.1:7778/v1/restart-into'
function New-RestartIntoRead([string]$ExeExpr, [string]$TokenExpr) {
  "@{ exe = $ExeExpr ; token = (Get-Content -Raw $TokenExpr -ErrorAction Stop).Trim() } | ConvertTo-Json -Compress"
}
function Invoke-RestartInto([string]$Room, [string]$Exe, [string]$Token, [string]$Why, [string]$Url = $HubRestartInto) {
  $body = @{ exe = $Exe; why = $Why } | ConvertTo-Json -Compress
  try {
    $r = Invoke-WebRequest $Url -Method Post -Body $body -ContentType 'application/json' -TimeoutSec 90 -UseBasicParsing `
      -Headers @{ 'X-Atrium-Room' = $Room; 'X-Atrium-Token' = $Token }
    [pscustomobject]@{ Ok = ($r.StatusCode -eq 202); Code = [int]$r.StatusCode; Out = "$($r.Content)".Trim() }
  } catch {
    $code = if ($_.Exception.Response) { [int]$_.Exception.Response.StatusCode } else { 0 }
    $out = if ($_.ErrorDetails.Message) { $_.ErrorDetails.Message } else { $_.Exception.Message }
    [pscustomobject]@{ Ok = $false; Code = $code; Out = "$out".Trim() }
  }
}

# Wait-SwapDone polls while a detached swap runs. $Back says whether the hub sees the room back. $ReadOut returns the
# swap's output file as text or throws when the ssh read fails, which it will while the room is down over "<room>.atrium".
# It returns when the room is back, the output ends in $SwapDone, or $Budget seconds pass. A failed read is not a verdict.
function Wait-SwapDone([scriptblock]$Back, [scriptblock]$ReadOut, [int]$Budget, [int]$PollSec = 5) {
  $t0 = Get-Date
  $out = ''
  while ($true) {
    $up = [bool](& $Back)
    try { $read = [string](& $ReadOut); if ($read) { $out = $read } } catch {}
    if ($up -or $out -match [regex]::Escape($SwapDone)) { return [pscustomobject]@{ Back = $up; Out = $out; TimedOut = $false } }
    if (((Get-Date) - $t0).TotalSeconds -ge $Budget) { return [pscustomobject]@{ Back = $false; Out = $out; TimedOut = $true } }
    if ($PollSec -gt 0) { Start-Sleep -Seconds $PollSec }
  }
}
