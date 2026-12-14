# The db-disk row of room-check.ps1: free space on the drive holding the room's database, read as the runner from the
# db its daemon.json names. Dot-sourced by room-check.ps1 and scripts/test-room-disk.ps1.
#
# [IO.DriveInfo] and not Get-PSDrive, whose read said nothing on sg3 (2026-12-10) for C:/Users/claude/.atrium/atrium.db
# with 144 GB free. Any error comes back as error=<message>, so the row says why.

$script:DbDiskWarnGB = 10

# The script run on the room. $location is the daemon.json, as a PowerShell expression.
function Get-DbDiskScript {
    param([string] $location = "(Join-Path `$env:LOCALAPPDATA 'atrium\daemon.json')")
    "try { `$j = Get-Content -Raw -LiteralPath $location | ConvertFrom-Json; `$db = `"`$(`$j.db)`"; `"db=`$db`"`n" +
    "  if (`$db) { `$root = if (`$db -match '^([A-Za-z]):') { `$Matches[1] } else { [IO.Path]::GetPathRoot(`$db) }`n" +
    "    `"free=`$(([IO.DriveInfo]::new(`$root)).AvailableFreeSpace)`" } } catch { `"error=`$((`"`$_`") -replace '\s+', ' ')`" }"
}

# The row, from what that script printed: Status (ok, warn or skip) and Detail.
function ConvertFrom-DbDisk {
    param($lines, [string] $room)
    $k = @{}
    foreach ($l in $lines) { $s = "$l"; $i = $s.IndexOf('='); if ($i -gt 0) { $k[$s.Substring(0, $i)] = $s.Substring($i + 1).Trim() } }
    $r = { param($s, $d) [pscustomobject]@{ Status = $s; Detail = $d } }
    if (-not $k.db) { return & $r 'skip' "no atrium daemon.json with a db for the account on $room$(if ($k.error) { ": $($k.error)" })" }
    if ($k.free -notmatch '^\d+$') { return & $r 'warn' "could not read the free space on the drive holding $($k.db)$(if ($k.error) { ": $($k.error)" })" }
    $gb = [math]::Round([double]$k.free / 1GB, 1)
    if ($gb -lt $script:DbDiskWarnGB) { return & $r 'warn' "$gb GB free on the drive holding $($k.db). under $($script:DbDiskWarnGB) GB, and a room halts when a write to its database fails" }
    & $r 'ok' "$gb GB free on the drive holding $($k.db)"
}
