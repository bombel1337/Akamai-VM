# harvest-sbsd.ps1 — self-refresh the SBSD donor device pool + per-build templates (ROADMAP Pillar A, A3/A4).
#
# The SBSD twin of harvest-pool.ps1. It merges SBSD first posts that OUR OWN wred sessions produced into
#   - sbsd/device_pool.json   (the donor DEVICE pool BuildBodyRotated rotates devices from), and
#   - sbsd_builds.json        (the per-build TEMPLATE a new build's static learner maps onto),
# then rebuilds gofast so the refreshed pool is re-embedded. Suitable for Windows Task Scheduler so both
# SBSD pools self-refresh from sessions WE generate instead of bypass.fast bodies. It MERGES (never deletes)
# and never overwrites an existing template, so running it is always safe.
#
# ── TWO PREREQUISITES (be honest about what is blocked) ───────────────────────────────────────────────────
# (A1, shared with harvest-pool.ps1) A captured WINDOWS `wre` profile. wred's built-in profile is a Mac, and
#     a Mac SBSD body carries a Mac GPU/platform that contradicts our Windows UA. Capture one with the full
#     web-re-toolkit `wre` CLI (the vendored wred.exe cannot capture):
#         wre sandbox capture      # writes <cwd>/profiles/<id>
#         wre sandbox list
# (A3-specific) A wred SBSD *capture* — an sbsd.har holding the SBSD script GET (with ?v=) and the SBSD POST
#     {"body": ...} the script made on that captured profile. wred's `akamai` target solves the SENSOR
#     delivery; it does not run the SBSD second-script or capture its POST today (serve_sandbox.go). Producing
#     this har is the remaining A3 producer gap. Until it lands, drop any sbsd.har captures you have into
#     -CaptureDir and the merge/embed half below runs unchanged.
#
# Fingerprint diversity: capture several distinct Windows machines and harvest a session from each — every
# distinct device becomes another donor, so BuildBodyRotated varies the GPU/platform per session.
#
# USAGE (merge whatever SBSD captures sit under a directory tree of sbsd.har files):
#   .\harvest-sbsd.ps1 -CaptureDir runs\wred-sbsd                       # merge + embed
#   .\harvest-sbsd.ps1 -CaptureDir runs\wred-sbsd -RequireCleared       # only cleared-session devices
#   .\harvest-sbsd.ps1 -CaptureDir runs\wred-sbsd -DryRun               # report, write nothing
#
# Register for a nightly refresh (run once from this directory):
#   $action  = New-ScheduledTaskAction -Execute "powershell.exe" `
#       -Argument "-NoProfile -ExecutionPolicy Bypass -File `"$PWD\harvest-sbsd.ps1`" -CaptureDir `"$PWD\runs\wred-sbsd`""
#   $trigger = New-ScheduledTaskTrigger -Daily -At 4am
#   Register-ScheduledTask -TaskName "gofast-sbsd-pool-refresh" -Action $action -Trigger $trigger

param(
    [Parameter(Mandatory = $true)] [string] $CaptureDir,   # dir tree of wred sbsd.har captures (any depth)
    [string] $Out           = "sbsd/device_pool.json",     # donor device pool to grow (merged into)
    [string] $Store         = "sbsd_builds.json",          # build store to add missing templates to
    [switch] $RequireCleared,                              # only harvest from sessions that cleared _abck ~0~
    [switch] $Replace,                                     # overwrite the pool instead of merging (rare)
    [switch] $DryRun,                                      # report only, write nothing
    [switch] $NoBuild                                      # skip the re-embed rebuild
)

$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

$log = Join-Path $PSScriptRoot "harvest-sbsd.log"
function Say($m) {
    $line = "{0}  {1}" -f (Get-Date -Format "yyyy-MM-dd HH:mm:ss"), $m
    Write-Host $line
    Add-Content -Path $log -Value $line -Encoding utf8
}

if (-not (Test-Path $CaptureDir)) { throw "capture dir not found: $CaptureDir (see the prerequisites in this script)" }

# Build a fresh gofast so the harvest and the embed use the same code.
Say "building gofast..."
go build -o gofast.exe .
if ($LASTEXITCODE -ne 0) { throw "go build failed" }

# Merge the wred SBSD captures into the device pool AND the template store. wred-pool skips any body a run
# marked sbsd=="bypass", validates every body (decodes to a real first post carrying a device), de-dupes
# donors, and never overwrites a stored template.
$harvestArgs = @("sbsd", "wred-pool", "--out", $Out, "--store", $Store, $CaptureDir)
if ($RequireCleared) { $harvestArgs += "--require-cleared" }
if ($Replace)        { $harvestArgs += "--replace" }
if ($DryRun)         { $harvestArgs += "--dry-run" }

Say "harvesting SBSD captures from $CaptureDir -> $Out (+ templates -> $Store)"
& .\gofast.exe @harvestArgs
if ($LASTEXITCODE -ne 0) { throw "sbsd wred-pool exited $LASTEXITCODE" }

if (Test-Path $Out) {
    $pool = Get-Content $Out -Raw | ConvertFrom-Json
    Say ("device_pool now holds {0} donor device(s) -> {1}" -f $pool.devices.Count, $Out)
}

# Rebuild so the refreshed sbsd/device_pool.json is embedded into the binary (donor.go //go:embed).
if ($DryRun) {
    Say "done — dry run, nothing written"
} elseif (-not $NoBuild) {
    Say "rebuilding gofast to embed the refreshed donor pool..."
    go build -o gofast.exe .
    if ($LASTEXITCODE -ne 0) { throw "embed rebuild failed" }
    Say "done — gofast.exe now embeds the refreshed SBSD donor pool"
} else {
    Say "done — pool written; rebuild gofast to embed it (-NoBuild was set)"
}
