# Proves deploy-hub-only.ps1 waits on nothing under -NoGate, whose caller already waited and already covered the boards,
# and exits 3 with the hub untouched when a new context or the board holds it. Runs the real script beside a fake
# live-common.ps1 that records each step. A run whose hub came up and held exits 0 to a caller in the same session,
# whatever the last native command it ran exited with.
# Usage: pwsh -NoProfile -File scripts/live/test-deploy-hub-only.ps1
$ErrorActionPreference = 'Stop'
$fail = 0
function Check([string]$What, [bool]$Ok) {
  if ($Ok) { Write-Host "PASS  $What" } else { Write-Host "FAIL  $What"; $script:fail++ }
}

$tmp = Join-Path ([IO.Path]::GetTempPath()) "deploy-hub-only-$PID"
New-Item -ItemType Directory $tmp | Out-Null
try {
  Copy-Item "$PSScriptRoot\deploy-hub-only.ps1" $tmp
  Set-Content (Join-Path $tmp 'live-common.ps1') @'
$Base = $PSScriptRoot
$AtriumNew = Join-Path $Base 'deploy-hub-only.ps1'
$RoomName = 'claude-sg4'
function Step($n) { Add-Content (Join-Path $Base 'steps.txt') $n }
function Say($m) { }
function Test-NewBuildStamped { $true }
function Wait-NewContextsDone { Step 'wait-contexts'; $env:FAKE_CONTEXTS -ne 'busy' }
function Invoke-HeadsUp { Step 'heads-up'; $env:FAKE_BOARD -ne 'paused' }
function Save-Revert { Step 'save-revert' }
function Stop-Hub { Step 'stop-hub' }
function Install-Atrium { Step 'install'; $true }
function Start-Hub { Step 'start-hub'; $global:LASTEXITCODE = 1 }
function Wait-Hub($s) { [pscustomobject]@{ build = 'b'; only = ''; rooms = 1 } }
function Wait-RoomAttached($t) { [pscustomobject]@{ since = Get-Date } }
function Get-RoomLink { 'up' }
'@

  function Invoke-HubOnly([string[]]$Flags, [string]$Contexts = '', [string]$Board = '') {
    Remove-Item (Join-Path $tmp 'steps.txt') -ErrorAction SilentlyContinue
    $env:FAKE_CONTEXTS = $Contexts; $env:FAKE_BOARD = $Board
    & pwsh -NoProfile -File (Join-Path $tmp 'deploy-hub-only.ps1') @Flags | Out-Null
    $code = $LASTEXITCODE
    $steps = @(Get-Content (Join-Path $tmp 'steps.txt') -ErrorAction SilentlyContinue)
    [pscustomobject]@{ code = $code; steps = $steps -join ',' }
  }

  $r = Invoke-HubOnly @('-NoGate') 'busy'
  Check 'under -NoGate nothing is waited on before the stop' ($r.code -eq 0 -and $r.steps -eq 'save-revert,stop-hub,install,start-hub')

  $r = Invoke-HubOnly @()
  Check 'without -NoGate new contexts are waited out before the heads-up, and the stop follows it' (
    $r.code -eq 0 -and $r.steps -eq 'wait-contexts,heads-up,save-revert,stop-hub,install,start-hub')

  $r = Invoke-HubOnly @() 'busy'
  Check 'a new context still under way exits 3 and asks no heads-up' ($r.code -eq 3 -and $r.steps -eq 'wait-contexts')

  $r = Invoke-HubOnly @() '' 'paused'
  Check 'a board that pauses the restart exits 3 and the hub is never stopped' ($r.code -eq 3 -and $r.steps -eq 'wait-contexts,heads-up')

  $env:FAKE_CONTEXTS = ''; $env:FAKE_BOARD = ''
  & (Join-Path $tmp 'deploy-hub-only.ps1') -NoGate | Out-Null
  Check 'a hub that came up and held is exit 0 to atrium-deploy, though quser exited 1 in Start-Hub' ($LASTEXITCODE -eq 0)

  $deploy = Get-Content -Raw "$PSScriptRoot\atrium-deploy.ps1"
  Check 'atrium-deploy calls the hub-only exit 3 held, not success' ($deploy -match "\`$code -eq 3\) \{ 'held - ")
} finally {
  Remove-Item Env:FAKE_CONTEXTS, Env:FAKE_BOARD -ErrorAction SilentlyContinue
  Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
if ($fail) { Write-Host "$fail FAILED"; exit 1 }
Write-Host 'all passed'
