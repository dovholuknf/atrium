# Register atrium to start when you log in, or take that registration away. The task pins one command line and one
# database.
#
# A logon task and not a Windows service: a service runs in session 0, which cannot open a pseudo terminal a person can
# attach to. A logon task runs as you, with your PATH.

# No [CmdletBinding()]: it adds -Debug, whose alias `db` collides with $Db, and PowerShell then refuses every
# invocation.
param(
    # Where the atrium binary is. Empty looks for `atrium` on PATH, then `~\.atrium\bin\atrium.exe`. It is not the build
    # in this repo, because that moves with the checkout and cannot be rebuilt on Windows while the daemon runs from it.
    [string] $Exe,

    # Which database. Passed explicitly, or the task would use whatever WORKTREE_ROOT is at logon.
    [string] $Db = (Join-Path $env:USERPROFILE '.atrium\atrium.db'),

    [string] $TaskName = 'atrium',

    # The two listen addresses, and where this daemon records itself. Empty does not pass the flag, so the daemon uses
    # its own defaults. They let a second registration run beside the first, as `scripts/atrium-service.ps1 selftest`
    # does.
    [string] $Addr,
    [string] $Http,
    [string] $LocationFile,

    # What the task runs. `run`, the default, is the hub plus this machine's own room. `daemon` is a machine's own
    # atrium with no hub. `room` is the daemon attached to the hub this machine joined, which scripts/provision-room.ps1
    # installs. For a room, -Addr is its agent address and -Http its own board, and -LocationFile does not apply.
    [ValidateSet('run', 'daemon', 'room')]
    [string] $Verb = 'run',

    # Remove the task instead of creating it.
    [switch] $Remove
)

$ErrorActionPreference = 'Stop'

if (-not $Exe) {
    # PATH first: a packaged atrium lands there, and resolving it here means the
    # task records the real target rather than a shim that may be rewritten.
    $onPath = Get-Command atrium -CommandType Application -ErrorAction SilentlyContinue |
        Select-Object -First 1
    if ($onPath) {
        $Exe = $onPath.Source
    } else {
        $Exe = Join-Path $env:USERPROFILE '.atrium\bin\atrium.exe'
    }
}
$Exe = [System.IO.Path]::GetFullPath($Exe)

if (-not (Test-Path -LiteralPath $Exe)) {
    throw "no atrium at $Exe. install it, or pass -Exe with the full path."
}

# schtasks.exe and not the ScheduledTask cmdlets, because those go through CIM, which an ssh session is denied. It is
# registered by XML, because the flags cannot say every setting below.
#
# Continue, because with Stop Windows PowerShell turns a native command's first stderr line into a terminating error,
# and that is how schtasks says "no such task".
function Invoke-Schtasks {
    $ErrorActionPreference = 'Continue'
    $o = & schtasks.exe @args 2>&1
    $script:schtasksExit = $LASTEXITCODE
    $o
}
function Test-TaskExists {
    $null = Invoke-Schtasks /Query /TN $TaskName
    $script:schtasksExit -eq 0
}
function Get-TaskStatus {
    $o = Invoke-Schtasks /Query /TN $TaskName /FO LIST
    ($o | Where-Object { $_ -match '^Status:\s*(.+)$' } | ForEach-Object { $Matches[1].Trim() } | Select-Object -First 1)
}

if ($Remove) {
    if (Test-TaskExists) {
        $null = Invoke-Schtasks /End /TN $TaskName
        $o = Invoke-Schtasks /Delete /TN $TaskName /F
        if ($script:schtasksExit -ne 0) { throw "could not delete the '$TaskName' task: $o" }
        Write-Host "removed the '$TaskName' task. nothing starts atrium at logon now."
    } else {
        Write-Host "there is no '$TaskName' task to remove."
    }
    return
}

if (-not (Test-Path $Exe)) {
    throw @"
no atrium binary at $Exe

install one there first, so this task points at something that does not move:
  go build -o build.claude\atrium.exe .\cmd\atrium
  .\build.claude\atrium.exe install

or pass -Exe to point this task somewhere else on purpose.
"@
}

$dbDir = Split-Path -Parent $Db
if (-not (Test-Path $dbDir)) {
    New-Item -ItemType Directory -Path $dbDir -Force | Out-Null
}

# Who this runs as, in the form Windows uses. `$env:USERNAME` has no domain, and registers wrongly on a domain machine
# or with a Microsoft account.
$me = [Security.Principal.WindowsIdentity]::GetCurrent().Name

# The console window is hidden by launching through `conhost.exe --headless` (Windows 10 1809 and later). `S4U` would
# also hide it but cannot open a pseudo terminal.
if ($Verb -eq 'room') {
    $daemonArgs = "room --db `"$Db`""
    if ($Addr)         { $daemonArgs += " --agent `"$Addr`"" }
    if ($Http)         { $daemonArgs += " --http `"$Http`"" }
    if ($LocationFile) { Write-Warning "-LocationFile does not apply to a room and was left out." }
} elseif ($Verb -eq 'run') {
    $daemonArgs = "run --db `"$Db`""
    if ($Addr)         { $daemonArgs += " --addr `"$Addr`"" }
    if ($Http)         { $daemonArgs += " --http `"$Http`"" }
    if ($LocationFile) { Write-Warning "-LocationFile does not apply to run and was left out." }
} else {
    $daemonArgs = "daemon --db `"$Db`""
    if ($Addr)         { $daemonArgs += " --addr `"$Addr`"" }
    if ($Http)         { $daemonArgs += " --http `"$Http`"" }
    if ($LocationFile) { $daemonArgs += " --location-file `"$LocationFile`"" }
}

# ConvertTo-PsLiteral puts a value inside PowerShell text as a single-quoted literal. PowerShell ends such a string at
# U+2018 to U+201B as well as at the ASCII quote, so all are doubled.
function ConvertTo-PsLiteral { param([string] $s) "'" + ($s -replace "['\u2018\u2019\u201A\u201B]", '$0$0') + "'" }

# Get-RoomTaskCommand is the command Windows PowerShell 5.1 runs for a room's logon task: the toolchain's room-env.ps1
# when it exists, then the detached room. The text stays readable, because provision-room.ps1 reads the task back.
function Get-RoomTaskCommand {
    param([string] $Exe, [string] $Db, [string] $Addr, [string] $Http)
    $roomArgs = "room --detach --db $(ConvertTo-PsLiteral $Db)"
    if ($Addr) { $roomArgs += " --agent $(ConvertTo-PsLiteral $Addr)" }
    if ($Http) { $roomArgs += " --http $(ConvertTo-PsLiteral $Http)" }
    "`$e = Join-Path `$HOME '.atrium\toolchain\room-env.ps1'; if (Test-Path `$e) { . `$e }; & $(ConvertTo-PsLiteral $Exe) $roomArgs"
}

$conhost = Join-Path $env:SystemRoot 'System32\conhost.exe'
if ($Verb -eq 'room') {
    # A room's task starts the detached room, the same path as by hand and by provision. `room --detach` returns once
    # the room answers. Windows PowerShell 5.1 runs this over ssh, so no -replace with a scriptblock.
    $ps = Get-RoomTaskCommand -Exe $Exe -Db $Db -Addr $Addr -Http $Http
    $shell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
    $shellArgs = "-NoProfile -ExecutionPolicy Bypass -Command `"$($ps -replace '"', '\"')`""
    if (Test-Path $conhost) { $command = $conhost; $argument = "--headless `"$shell`" $shellArgs" }
    else { $command = $shell; $argument = "-WindowStyle Hidden $shellArgs" }
} elseif (Test-Path $conhost) {
    $command = $conhost
    $argument = "--headless `"$Exe`" $daemonArgs"
} else {
    Write-Warning "conhost.exe is not on this machine, so the daemon will have a console window."
    $command = $Exe
    $argument = $daemonArgs
}

# The task, as XML. What each setting is for:
#   LogonTrigger for this user   starts when you log in.
#   ExecutionTimeLimit PT0S      no time limit. The default stops the task after three days.
#   RestartOnFailure             three tries a minute apart.
#   InteractiveToken, Least...   runs as you in your own session, which a pseudo terminal needs. No elevation.
function Esc { param([string] $s) [Security.SecurityElement]::Escape($s) }
$taskXml = @"
<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>$(Esc $me)</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>$(Esc $me)</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <RestartOnFailure><Interval>PT1M</Interval><Count>3</Count></RestartOnFailure>
  </Settings>
  <Actions Context="Author"><Exec><Command>$(Esc $command)</Command><Arguments>$(Esc $argument)</Arguments></Exec></Actions>
</Task>
"@

# Stop the old one before replacing it. `-Force` leaves a running instance alone, and the next logon would then start a
# second daemon on one database. The task is stopped and not the process, because a kill takes every runner with it.
if (Test-TaskExists) {
    if ((Get-TaskStatus) -eq 'Running') {
        Write-Host "the existing '$TaskName' task is running. stopping it first."
        Write-Host "  if a daemon is up outside this task, wind it down yourself: atrium stop"
        $null = Invoke-Schtasks /End /TN $TaskName
    }
}

$xmlFile = Join-Path ([IO.Path]::GetTempPath()) "atrium-task-$([guid]::NewGuid().ToString('N')).xml"
try {
    # UTF-16 with a BOM, which is what the XML above declares and what schtasks reads.
    [IO.File]::WriteAllText($xmlFile, $taskXml, [Text.Encoding]::Unicode)
    $o = Invoke-Schtasks /Create /TN $TaskName /XML $xmlFile /F
    if ($script:schtasksExit -ne 0) { throw "schtasks could not register '$TaskName': $o" }
} finally {
    Remove-Item -LiteralPath $xmlFile -Force -ErrorAction SilentlyContinue
}

Write-Host "registered '$TaskName' to start at logon."
Write-Host "  runs:     $Exe $daemonArgs"
Write-Host "  as:       $me"
Write-Host "  database: $Db"
Write-Host ""
Write-Host "start it now without logging out:"
Write-Host "  schtasks /Run /TN $TaskName"
Write-Host ""
Write-Host "take it away again:"
Write-Host "  .\scripts\atrium-autostart.ps1 -Remove"
