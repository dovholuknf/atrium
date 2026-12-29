# Build the Windows installer from an already-built release.
#
#   bash scripts/release.sh v0.4.1              # first: the binaries and archives
#   pwsh scripts/package-windows.ps1 v0.4.1     # then: the .msi
#
# It needs the WiX toolset, a .NET tool, and builds anywhere .NET runs.
#
# It signs only when ATRIUM_SIGN_THUMBPRINT names a certificate in the machine store. An unsigned MSI installs with a
# SmartScreen warning, and Chocolatey will not accept it. What signing needs is listed at the end.

param(
    [string] $Version
)

$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $PSScriptRoot
Set-Location $here

if (-not $Version) {
    $Version = (& "$PSScriptRoot/version.ps1")
}

# The numeric MSI version. Windows Installer stores ProductVersion as up to four integers, so `v0.4.1` becomes `0.4.1`
# and `v0.5.0-rc1` becomes `0.5.0`. A dev build is stamped 0.0.0.
$msiVersion = $Version -replace '^v', ''
$msiVersion = ($msiVersion -split '-')[0]
if ($msiVersion -notmatch '^[0-9]+(\.[0-9]+){1,3}$') {
    if ($Version -eq 'dev' -or $Version -like 'dev*') {
        $msiVersion = '0.0.0'
    } elseif ($Version -match '^([0-9]+\.[0-9]+\.[0-9]+)\+') {
        $msiVersion = $Matches[1]
    } else {
        throw "cannot turn '$Version' into a numeric MSI version. want vMAJOR.MINOR.PATCH."
    }
}

$out = "build.claude/release/$Version"
if (-not (Test-Path -LiteralPath $out)) {
    throw "no release at $out. build one first:  bash scripts/release.sh $Version"
}

$binDir = Join-Path $out "atrium_${Version}_windows_amd64"
$binary = Join-Path $binDir 'atrium.exe'
if (-not (Test-Path -LiteralPath $binary)) {
    throw "no windows/amd64 binary at $binary. run scripts/release.sh $Version first."
}

# WiX from PATH, then from build.claude/bin, else installed there with `dotnet tool` at a pinned version.
$wixVersion = '5.0.2'
$toolPath = Join-Path $here 'build.claude/bin'
$wix = (Get-Command wix -CommandType Application -ErrorAction SilentlyContinue |
    Select-Object -First 1).Source
if (-not $wix) {
    $local = Join-Path $toolPath 'wix.exe'
    if (Test-Path -LiteralPath $local) { $wix = $local }
}
if (-not $wix) {
    if (-not (Get-Command dotnet -CommandType Application -ErrorAction SilentlyContinue)) {
        throw "no wix and no dotnet to install it. install the .NET SDK, or put wix on PATH."
    }
    Write-Host "wix is not here. installing it into build.claude/bin ($wixVersion)"
    New-Item -ItemType Directory -Path $toolPath -Force | Out-Null
    dotnet tool install wix --version $wixVersion --tool-path $toolPath | Out-Null
    $wix = Join-Path $toolPath 'wix.exe'
}
if (-not (Test-Path -LiteralPath $wix)) {
    throw "could not find or install wix, so there is no way to build the MSI."
}

Write-Host "atrium $Version -> Windows .msi (MSI version $msiVersion)"
Write-Host "  wix: $wix"
$thumbprint = $env:ATRIUM_SIGN_THUMBPRINT
if ($thumbprint) {
    Write-Host "  signing with certificate thumbprint $thumbprint"
} else {
    Write-Host "  UNSIGNED. set ATRIUM_SIGN_THUMBPRINT to sign. see the notes below."
}
Write-Host ""

# Any .msi already here is swept away first, because a run that failed halfway leaves a partial file that would be
# hashed.
Remove-Item -LiteralPath (Join-Path $out '*.msi') -Force -ErrorAction SilentlyContinue

$msi = Join-Path $out "atrium_${Version}_windows_amd64.msi"

# BinDir and ScriptsDir are absolute so the build does not depend on where it was invoked from.
& $wix build 'packaging/windows/atrium.wxs' `
    -arch x64 `
    -d "Version=$msiVersion" `
    -d "BinDir=$((Resolve-Path $binDir).Path)" `
    -d "ScriptsDir=$PSScriptRoot" `
    -d "DocDir=$here" `
    -o $msi
if ($LASTEXITCODE -ne 0) { throw "wix build failed." }

if ($thumbprint) {
    # signtool is in the Windows SDK, resolved from PATH. Its absence is a failure and not an unsigned MSI.
    $signtool = (Get-Command signtool.exe -ErrorAction SilentlyContinue).Source
    if (-not $signtool) {
        throw "ATRIUM_SIGN_THUMBPRINT is set but signtool.exe is not on PATH (install the Windows SDK)."
    }
    & $signtool sign /sha1 $thumbprint /fd SHA256 `
        /tr http://timestamp.digicert.com /td SHA256 $msi
    if ($LASTEXITCODE -ne 0) { throw "signtool failed." }
}

Write-Host "  $(Split-Path -Leaf $msi)"
Write-Host ""

# One checksum file, rewritten from what is present, and it covers every artefact type. The format is the lowercase
# `hash  name` that publish-release.sh reads back with `sha256sum -c`.
$lines =
    Get-ChildItem -LiteralPath $out -File |
    Where-Object { $_.Extension -in '.zip', '.gz', '.deb', '.rpm', '.pkg', '.msi' } |
    Sort-Object Name |
    ForEach-Object {
        $h = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLower()
        "$h  $($_.Name)"
    }
# LF line endings, because `sha256sum -c` takes a trailing carriage return as part of the filename.
[System.IO.File]::WriteAllText(
    (Join-Path (Resolve-Path $out).Path 'checksums.txt'),
    (($lines -join "`n") + "`n"),
    (New-Object System.Text.UTF8Encoding($false)))
$lines | ForEach-Object { Write-Host $_ }

Write-Host ""
Write-Host "in $out"
Write-Host ""
if (-not $thumbprint) {
    @'
NOTHING WAS SIGNED. To ship this without a SmartScreen warning the operator must supply:

  A code signing certificate (an OV or EV certificate from a CA, or an Azure
  Trusted Signing subscription). Import it into the machine store, then re-run:

    $env:ATRIUM_SIGN_THUMBPRINT = "<the certificate thumbprint>"
    pwsh scripts/package-windows.ps1 <version>

  An EV certificate builds SmartScreen reputation immediately. An OV one earns it
  over time and downloads. Chocolatey requires a signed binary; Scoop, which is
  already wired up in packaging/scoop-atrium.json, does not.

An unsigned MSI still installs: SmartScreen shows "More info" -> "Run anyway".
'@ | Write-Host
}
