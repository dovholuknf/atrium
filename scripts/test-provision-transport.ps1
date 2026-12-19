# Tests for how scripts/provision-room.ps1 picks the transport a room joins over, and when it adds the hub's entry for
# the room again. Needs no ssh, no hub and no room:
#
#   pwsh -NoProfile -File scripts/test-provision-transport.ps1
#
# THE REAL FUNCTIONS, Select-JoinTransport and Get-StaleHubTransport, are lifted out of provision-room.ps1 by parsing
# it, so what is tested is what ships. What this cannot run: the join itself, which needs a hub and a remote.
$ErrorActionPreference = 'Stop'

$script:failed = 0
$script:ran = 0
function Check {
    param([string] $name, $got, $want)
    $script:ran++
    $g = (@($got) | ForEach-Object { "$_" }) -join '|'
    $w = (@($want) | ForEach-Object { "$_" }) -join '|'
    if ($g -ceq $w) { Write-Host "ok   $name" }
    else { $script:failed++; Write-Host "FAIL $name`n     want: $w`n     got:  $g" }
}
function Check-Match {
    param([string] $name, $got, [string] $pattern)
    $script:ran++
    if ("$got" -match $pattern) { Write-Host "ok   $name" }
    else { $script:failed++; Write-Host "FAIL $name`n     want a match for: $pattern`n     got:  $got" }
}

$prov = Join-Path $PSScriptRoot 'provision-room.ps1'
$ast = [System.Management.Automation.Language.Parser]::ParseFile($prov, [ref]$null, [ref]$null)
foreach ($n in 'Select-JoinTransport', 'Get-StaleHubTransport') {
    $fn = $ast.Find({ param($x) $x -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $x.Name -eq $n }, $true)
    if (-not $fn) { throw "provision-room.ps1 has no function $n" }
    Invoke-Expression $fn.Extent.Text
}

# ── Select-JoinTransport ────────────────────────────────────────────────────

function Pick { param($served, $ziti, $joined, $recorded) (Select-JoinTransport $served $ziti $joined $recorded).Transport }

Check 'no transport flag on the hub: direct' (Pick '' $false '' '') 'direct'
Check 'a hub that serves one: that one' (Pick 'ziti' $false '' '') 'ziti'
Check 'a hub that serves one: that one, whatever the manifest says' (Pick 'direct' $true '' 'ziti') 'direct'
Check 'direct,ziti and nothing else: direct' (Pick 'direct,ziti' $false '' '') 'direct'
Check 'ziti,zrok and nothing else: the first' (Pick 'ziti,zrok' $false '' '') 'ziti'
Check 'spaces in the list are trimmed' (Pick ' direct , ziti ' $true '' '') 'ziti'

# The bug: a room on another subnet, given a JWT, was joined over direct.
Check 'direct,ziti with a ziti JWT: ziti' (Pick 'direct,ziti' $true '' '') 'ziti'
Check 'direct,zrok with a ziti JWT: direct, the hub serves no ziti' (Pick 'direct,zrok' $true '' '') 'direct'
$p = Select-JoinTransport 'direct,ziti' $true '' ''
Check-Match 'the JWT pick says why' $p.Why 'serves direct,ziti, and a ziti JWT was given'
Check 'a plain pick says nothing' (Select-JoinTransport 'direct,ziti' $false '' '').Why ''

# A run that wrote the manifest as direct and failed at the join. The rerun with a JWT goes to ziti.
Check 'a manifest of direct and a JWT: ziti' (Pick 'direct,ziti' $true '' 'direct') 'ziti'
# A rerun, -SmokeOnly or -Restart with no JWT takes the transport from the room.
Check 'a manifest of ziti and no JWT: ziti' (Pick 'direct,ziti' $false '' 'ziti') 'ziti'
Check 'joined over ziti and no JWT: ziti' (Pick 'direct,ziti' $false 'ziti' '') 'ziti'
Check 'joined over ziti beats a manifest of direct' (Pick 'direct,ziti' $false 'ziti' 'direct') 'ziti'
Check 'a manifest of a transport the hub no longer serves: direct' (Pick 'direct,ziti' $false '' 'zrok') 'direct'
# A room that joined over direct keeps it, and the JWT is not used. Moving it takes -Remove.
Check 'joined over direct and a JWT: direct' (Pick 'direct,ziti' $true 'direct' '') 'direct'
Check-Match 'joined over direct and a JWT says the JWT is not used' (Select-JoinTransport 'direct,ziti' $true 'direct' '').Why 'JWT is not used: -Remove'
Check-Match 'joined over ziti says so' (Select-JoinTransport 'direct,ziti' $false 'ziti' '').Why 'already joined over ziti'
Check-Match 'a manifest pick says so' (Select-JoinTransport 'direct,ziti' $false '' 'ziti').Why 'manifest records ziti'

# ── Get-StaleHubTransport ───────────────────────────────────────────────────

# `rooms ls` prints "%-20s %-10s %s": the name, the transport, then how long since it was heard from.
$never = '{0,-20} {1,-10} {2}' -f 'sg5vm', 'direct', 'never connected'
$heard = '{0,-20} {1,-10} {2}' -f 'sg5vm', 'direct', 'last heard from 2026-12-15 10:00'
$up = '{0,-20} {1,-10} {2}' -f 'sg5vm', 'direct', 'attached'
Check 'no entry: nothing to replace' (Get-StaleHubTransport $null 'ziti') ''
Check 'never connected over direct, joining over ziti: direct' (Get-StaleHubTransport $never 'ziti') 'direct'
Check 'never connected over the same transport: nothing to replace' (Get-StaleHubTransport $never 'direct') ''
Check 'a room that has connected is never replaced' (Get-StaleHubTransport $heard 'ziti') ''
Check 'a room attached now is never replaced' (Get-StaleHubTransport $up 'ziti') ''

# ── provision-room.ps1 uses them where it should ────────────────────────────

$src = Get-Content -LiteralPath $prov -Raw
Check-Match 'the pick passes the JWT flags' $src 'Select-JoinTransport \$hub\.Transport \(\[bool\] \(\$ZitiJwt -or \$ZitiJwtCommand\)\)'
Check-Match 'the pick passes room.json and then the manifest' $src '\$joinedTransport "\$\(\$manifest\.transport\)"'
Check 'the pick comes after the remote state is read' ($src.IndexOf('$pick = Select-JoinTransport') -gt $src.IndexOf('$state = ConvertFrom-KeyValue $st.Out')) $true
Check 'the pick comes before the one-room check' ($src.IndexOf('$pick = Select-JoinTransport') -lt $src.IndexOf('# ── 4. one room per machine')) $true
Check-Match 'a stale entry is removed without --force' $src "Invoke-Hub @\('rooms', 'rm', \`$Name\)"
Check 'the old pick that ignored the JWT is gone' ($src -match "if \('direct' -in \`$tl\) \{ 'direct' \} else \{ \`$tl\[0\] \} \}") $false

Write-Host "`n$($script:ran - $script:failed)/$script:ran passed"
if ($script:failed) { exit 1 }
