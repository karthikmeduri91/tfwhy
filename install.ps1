# tfwhy installer for Windows.
#   irm https://raw.githubusercontent.com/karthikmeduri91/tfwhy/main/install.ps1 | iex
$ErrorActionPreference = 'Stop'

$repo = 'karthikmeduri91/tfwhy'
$installDir = if ($env:TFWHY_INSTALL_DIR) { $env:TFWHY_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'tfwhy' }

$arch = if ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq 'Arm64') { 'arm64' } else { 'amd64' }

$version = $env:TFWHY_VERSION
if (-not $version) {
    $release = Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest"
    $version = $release.tag_name
}
$vernum = $version.TrimStart('v')

$zipName = "tfwhy_${vernum}_windows_${arch}.zip"
$url = "https://github.com/$repo/releases/download/$version/$zipName"
Write-Host "Downloading tfwhy $version (windows/$arch)..."

$tmp = Join-Path $env:TEMP "tfwhy-install-$(Get-Random)"
New-Item -ItemType Directory -Path $tmp -Force | Out-Null
try {
    $zipPath = Join-Path $tmp $zipName
    Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $zipPath

    # Verify checksum
    $sums = (Invoke-WebRequest -UseBasicParsing "https://github.com/$repo/releases/download/$version/checksums.txt").Content
    $expected = ($sums -split "`n" | Where-Object { $_ -match [regex]::Escape($zipName) }) -split '\s+' | Select-Object -First 1
    if (-not $expected) {
        throw "no checksum entry found for $zipName in checksums.txt — refusing to install unverified binary"
    }
    $actual = (Get-FileHash $zipPath -Algorithm SHA256).Hash.ToLower()
    if ($expected.ToLower() -ne $actual) {
        throw "checksum mismatch: expected $expected, got $actual"
    }

    Expand-Archive -Path $zipPath -DestinationPath $tmp -Force
    New-Item -ItemType Directory -Path $installDir -Force | Out-Null
    Copy-Item (Join-Path $tmp 'tfwhy.exe') (Join-Path $installDir 'tfwhy.exe') -Force

    # Add to user PATH if missing
    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if ($userPath -notlike "*$installDir*") {
        [Environment]::SetEnvironmentVariable('Path', "$userPath;$installDir", 'User')
        Write-Host "Added $installDir to your user PATH (restart your terminal to pick it up)."
    }

    Write-Host "Installed: $installDir\tfwhy.exe"
    & (Join-Path $installDir 'tfwhy.exe') version
}
finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
