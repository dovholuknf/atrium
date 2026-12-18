# room-common.ps1 is dot-sourced by the room-*.ps1 scripts and provision-room.ps1: `. (Join-Path $PSScriptRoot 'room-common.ps1')`.
# It holds what they all did the same way, so a fix is made once. It reads $Ssh and $sshBase from the script that sources it.

function ConvertFrom-KeyValue {
    param($lines)
    $h = @{}
    foreach ($l in $lines) {
        $s = "$l"
        $i = $s.IndexOf('=')
        if ($i -gt 0) { $h[$s.Substring(0, $i).Trim()] = $s.Substring($i + 1).TrimEnd() }
    }
    $h
}

# Quote-Ps and Quote-Sh put a value inside a remote script as a literal.
function Quote-Ps { param([string] $s) "'" + ($s -replace "['\u2018\u2019\u201A\u201B]", '$0$0') + "'" }
function Quote-Sh { param([string] $s) "'" + ($s -replace "'", "'\''") + "'" }

$script:LoginPathPrefix = "lp=`$(`"`${SHELL:-/bin/sh}`" -lc 'printf %s `"`$PATH`"' 2>/dev/null); [ -n `"`$lp`" ] && PATH=`"`$lp:`$PATH`""

# Invoke-RemoteScript runs one script on the remote, or here with -Local, and returns its output and exit code.
# Windows gets -EncodedCommand, one token that cmd, Windows PowerShell and pwsh all pass untouched. Over cmd.exe's line
# limit the script is deflated and a short loader inflates it. Unix gets the script on stdin to `sh -s`, so nothing in
# it meets the login shell's quoting. -WinPrefix and -UnixPrefix are the caller's own lines in front of the script.
function Invoke-RemoteScript {
    param(
        [string] $Script,
        [string] $Target,
        [string] $Os,
        [string] $WinPrefix = '',
        [string] $UnixPrefix = $script:LoginPathPrefix,
        [string] $ErrorPref = 'Stop',
        [switch] $Local
    )
    if ($Os -eq 'windows') {
        $full = "`$ErrorActionPreference='$ErrorPref'; `$ProgressPreference='SilentlyContinue'`n"
        if (-not $Local) {
            # PATH from the registry, so what a step added is seen whatever the ssh session inherited.
            $full += "`$env:Path = (@([Environment]::GetEnvironmentVariable('Path', 'Machine'), " +
                "[Environment]::GetEnvironmentVariable('Path', 'User')) | Where-Object { `$_ }) -join ';'`n"
        }
        $full += $WinPrefix + $Script
        $enc = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($full))
        if ($enc.Length -gt 7800) {
            $ms = New-Object IO.MemoryStream
            $ds = New-Object IO.Compression.DeflateStream($ms, [IO.Compression.CompressionMode]::Compress, $true)
            $bytes = [Text.Encoding]::UTF8.GetBytes($full)
            $ds.Write($bytes, 0, $bytes.Length); $ds.Dispose()
            $loader = "`$m = New-Object IO.MemoryStream(,[Convert]::FromBase64String('$([Convert]::ToBase64String($ms.ToArray()))')); " +
                "`$r = New-Object IO.StreamReader((New-Object IO.Compression.DeflateStream(`$m, [IO.Compression.CompressionMode]::Decompress)), [Text.Encoding]::UTF8); " +
                "Invoke-Expression `$r.ReadToEnd()"
            $enc = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($loader))
            if ($enc.Length -gt 7800) { throw "remote script too long for cmd.exe ($($enc.Length))" }
        }
        if ($Local) {
            # By its full path: a session's PATH need not hold System32's WindowsPowerShell (sg4's agents do not).
            $ps = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
            $out = & $ps -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand $enc 2>&1
        } else {
            $out = & $Ssh @sshBase $Target "powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand $enc" 2>&1
        }
    } else {
        # A COMMENT LAST, because PowerShell ends what it pipes to a native command with CRLF, and `fi` followed by a
        # carriage return is not `fi`.
        $full = ($UnixPrefix.TrimEnd("`n") + "`n" + $Script) -replace "`r", ''
        $full += "`n#"
        $out = if ($Local) { $full | & sh -s 2>&1 } else { $full | & $Ssh @sshBase $Target 'sh -s' 2>&1 }
    }
    $code = $LASTEXITCODE
    # Windows PowerShell writes a CLIXML preamble to stderr for some hosts. It is noise here.
    $lines = @($out | ForEach-Object { "$_" } | Where-Object { $_ -notmatch '^#< CLIXML|^<Objs |^</Objs>' })
    [pscustomobject]@{ Out = $lines; Code = $code }
}
