#requires -Version 7
<#
Deletes unused loose objects from a bare repo one objects/xx folder at a time. No global list and no sort, so memory
is the in-use set and deletes start at once. Per folder: files older than -MinAge that are not in use are deleted,
after the write time is re-read right before each delete (git freshens a reused object's mtime).
Only objects/[0-9a-f]{2}/ is read. pack, info and quarantine folders are never touched. Read-only git calls, no gc.
-Budget is unlimited unless given. Resumable: each finished folder is appended to the -State file, a rerun skips them
unless -Restart. A dry run never writes the state file. Manual tool, never scheduled.
Example: pwsh scripts/hub-prune-loose.ps1 -Repo C:/x/atrium.git -DryRun
#>
param(
    [Parameter(Mandatory)][string]$Repo,
    [timespan]$MinAge = [timespan]::FromDays(1),
    [timespan]$Budget = [timespan]::Zero,
    [switch]$DryRun,
    [string]$Log,
    [string]$State,
    [switch]$Restart
)
$ErrorActionPreference = 'Stop'
$clock = [System.Diagnostics.Stopwatch]::StartNew()

function Write-Log([string]$msg) {
    $line = ('{0:yyyy-MM-dd HH:mm:ss} {1}' -f (Get-Date), $msg)
    Write-Host $line
    if ($Log) { Add-Content -LiteralPath $Log -Value $line }
}

$Repo = (Resolve-Path -LiteralPath $Repo).Path
$objDir = Join-Path $Repo 'objects'
if (-not (Test-Path -LiteralPath $objDir -PathType Container)) { Write-Log "no objects dir in $Repo"; exit 2 }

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

if (-not $State) { $State = if ($Log) { "$Log.state" } else { "$Repo.prune-state" } }
$finished = [System.Collections.Generic.HashSet[string]]::new()
if ($Restart) { if (-not $DryRun -and (Test-Path -LiteralPath $State)) { Remove-Item -LiteralPath $State } }
elseif (Test-Path -LiteralPath $State) { foreach ($n in Get-Content -LiteralPath $State) { [void]$finished.Add($n.Trim()) } }
if ($finished.Count -gt 0) { Write-Log "resuming: $($finished.Count) folders already done in $State" }

$cutoff = [DateTime]::UtcNow.Ticks - $MinAge.Ticks
$folders = [System.IO.DirectoryInfo]::new($objDir).GetDirectories() | Where-Object { $_.Name -match '^[0-9a-f]{2}$' } | Sort-Object Name
$deleted = 0; $failed = 0; $inUseSkipped = 0; $refreshed = 0; $seen = 0; $done = 0; $stopped = $false
$verb = if ($DryRun) { 'would delete' } else { 'deleted' }

foreach ($d in $folders) {
    if ($finished.Contains($d.Name)) { $done++; continue }
    if ($Budget -gt [timespan]::Zero -and $clock.Elapsed -ge $Budget) { $stopped = $true; break }
    $prefix = $d.Name
    $any = $false
    foreach ($f in $d.EnumerateFiles()) {
        $name = $f.Name
        if ($name.Length -ne 38 -or $name -notmatch '^[0-9a-f]{38}$') { continue }
        $seen++
        if ($f.LastWriteTimeUtc.Ticks -ge $cutoff) { continue }
        if ($inUse.Contains($prefix + $name)) { $inUseSkipped++; continue }
        if ($DryRun) { $deleted++; continue }
        $p = $f.FullName
        if ([System.IO.File]::GetLastWriteTimeUtc($p).Ticks -ge $cutoff) { $refreshed++; continue }
        try {
            try { [System.IO.File]::Delete($p) }
            catch [System.UnauthorizedAccessException] {
                [System.IO.File]::SetAttributes($p, [System.IO.FileAttributes]::Normal)
                [System.IO.File]::Delete($p)
            }
            $deleted++
        } catch {
            $failed++
            Write-Log "delete failed: $p $($_.Exception.Message)"
        }
        if (($deleted % 5000) -eq 0 -and $Budget -gt [timespan]::Zero -and $clock.Elapsed -ge $Budget) { $stopped = $true; break }
    }
    if (-not $DryRun) {
        try {
            if (-not [System.IO.Directory]::EnumerateFileSystemEntries($d.FullName).GetEnumerator().MoveNext()) { [System.IO.Directory]::Delete($d.FullName, $false) }
        } catch { }
    }
    if ($stopped) { break }
    if (-not $DryRun) { Add-Content -LiteralPath $State -Value $d.Name }
    $done++
    if (($done % 16) -eq 0) {
        Write-Log ('progress: {0} {1}, folders {2}/256, {3}/s' -f $verb, $deleted, $done, [int]($deleted / [Math]::Max(1, $clock.Elapsed.TotalSeconds)))
    }
}
Write-Log ('done{0}{1}: {2} {3}, loose seen {4}, in use skipped {5}, refreshed skipped {6}, failures {7}, folders {8}/256, elapsed {9}s' -f $(if ($DryRun) { ' (dry run)' } else { '' }), $(if ($stopped) { ' (budget spent)' } else { '' }), $verb, $deleted, $seen, $inUseSkipped, $refreshed, $failed, $done, [int]$clock.Elapsed.TotalSeconds)
exit 0
