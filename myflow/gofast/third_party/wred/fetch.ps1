# Installs the pinned wred sidecar next to this script and verifies it against SHA256SUMS.
#   .\third_party\wred\fetch.ps1                 # download the pinned release
#   .\third_party\wred\fetch.ps1 -From D:\wre-bin\wred.exe   # copy an existing binary instead
param([string]$From = "")

$ErrorActionPreference = "Stop"
$version = "v3.1.1"
$asset = "wred-x86_64-pc-windows-msvc"
$dir = $PSScriptRoot
$dest = Join-Path $dir "wred.exe"

$line = Get-Content (Join-Path $dir "SHA256SUMS") | Where-Object { $_ -match "\s$asset$" }
if (-not $line) { throw "SHA256SUMS has no entry for $asset" }
$want = ($line -split "\s+")[0].ToLower()

$tmp = "$dest.download"
if ($From -ne "") {
    Copy-Item -LiteralPath $From -Destination $tmp -Force
} else {
    $url = "https://github.com/proofofbots/web-re-toolkit/releases/download/$version/$asset"
    Write-Host "downloading $url"
    Invoke-WebRequest -Uri $url -OutFile $tmp -UseBasicParsing
}

$got = (Get-FileHash -Algorithm SHA256 -LiteralPath $tmp).Hash.ToLower()
if ($got -ne $want) {
    Remove-Item -LiteralPath $tmp -Force
    throw "checksum mismatch for ${asset}: got $got, want $want"
}
Move-Item -LiteralPath $tmp -Destination $dest -Force
Write-Host "wred $version installed at $dest (sha256 $got)"
