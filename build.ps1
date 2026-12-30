# Builds taskmux.exe with its helper for WSL inside, so that one file is all
# there is to copy. Plain `go build` works too, and then looks for the helper
# beside taskmux.exe.
#
# -Version says what taskmux --version prints. Without it, git describes the
# commit: v0.1.0 on that tag, and v0.1.0-3-g1a2b3c4 three commits later.
param([string]$Version)
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$helper = 'internal/wsl/helper'
New-Item -ItemType Directory -Force $helper | Out-Null
$env:CGO_ENABLED = '0'
try {
    $env:GOOS = 'linux'
    foreach ($arch in 'amd64', 'arm64') {
        $env:GOARCH = $arch
        go build -trimpath -ldflags '-s -w' -o "$helper/taskmux-linux-$arch" .
        if ($LASTEXITCODE -ne 0) { throw "the helper for $arch did not build" }
    }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
}
if (-not $Version) {
    $Version = git describe --tags --always --dirty 2>$null
    if ($LASTEXITCODE -ne 0 -or -not $Version) { $Version = 'dev' }
}
if ($Version -notmatch '^[\w.+-]+$') { throw "the version $Version has a character that does not belong in one" }
go build -trimpath -tags embedhelper -ldflags "-X main.version=$Version" -o taskmux.exe .
if ($LASTEXITCODE -ne 0) { throw 'taskmux.exe did not build' }
"Built taskmux.exe $Version ({0:N1} MB), with the helper for WSL inside." -f ((Get-Item taskmux.exe).Length / 1MB)
