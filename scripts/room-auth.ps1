# One claude token per room. For each room in room-auth-rooms.json: print its name, run `claude setup-token` (you sign in in the
# browser), take the token from its output (or a paste if it printed none), and it is written to ~/.atrium/room-auth/env on that room (the room reads that file at every
# runner launch). The token goes over ssh stdin, never a command line. A room ssh cannot reach is skipped. Restart a room
# after, for it to read the file.   pwsh -File scripts/room-auth.ps1
# Rooms: name, and ssh (a Host alias) or local: true.
param([string] $RoomsFile = (Join-Path $PSScriptRoot 'room-auth-rooms.json'), [string] $Ssh = 'ssh')
$ErrorActionPreference = 'Stop'
$sh = @'
d=$HOME/.atrium/room-auth; f=$d/env; umask 077
mkdir -p "$d" && chmod 700 "$d" && { grep -v '^CLAUDE_CODE_OAUTH_TOKEN=' "$f" 2>/dev/null; tr -d '\r'; } > "$f.new" && mv "$f.new" "$f" && echo stored
'@
$ps = @'
$d = Join-Path $HOME '.atrium\room-auth'; New-Item -ItemType Directory -Force $d | Out-Null; $f = Join-Path $d 'env'
$sec = New-Object Security.AccessControl.FileSecurity; $sec.SetAccessRuleProtection($true, $false)
$sec.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule([Security.Principal.WindowsIdentity]::GetCurrent().Name, 'FullControl', 'Allow')))
$keep = @(if (Test-Path $f) { Get-Content $f | Where-Object { $_ -notlike 'CLAUDE_CODE_OAUTH_TOKEN=*' } })
$s = New-Object IO.FileStream("$f.new", 'Create', 'Write', 'None', 4096, 'None', $sec)
$b = [Text.Encoding]::ASCII.GetBytes((($keep + [Console]::In.ReadToEnd().Trim()) -join "`n") + "`n"); $s.Write($b, 0, $b.Length); $s.Close()
Move-Item -Force "$f.new" $f; 'stored'
'@
$sshArgs = @('-o', 'BatchMode=yes', '-o', 'ConnectTimeout=20')
$bad = 0
foreach ($r in @((Get-Content $RoomsFile -Raw | ConvertFrom-Json).rooms)) {
    Write-Host "room-auth $($r.name)"
    $isWin = $env:OS -eq 'Windows_NT'
    if (-not $r.local) {
        & $Ssh @sshArgs $r.ssh uname -s *> $null
        if ($LASTEXITCODE -eq 255) { Write-Host "skip $($r.name)"; continue }
        $isWin = $LASTEXITCODE -ne 0
    }
    # setup-token erases its screen on exit, token and all, so read the token from its output
    $out = (& claude setup-token 2>&1 | Out-String) -replace '\x1b\[[0-9;?]*[A-Za-z]', ''
    $tok = if ($out -match '(sk-ant-oat01-[A-Za-z0-9_-]{80,})') { $Matches[1] } elseif ([Console]::IsInputRedirected) { ([Console]::In.ReadLine() + '').Trim() } else { [Net.NetworkCredential]::new('', (Read-Host -AsSecureString "paste the token for $($r.name)")).Password }
    if ($tok -notmatch '^[A-Za-z0-9._~+/=:-]+$') { Write-Host "fail $($r.name) no usable token"; $bad++; continue }
    $in = "CLAUDE_CODE_OAUTH_TOKEN=$tok"
    if ($isWin) {
        $enc = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes("`$ProgressPreference='SilentlyContinue'`n$ps"))
        $o = if ($r.local) { $in | & powershell -NoProfile -EncodedCommand $enc } else { $in | & $Ssh @sshArgs $r.ssh "powershell -NoProfile -EncodedCommand $enc" }
    } else {
        # no double quote in the command, so a .cmd shim or Windows ssh cannot mangle it
        $b = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes("unset IFS; set +f`n" + $sh.Replace("`r", '')))
        $inner = "set -f; IFS=; eval `$(printf %s $b | (base64 -d 2>/dev/null || base64 -D))"
        $o = if ($r.local) { $in | & sh -c $inner } else { $in | & $Ssh @sshArgs $r.ssh "sh -c '$inner'" }
    }
    if (@($o) -contains 'stored') { Write-Host "stored $($r.name), restart it" } else { Write-Host "fail $($r.name) the file was not written"; $bad++ }
}
if ($bad) { exit 1 }
