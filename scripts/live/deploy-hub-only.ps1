# HUB-ONLY deploy: snapshot the outgoing binary, stop ONLY the hub, swap the binary, start the hub with its exact
# wide args. THE ROOM IS NEVER TOUCHED: it keeps running the image it loaded, which the rename leaves in place.
#
# -WhatIf prints every process it would stop and every file it would copy or rename, and changes nothing. The gate
# is skipped under -WhatIf, because asking the board is itself a toast on the operator's screen.
#
# -NoGate skips the idle-board gate. The operator 2026-10-05: "hub can fucking update whenever".
#
# Exit 3 means held: a new context or the board kept the hub up, and nothing changed.
param([switch]$WhatIf, [switch]$NoGate)

$ErrorActionPreference = 'Continue'
$LiveTag = 'HUBONLY'
. "$PSScriptRoot\live-common.ps1"
$LiveLog = Join-Path $Base 'deploy.log'

if (-not (Test-Path $AtriumNew)) { Say "FATAL: no new build at $AtriumNew"; exit 1 }
if (-not (Test-NewBuildStamped)) { exit 1 }

# A new context under way is waited out first. Not asked under -WhatIf, which changes nothing, nor under -NoGate,
# whose caller waited before its own heads-up: a wait here would hold that heads-up's cover over every board.
if (-not $WhatIf -and -not $NoGate) {
  if (-not (Wait-NewContextsDone)) { Say 'a new context is still under way, nothing changed'; exit 3 }
} elseif ($WhatIf) { Say 'WHATIF: wait for every new context under way to finish' }

# Gate: wait for an idle board, count down in a toast the operator can click to pause (docs/fabric/hub-restart-gate.md).
# Exit 0 means go (or a hub too old to ask), anything else means leave the hub alone.
if ($NoGate) {
  Say 'gate skipped (-NoGate)'
} elseif (-not $WhatIf) {
  if (-not (Invoke-HeadsUp)) { Say 'restart held by the board, nothing changed'; exit 3 }
} else { Say 'WHATIF: run scripts\hub-restart-gate.ps1 and stop here unless it says go' }

# 0. Snapshot the outgoing binary under its build id.
Save-Revert

# 1. Stop ONLY the hub.
Stop-Hub

# 2. Swap the binary: stage, then two renames. The room and every hook keep the image they loaded.
if (-not (Install-Atrium)) { exit 1 }

# 3. Start the hub with its exact wide args (the room dials this link).
$hubStart = Get-Date
Start-Hub

# 4. Verify: hub up on the NEW build, and THIS room back on it and staying there. A room count is not that.
if (-not $WhatIf) {
  $h = Wait-Hub 25
  if (-not $h) { Say 'FATAL: hub did not come healthy'; exit 1 }
  Say "hub up build $($h.build) only=$($h.only) rooms=$($h.rooms)"
  $r = Wait-RoomAttached $hubStart
  if (-not $r) { Say "HUB DEPLOY FAILED: $RoomName is not back on the hub. room link: '$(Get-RoomLink)'"; exit 2 }
  Say "room $RoomName attached and held since $($r.since)"
}
# The caller reads $LASTEXITCODE, which otherwise still holds the last native exit, such as quser's 1 in Start-Hub.
exit 0
