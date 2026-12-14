# Tests for scripts/room-disk.ps1, the db-disk row of room-check.ps1. Needs no ssh, no hub and no room:
#
#   pwsh -NoProfile -File scripts/test-room-disk.ps1
#
# The script room-check runs on the room is BUILT and RUN here against a daemon.json in a temporary folder, its db
# written with forward slashes the way a room writes it. On Windows that is a path on the system drive, elsewhere one
# under the temporary folder.
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'room-disk.ps1')

$script:failed = 0
$script:ran = 0
function Check {
    param([string] $name, $got, $want)
    $script:ran++
    if ("$got" -ceq "$want") { Write-Host "ok   $name" }
    else { $script:failed++; Write-Host "FAIL $name`n     want: $want`n     got:  $got" }
}

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("room-disk-" + [guid]::NewGuid().ToString('n'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    $win = $IsWindows -or $env:OS -eq 'Windows_NT'
    $db = if ($win) { "$($env:SystemDrive)/Users/claude/.atrium/atrium.db" } else { ($tmp -replace '\\', '/') + '/atrium.db' }
    $loc = Join-Path $tmp 'daemon.json'
    [IO.File]::WriteAllText($loc, (@{ db = $db; board = 'http://localhost:7777' } | ConvertTo-Json))

    $q = "'" + ($loc -replace "'", "''") + "'"
    $out = @(& ([scriptblock]::Create((Get-DbDiskScript $q))) | ForEach-Object { "$_" })
    Check 'script: names the db as written' ($out | Where-Object { $_ -like 'db=*' }) "db=$db"
    Check 'script: reads the free space of a forward-slash db path' ([bool] ($out | Where-Object { $_ -match '^free=\d+$' })) $true
    Check 'script: no error' ($out | Where-Object { $_ -like 'error=*' }) ''
    $row = ConvertFrom-DbDisk $out 'sg3'
    Check 'row: real drive is ok or warn, never unread' ($row.Status -in 'ok', 'warn' -and $row.Detail -notmatch 'could not read') $true

    $missing = @(& ([scriptblock]::Create((Get-DbDiskScript "'$tmp/none.json'"))) | ForEach-Object { "$_" })
    Check 'script: no daemon.json says why' ([bool] ($missing | Where-Object { $_ -like 'error=*' })) $true
    Check 'row: no daemon.json is skip' (ConvertFrom-DbDisk $missing 'sg3').Status 'skip'
} finally {
    Remove-Item -Recurse -Force -LiteralPath $tmp
}

Check 'row: 144 GB is ok' (ConvertFrom-DbDisk @('db=C:/Users/claude/.atrium/atrium.db', "free=$(144GB)") 'sg3').Detail '144 GB free on the drive holding C:/Users/claude/.atrium/atrium.db'
Check 'row: 5 GB is warn' (ConvertFrom-DbDisk @('db=C:/a/atrium.db', "free=$(5GB)") 'sg3').Status 'warn'
Check 'row: no free says the error' (ConvertFrom-DbDisk @('db=C:/a/atrium.db', 'error=boom') 'sg3').Detail 'could not read the free space on the drive holding C:/a/atrium.db: boom'

Write-Host "$($script:ran) checks, $($script:failed) failed"
if ($script:failed) { exit 1 }
