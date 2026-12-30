# Builds taskmux.exe with its helper for WSL inside, so that one file is all
# there is to copy. Plain `go build` works too, and then looks for the helper
# beside taskmux.exe.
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
go build -trimpath -tags embedhelper -o taskmux.exe .
if ($LASTEXITCODE -ne 0) { throw 'taskmux.exe did not build' }
"Built taskmux.exe ({0:N1} MB), with the helper for WSL inside." -f ((Get-Item taskmux.exe).Length / 1MB)
