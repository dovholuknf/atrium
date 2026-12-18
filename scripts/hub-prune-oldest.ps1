#requires -Version 7
<#
Deletes unused loose objects from a bare repo, oldest first, within a time budget. Manual tool, never scheduled.
  1. one read-only `git rev-list --objects --all --reflog` gives the ids in use
  2. one directory enumeration of objects/xx/ gives names and write times (no per-file stat)
  3. delete oldest first, skipping objects in use and anything newer than -MinAge, stop at -Budget
Only objects/[0-9a-f]{2}/ is read. pack, info and quarantine folders are never touched. No gc, prune or repack.
Example: pwsh scripts/hub-prune-oldest.ps1 -Repo C:/x/atrium.git -DryRun
#>
param(
    [Parameter(Mandatory)][string]$Repo,
    [timespan]$MinAge = [timespan]::FromDays(1),
    [timespan]$Budget = [timespan]::FromHours(1),
    [switch]$DryRun,
    [string]$Log
)
$ErrorActionPreference = 'Stop'
$clock = [System.Diagnostics.Stopwatch]::StartNew()

function Write-Log([string]$msg) {
    $line = ('{0:yyyy-MM-dd HH:mm:ss} {1}' -f (Get-Date), $msg)
    Write-Host $line
    if ($Log) { Add-Content -LiteralPath $Log -Value $line }
}
function Format-Age([long]$ticks) {
    $t = [timespan]::FromTicks([Math]::Max([long]0, $ticks))
    '{0}d{1:00}h{2:00}m' -f [int]$t.TotalDays, $t.Hours, $t.Minutes
}

$Repo = (Resolve-Path -LiteralPath $Repo).Path
$objDir = Join-Path $Repo 'objects'
if (-not (Test-Path -LiteralPath $objDir -PathType Container)) { Write-Log "no objects dir in $Repo"; exit 2 }

# 1. objects in use
$psi = [System.Diagnostics.ProcessStartInfo]::new('git')
foreach ($a in '-C', $Repo, 'rev-list', '--objects', '--all', '--reflog') { $psi.ArgumentList.Add($a) }
$psi.RedirectStandardOutput = $true
$psi.RedirectStandardError = $true
$psi.UseShellExecute = $false
$psi.CreateNoWindow = $true
$inUse = [System.Collections.Generic.HashSet[string]]::new([System.StringComparer]::Ordinal)
$proc = [System.Diagnostics.Process]::new()
$proc.StartInfo = $psi
[void]$proc.Start()
$errTask = $proc.StandardError.ReadToEndAsync()
while ($null -ne ($l = $proc.StandardOutput.ReadLine())) {
    if ($l.Length -ge 40) { [void]$inUse.Add($l.Substring(0, 40)) }
}
$proc.WaitForExit()
if ($proc.ExitCode -ne 0) {
    Write-Log "git rev-list failed (exit $($proc.ExitCode)), deleting nothing: $($errTask.Result.Trim())"
    exit 1
}
Write-Log "in use: $($inUse.Count) ids in $([int]$clock.Elapsed.TotalSeconds)s"

# 2. loose files with their write times
$now = [DateTime]::UtcNow
$paths = [System.Collections.Generic.List[string]]::new()
$ticks = [System.Collections.Generic.List[long]]::new()
$dirs = [System.IO.DirectoryInfo]::new($objDir).EnumerateDirectories() | Where-Object { $_.Name -match '^[0-9a-f]{2}$' }
foreach ($d in $dirs) {
    foreach ($f in $d.EnumerateFiles()) {
        if ($f.Name.Length -ne 38 -or $f.Name -notmatch '^[0-9a-f]{38}$') { continue }
        $paths.Add($f.FullName)
        $ticks.Add($f.LastWriteTimeUtc.Ticks)
    }
}
$keys = $ticks.ToArray()
$items = $paths.ToArray()
[Array]::Sort($keys, $items)
$n = $keys.Length
if ($n -eq 0) { Write-Log 'loose: 0'; exit 0 }
Write-Log ('loose: {0}, oldest {1}, newest {2} ({3}s)' -f $n, (Format-Age ($now.Ticks - $keys[0])), (Format-Age ($now.Ticks - $keys[$n - 1])), [int]$clock.Elapsed.TotalSeconds)

$cutoff = $now.Ticks - $MinAge.Ticks
$sep = [IO.Path]::DirectorySeparatorChar

if ($DryRun) {
    $cand = 0; $first = -1; $last = -1
    for ($i = 0; $i -lt $n -and $keys[$i] -lt $cutoff; $i++) {
        $p = $items[$i]
        $id = $p.Substring($p.Length - 41, 2) + $p.Substring($p.Length - 38)
        if ($inUse.Contains($id)) { continue }
        $cand++
        if ($first -lt 0) { $first = $i }
        $last = $i
    }
    if ($cand -eq 0) { Write-Log 'dry run: nothing would be deleted' }
    else { Write-Log ('dry run: would delete {0} of {1}, ages {2} to {3}, deleted nothing' -f $cand, $n, (Format-Age ($now.Ticks - $keys[$first])), (Format-Age ($now.Ticks - $keys[$last]))) }
    exit 0
}

# 3. delete oldest first
$firstKept = -1; $refreshed = 0; $deleted = 0; $failed = 0; $skippedInUse = 0; $i = 0
$lastReport = $clock.Elapsed; $stopped = $false
$touched = [System.Collections.Generic.HashSet[string]]::new()
for (; $i -lt $n; $i++) {
    if ($keys[$i] -ge $cutoff) { break }
    if (($i % 2000) -eq 0) {
        if ($clock.Elapsed -ge $Budget) { $stopped = $true; break }
        if (($clock.Elapsed - $lastReport).TotalSeconds -ge 60) {
            $lastReport = $clock.Elapsed
            Write-Log ('progress: deleted {0}, at age {1}' -f $deleted, (Format-Age ($now.Ticks - $keys[$i])))
        }
    }
    $p = $items[$i]
    $id = $p.Substring($p.Length - 41, 2) + $p.Substring($p.Length - 38)
    if ($inUse.Contains($id)) { $skippedInUse++; if ($firstKept -lt 0) { $firstKept = $i }; continue }
    if ([System.IO.File]::GetLastWriteTimeUtc($p).Ticks -ge $cutoff) {
        $refreshed++; if ($firstKept -lt 0) { $firstKept = $i }; continue
    }
    try {
        try { [System.IO.File]::Delete($p) }
        catch [System.UnauthorizedAccessException] {
            [System.IO.File]::SetAttributes($p, [System.IO.FileAttributes]::Normal)
            [System.IO.File]::Delete($p)
        }
        $deleted++
        [void]$touched.Add([System.IO.Path]::GetDirectoryName($p))
    } catch {
        $failed++; if ($firstKept -lt 0) { $firstKept = $i }
        Write-Log "delete failed: $p $($_.Exception.Message)"
    }
}
foreach ($d in $touched) {
    try {
        if (-not [System.IO.Directory]::EnumerateFileSystemEntries($d).GetEnumerator().MoveNext()) { [System.IO.Directory]::Delete($d, $false) }
    } catch { }
}
$remaining = if ($firstKept -ge 0) { Format-Age ($now.Ticks - $keys[$firstKept]) } elseif ($i -lt $n) { Format-Age ($now.Ticks - $keys[$i]) } else { 'none' }
Write-Log ('done{0}: deleted {1}, in use skipped {2}, refreshed skipped {6}, failures {3}, oldest remaining {4}, elapsed {5}s' -f $(if ($stopped) { ' (budget spent)' } else { '' }), $deleted, $skippedInUse, $failed, $remaining, [int]$clock.Elapsed.TotalSeconds, $refreshed)
exit 0
