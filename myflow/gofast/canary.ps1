# canary.ps1 — the hourly health check (PLAN.md Plan v6 N3): 8 all-ours flows on 2 workers against the hosted
# server (AKM_REMOTE, AKM_KEY, BYPASS_API_KEY from akm\.env), filed as mode "canary"; the Overview's
# "Health check" panel shows the last round per step (sensor cleared, username-lookup 200, hard challenge).
#
# Run once by hand:   .\canary.ps1
# Every hour:         schtasks /Create /SC HOURLY /TN gofast-canary /TR "powershell -NoProfile -ExecutionPolicy Bypass -File $PSScriptRoot\canary.ps1"
# Stop it:            schtasks /Delete /TN gofast-canary /F
param([int]$Flows = 8, [int]$Parallel = 2)

Set-Location $PSScriptRoot
New-Item -ItemType Directory -Force runs | Out-Null
$log = Join-Path 'runs' ('canary-' + (Get-Date -Format 'MMdd-HHmm') + '.log')
go run . flow --canary --flows $Flows --parallel $Parallel --proxy-list proxies.txt --log $log
# keep a week of logs
Get-ChildItem runs\canary-*.log | Where-Object { $_.LastWriteTime -lt (Get-Date).AddDays(-7) } | Remove-Item
