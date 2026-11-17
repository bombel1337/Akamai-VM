# harvest-pool.ps1 — self-refresh the grid_clone _abck pool (ROADMAP Pillar A, A4).
#
# Runs `gofast gridpool --from-wred` against one or more captured wred profiles, merging every cleared
# session into sensor/grid_pool.json, then rebuilds gofast so the refreshed pool is embedded. Suitable for
# Windows Task Scheduler so the pool self-refreshes from sessions WE generate (wred) instead of bypass.fast.
#
# PREREQUISITE (A1 — the Windows profile gap): wred's built-in sandbox profile is a Mac and its grids must
# be posted as a Mac, while our caller's UA is fixed to Windows. A wred grid is only usable here when the
# sandbox mounts a captured WINDOWS profile. Capture one with the full web-re-toolkit `wre` CLI (NOT the
# vendored wred.exe sidecar, which cannot capture):
#
#     wre sandbox capture          # capture THIS Windows machine; writes <cwd>/profiles/<id>
#     wre sandbox list             # list the captured profile ids
#
# Run this script from the gofast directory so <cwd>/profiles is on disk for wred to mount by name.
#
# FINGERPRINT DIVERSITY: capture SEVERAL distinct Windows machines (different GPUs, screen sizes, core
# counts, canvas) and pass them all in -Profiles. Every profile is a different device in the pool, so the
# clones drawn per session vary their fingerprint instead of replaying one machine. Capture on different
# physical/VM Windows hosts, or vary the display/scaling before each `wre sandbox capture`.
#
# USAGE:
#   .\harvest-pool.ps1 -Page "https://www.zalando.<tld>/..." -Profiles win_a,win_b,win_c -Sessions 8
#   .\harvest-pool.ps1 -Page "<url>" -Profiles win_a                 # single profile
#
# Register for a nightly refresh (run from this directory once):
#   $action  = New-ScheduledTaskAction -Execute "powershell.exe" `
#       -Argument "-NoProfile -ExecutionPolicy Bypass -File `"$PWD\harvest-pool.ps1`" -Page `"<url>`" -Profiles win_a,win_b"
#   $trigger = New-ScheduledTaskTrigger -Daily -At 3am
#   Register-ScheduledTask -TaskName "gofast-grid-pool-refresh" -Action $action -Trigger $trigger

param(
    [Parameter(Mandatory = $true)] [string]   $Page,
    [Parameter(Mandatory = $true)] [string[]] $Profiles,
    [int]    $Sessions = 5,
    [string] $Out      = "sensor/grid_pool.json",
    [switch] $NoBuild,                 # skip rebuilding gofast after the merge
    [switch] $AllowMac                 # harvest Mac grids deliberately (A/B or Mac callers only)
)

$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot             # <cwd>/profiles must be the directory wred mounts from

$log = Join-Path $PSScriptRoot "harvest-pool.log"
function Say($m) {
    $line = "{0}  {1}" -f (Get-Date -Format "yyyy-MM-dd HH:mm:ss"), $m
    Write-Host $line
    Add-Content -Path $log -Value $line -Encoding utf8
}

# Build a fresh gofast first so the harvest and the embed use the same code.
Say "building gofast..."
go build -o gofast.exe .
if ($LASTEXITCODE -ne 0) { throw "go build failed" }

if ($AllowMac) { $env:GOFAST_GRIDPOOL_WRED_MAC_OK = "1" }

# Harvest each profile in turn. gridpool merges into $Out (de-duped by first-post grid), so profiles
# accumulate across calls rather than overwriting.
foreach ($p in $Profiles) {
    Say "harvesting profile '$p' ($Sessions sessions) against $Page"
    & .\gofast.exe gridpool --from-wred --page $Page --profile $p --sessions $Sessions --out $Out
    if ($LASTEXITCODE -ne 0) { Say "WARNING: profile '$p' harvest exited $LASTEXITCODE (continuing)" }
}

if ($AllowMac) { Remove-Item Env:\GOFAST_GRIDPOOL_WRED_MAC_OK -ErrorAction SilentlyContinue }

# Report the pool size the file now holds.
if (Test-Path $Out) {
    $count = (Get-Content $Out -Raw | ConvertFrom-Json).Count
    Say "grid_pool now holds $count sessions -> $Out"
}

# Rebuild so the refreshed grid_pool.json is embedded into the binary (gridclone.go //go:embed).
if (-not $NoBuild) {
    Say "rebuilding gofast to embed the refreshed pool..."
    go build -o gofast.exe .
    if ($LASTEXITCODE -ne 0) { throw "embed rebuild failed" }
    Say "done — gofast.exe now embeds the refreshed pool"
} else {
    Say "done — pool written; rebuild gofast to embed it (-NoBuild was set)"
}
