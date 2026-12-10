# deploy-akm.ps1 - pack gofast for the hosted service at akm.kubap.pl (plan "akm.kubap.pl", step B6).
#
#   .\deploy-akm.ps1            # build + pack into dist-akm\akm-<commit>.zip
#
# It never touches the server; it prints the steps to run there. The zip unpacks into this layout:
#
#   akm\
#     gofast.exe
#     third_party\wred\   the sandbox, for new sensor script versions the static reader cannot read
#     .env.example        copy to .env and fill in (the .env itself is never packed)
#     data\jsrun\         the node/python tools: code, safe to overwrite on every deploy
#     seed\               the stores as they are here: copy into data\ on the FIRST deploy only
#
# serve finds data\ beside the exe by itself and works there, whatever folder pm2 starts it from.
#
#   .\deploy-akm.ps1 -Local     # install the same layout into akm\ here, to run the final service locally:
#                               #   akm\gofast.exe serve
#                               # gofast.exe and data\jsrun\ are replaced; .env and the stores in data\ are kept.
#                               # Everything it writes there is gitignored; akm\*.go stays the source.
param([switch]$Local)
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot

# wred, the sandbox: a new sensor script version that cannot be read statically is resolved by it ONCE (/sensor-sandbox),
# then cached for /sensor. gofast finds it at <exe dir>\third_party\wred\wred.exe. Fetched by third_party\wred\fetch.ps1.
function Copy-Wred($root) {
    $src = 'third_party\wred\wred.exe'
    if (-not (Test-Path $src)) { throw "$src is missing: run third_party\wred\fetch.ps1 first" }
    $dst = Join-Path $root 'third_party\wred'
    New-Item -ItemType Directory -Force $dst | Out-Null
    Copy-Item $src $dst -Force
}

# The jsrun\ fingerprint baked into the exe (main.jsrunWant), so serve warns when an install kept an old jsrun\.
# Must match buildinfo.go jsrunHash: sha256 of "<name>\n<sha256 hex>\n" per tool file in ordinal name order, 12 hex.
function Get-JsrunHash($dir) {
    $names = [string[]](Get-ChildItem $dir -File | Where-Object { $_.Extension -in '.js', '.py', '.json' -and $_.Name -notlike '_*' } | ForEach-Object Name)
    [Array]::Sort($names, [StringComparer]::Ordinal)
    $sha = [Security.Cryptography.SHA256]::Create()
    $text = ''
    foreach ($n in $names) {
        $fh = $sha.ComputeHash([IO.File]::ReadAllBytes((Join-Path $dir $n)))
        $text += $n + "`n" + (($fh | ForEach-Object { $_.ToString('x2') }) -join '') + "`n"
    }
    $all = $sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($text))
    (($all | ForEach-Object { $_.ToString('x2') }) -join '').Substring(0, 12)
}
$jsrunFlag = '-X main.jsrunWant=' + (Get-JsrunHash (Join-Path $PSScriptRoot 'jsrun'))

if ($Local) {
    $run = Join-Path $PSScriptRoot 'akm'
    $exe = Join-Path $run 'gofast.exe'
    if (Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe }) {
        throw "akm\gofast.exe is running; stop it first (Ctrl+C in its window)"
    }
    go test ./akm/ ./akamai/... ; if ($LASTEXITCODE -ne 0) { throw 'tests failed' }
    go test -run 'TestGolden|TestServeHome' . ; if ($LASTEXITCODE -ne 0) { throw 'golden test failed: the answers changed' }
    go build -ldflags $jsrunFlag -o $exe . ; if ($LASTEXITCODE -ne 0) { throw 'build failed' }
    Copy-Wred $run
    $data = Join-Path $run 'data'
    $jsrun = Join-Path $data 'jsrun'
    New-Item -ItemType Directory -Force (Join-Path $data 'sensor'), $jsrun | Out-Null
    Get-ChildItem jsrun -File | Where-Object { $_.Extension -in '.js', '.py', '.json' -and $_.Name -notlike '_*' } |
        Copy-Item -Destination $jsrun -Force
    # the stores: copied once, then they belong to the running service (it learns into them)
    foreach ($f in 'sbsd_builds.json', 'sbsd_builds_static.json') {
        if (-not (Test-Path (Join-Path $data $f))) { Copy-Item $f $data }
    }
    foreach ($f in 'seed_cache.json', 'scriptdata_cache.json', 'chrome_builds.json') {
        if ((Test-Path "sensor\$f") -and -not (Test-Path (Join-Path $data "sensor\$f"))) { Copy-Item "sensor\$f" (Join-Path $data 'sensor') }
    }
    if (-not (Test-Path (Join-Path $data 'sbsdstatic'))) { Copy-Item -Recurse sbsdstatic (Join-Path $data 'sbsdstatic') }
    if (-not (Test-Path (Join-Path $data 'sensor\vendor'))) { Copy-Item -Recurse sensor\vendor (Join-Path $data 'sensor\vendor') }
    $needCi = -not (Test-Path (Join-Path $jsrun 'node_modules'))
    if ($needCi) { Push-Location $jsrun; npm ci --silent; Pop-Location }
    $envFile = Join-Path $run '.env'
    if (-not (Test-Path $envFile)) {
        @'
# local run of the final akm service (akm\gofast.exe serve). Never committed.
AKM_DB_URL=postgres://akm:akmlocal@127.0.0.1:5432/akm?sslmode=disable
AKM_ADMIN_TOKEN=local-admin-token-123
AKM_ALLOW_LOCAL=1
GOFAST_ADDR=127.0.0.1:18080
'@ | Set-Content -Encoding ascii $envFile
        Write-Host "wrote akm\.env - check the database password in it" -ForegroundColor Yellow
    }
    Write-Host "installed into $run" -ForegroundColor Green
    & $exe serve --print-config | Select-Object -First 2
    Write-Host "start it with:  .\akm\gofast.exe serve      then open http://127.0.0.1:18080/"
    return
}

$commit = (git rev-parse --short HEAD).Trim()
$dirty = if (git status --porcelain -- '*.go') { '-dirty' } else { '' }
$out = Join-Path $PSScriptRoot 'dist-akm'
$stage = Join-Path $out 'akm'
if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
New-Item -ItemType Directory -Force $stage | Out-Null

Write-Host "building gofast.exe ($commit$dirty)"
go test ./akm/... ./akamai/... ; if ($LASTEXITCODE -ne 0) { throw 'tests failed' }
go test -run 'TestGolden|TestServeHome' . ; if ($LASTEXITCODE -ne 0) { throw 'golden test failed: the answers changed' }
go build -ldflags $jsrunFlag -o (Join-Path $stage 'gofast.exe') . ; if ($LASTEXITCODE -ne 0) { throw 'build failed' }
Copy-Wred $stage

# code: the tools the engine runs (no node_modules: `npm ci` on the server)
$jsrun = Join-Path $stage 'data\jsrun'
New-Item -ItemType Directory -Force $jsrun | Out-Null
Get-ChildItem jsrun -File | Where-Object { $_.Extension -in '.js', '.py', '.json' -and $_.Name -notlike '_*' } |
    Copy-Item -Destination $jsrun

# data: the learned SBSD builds, the static donors, the sensor caches and the vendor fixture
$seed = Join-Path $stage 'seed'
New-Item -ItemType Directory -Force (Join-Path $seed 'sensor') | Out-Null
Copy-Item sbsd_builds.json, sbsd_builds_static.json $seed
Copy-Item -Recurse sbsdstatic (Join-Path $seed 'sbsdstatic')
Copy-Item sensor\seed_cache.json, sensor\scriptdata_cache.json (Join-Path $seed 'sensor')
if (Test-Path sensor\chrome_builds.json) { Copy-Item sensor\chrome_builds.json (Join-Path $seed 'sensor') }
Copy-Item -Recurse sensor\vendor (Join-Path $seed 'sensor\vendor')

@'
# akm .env - beside gofast.exe on the server only (never commit, never pack). The real environment wins.
AKM_DB_URL=postgres://akm:CHANGE_ME@127.0.0.1:5432/akm?sslmode=disable
AKM_ADMIN_TOKEN=CHANGE_ME_at_least_12_chars
AKM_HISTORY_DAYS=30
GOFAST_ADDR=127.0.0.1:8190
# GOFAST_HOME=data          (the default: the data folder beside the exe)
# production calls no external API: no BYPASS_API_KEY, GOFAST_SBSD_AUTOLEARN or GOFAST_DEBUG_EXTERNAL here
# GOFAST_NODE_WORKER is ON by default (warm node host for the SBSD oracle; ~1.5-2 s/body -> fast). Set to 0 to opt out.
# GOFAST_PYTHON=C:\Python312\python.exe
# GEN1205 (the perf/s219..s240/sww.ext block + doubled sww) is PER-DELIVERY and now AUTO-DETECTED per script
#   version: serve classifies each login delivery once from a wred-sandbox sensor and caches the verdict
#   (ScriptData.gen1205Known), so no static value is set here — it adapts as Akamai rotates generations.
#   Requires the sandbox: GOFAST_SENSOR_AUTOSANDBOX=1 (below) AND the wred binary present (not GOFAST_NO_WRED).
#   Without the sandbox the verdict stays false (the current non-GEN1205 generation). GOFAST_GEN1205=on|off is a
#   manual override for debugging only; leave it unset in production.
GOFAST_SENSOR_AUTOSANDBOX=1
'@ | Set-Content -Encoding ascii (Join-Path $stage '.env.example')

$zip = Join-Path $out "akm-$commit$dirty.zip"
if (Test-Path $zip) { Remove-Item $zip }
Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zip
$size = [math]::Round((Get-Item $zip).Length / 1MB, 1)
Write-Host "packed $zip ($size MB)" -ForegroundColor Green

$dir = 'C:\Apps\eioa\akm'
Write-Host @"

On the server, in $dir

  first deploy
    1. DNS: akm.kubap.pl A -> this server
    2. Caddyfile:   akm.kubap.pl {
                        reverse_proxy 127.0.0.1:8190
                    }
       then: caddy reload
    3. node LTS and python (numpy, scipy) on PATH
    4. unzip $(Split-Path $zip -Leaf) into $dir        (cmd: tar -xf <zip>)
    5. robocopy seed data /E           (the stores; only this first time)
    6. copy .env.example .env, fill in AKM_DB_URL (any existing database: akm keeps its tables in schema akm)
       and AKM_ADMIN_TOKEN
    7. cd data\jsrun; npm ci; cd ..\..
    8. start it. In its own window:    gofast.exe serve
       or under pm2:                   pm2 start $dir\gofast.exe --name akm -- serve
                                        pm2 save            (so it comes back after a reboot)
       (gofast loads .env and data\ beside the exe itself, so pm2 needs no env or cwd set.)

  every later deploy
    1. STOP the exe so the file can be overwritten:   pm2 stop akm      (or Ctrl+C in the akm window)
    2. unzip over $dir (gofast.exe, wred and data\jsrun\ are replaced; .env and the stores in data\ are not
       touched, seed\ is only a copy you can ignore or delete)
    3. cd data\jsrun; npm ci; cd ..\..   (only when package.json changed)
    4. MERGE harvested SBSD donors into the live store (the stores in data\ are NOT replaced on a later deploy, so
       any real-body donors harvested since the last deploy must be imported — additive, keeps what the server
       learned; it also copies each donor's static read from seed\sbsdstatic into data\sbsdstatic so the server's
       pick_donor can use the donor when it auto-learns a NEW same-family build):
           gofast.exe sbsd import --from seed\sbsd_builds.json --store data\sbsd_builds.json
    5. start it again:   pm2 restart akm     (or gofast.exe serve in a window);  then: pm2 logs akm --lines 20

  check
    the akm window  -> "home ...\akm\data (.env: ...\akm\.env)" and "akm layer ON"
    curl https://akm.kubap.pl/healthz             -> ok
    curl -X POST https://akm.kubap.pl/sensor      -> 401 missing X-Akm-Key
    open https://akm.kubap.pl/, sign in with AKM_ADMIN_TOKEN, create a key on the Keys tab
"@
