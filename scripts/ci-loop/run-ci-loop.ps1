<#
.SYNOPSIS
  Keeps your copy of start-ci-loop.ps1 current, then runs it. Copy this one file once and run it.

.DESCRIPTION
  Compares <Repo>/scripts/ci-loop/start-ci-loop.ps1 with -Dest. When they differ it shows the diff and asks before
  copying. Then it runs -Dest with -Repo and any further arguments.

.EXAMPLE
  pwsh -File run-ci-loop.ps1 -Repo <atrium checkout> -Rebuild
.PARAMETER Repo
  The atrium checkout. Default: the checkout this script sits in.
.PARAMETER Dest
  Your copy of the launcher. Default: ~/.atrium/start-ci-loop.ps1.
#>
param(
    [string]$Repo,
    [string]$Dest = (Join-Path $HOME '.atrium/start-ci-loop.ps1')
)
$ErrorActionPreference = 'Stop'
if (-not $Repo) {
    $Repo = & git -C $PSScriptRoot rev-parse --show-toplevel 2>$null
    if ($LASTEXITCODE -ne 0 -or -not $Repo) { throw 'no repo: pass -Repo <atrium checkout>' }
}
$Repo = [IO.Path]::GetFullPath($Repo)
$source = Join-Path $Repo 'scripts/ci-loop/start-ci-loop.ps1'
if (-not (Test-Path -LiteralPath $source)) { throw "no launcher at $source" }

$have = Test-Path -LiteralPath $Dest
if (-not $have -or (Get-FileHash -LiteralPath $Dest).Hash -ne (Get-FileHash -LiteralPath $source).Hash) {
    if ($have) { & git diff --no-index --color $Dest $source } else { "no copy at $Dest yet" }
    if ((Read-Host 'copy the new launcher? [y/N]') -eq 'y') {
        New-Item -ItemType Directory -Force (Split-Path -Parent $Dest) | Out-Null
        Copy-Item -LiteralPath $source -Destination $Dest -Force
    } elseif (-not $have) {
        throw 'no copy to run'
    }
}
# $args, not a [string[]] remaining-args param: that one splats $null into -PollSeconds (0, a busy loop) when empty.
& $Dest -Repo $Repo @args
