# serve.ps1 - start the local gofast API (POST /sensor, POST /sbsd) the way the app expects it.
#
#   .\serve.ps1                    # normal start on 127.0.0.1:18080
#   .\serve.ps1 -Port 8080         # another port
#   .\serve.ps1 -Bypass            # also allow bypass.fast as a fallback for SBSD builds the script reader cannot
#                                  # read (needs $env:BYPASS_API_KEY or the app's x-api-key)
#   .\serve.ps1 -Keep              # keep the GOFAST_* variables already set in this window (experiments)
#
# What it does:
#   1. clears every GOFAST_* variable left in this window (a stale GOFAST_SBSD_STATIC=0 once turned SBSD learning
#      off and every /sbsd answered 409), unless -Keep;
#   2. rebuilds gofast.exe when any .go file is newer than it (a stale exe runs old code);
#   3. checks node and python (SBSD learning of new builds runs both);
#   4. prints the settings and starts the server. Ctrl+C stops it.
param(
    [int]$Port = 18080,
    [switch]$Bypass,
    [switch]$Keep
)
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot

# 1. a clean environment
if (-not $Keep) {
    $stale = Get-ChildItem Env: | Where-Object { $_.Name -like 'GOFAST_*' }
    foreach ($v in $stale) {
        Write-Host ("cleared stale {0}={1}" -f $v.Name, $v.Value) -ForegroundColor Yellow
        Remove-Item ("Env:" + $v.Name)
    }
}
if ($Bypass) {
    $env:GOFAST_SBSD_AUTOLEARN = '1'
    if (-not $env:BYPASS_API_KEY) {
        Write-Host 'note: -Bypass without $env:BYPASS_API_KEY: only requests carrying an x-api-key can use it' -ForegroundColor Yellow
    }
}

# 2. a fresh exe
$exe = Join-Path $PSScriptRoot 'gofast.exe'
$newest = Get-ChildItem -Recurse -Filter *.go -File | Where-Object { $_.FullName -notmatch '\\(node_modules|third_party)\\' } |
    Sort-Object LastWriteTime -Descending | Select-Object -First 1
if (-not (Test-Path $exe) -or $newest.LastWriteTime -gt (Get-Item $exe).LastWriteTime) {
    Write-Host ("building gofast.exe ({0} is newer than the exe)..." -f $newest.Name)
    go build -o gofast.exe .
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
}

# 3. the tools SBSD learning needs
foreach ($tool in 'node', 'python') {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) {
        Write-Host "WARNING: $tool not found - new SBSD builds cannot be learned (409/422)" -ForegroundColor Red
    }
}
python -c "import numpy, scipy" 2>$null
if ($LASTEXITCODE -ne 0) {
    Write-Host 'WARNING: python lacks numpy/scipy - new SBSD builds cannot be learned (pip install numpy scipy)' -ForegroundColor Red
}

# 4. go
Write-Host ''
Write-Host ("gofast API on http://127.0.0.1:{0}" -f $Port) -ForegroundColor Green
Write-Host ("  sensor : ours (default arm)")
Write-Host ("  sbsd   : new builds learned from the script itself{0}" -f $(if ($Bypass) { ', bypass.fast as fallback' } else { ', no bypass' }))
Write-Host ''
& $exe serve --addr ("127.0.0.1:{0}" -f $Port)
