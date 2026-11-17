# monitor.ps1 — the self-healing watch (ROADMAP B2). Polls `gofast canary` (a read-only GET of
# <base>/healthz, NO flow) every N minutes and writes a clear WARN line to a rolling log + the console
# whenever the hosted server is down OR Akamai shipped a shape we cannot read yet (X-Gofast-New-Shapes > 0).
# On WARN it can raise a Windows toast. It never runs a sensor, a flow or any account action.
#
# Run in the foreground (Ctrl-C to stop):
#   .\monitor.ps1                       # polls https://akm.kubap.pl every 5 min
#   .\monitor.ps1 -Minutes 1            # every minute
#   .\monitor.ps1 -Url https://akm.kubap.pl -Toast
#
# Run once (for Task Scheduler — schedule the recurrence THERE, see the snippet below):
#   .\monitor.ps1 -Once
#
# Task Scheduler (every 5 minutes, survives logoff):
#   $a = New-ScheduledTaskAction -Execute 'powershell.exe' `
#        -Argument "-NoProfile -ExecutionPolicy Bypass -File `"$PWD\monitor.ps1`" -Once -Toast"
#   $t = New-ScheduledTaskTrigger -Once -At (Get-Date) `
#        -RepetitionInterval (New-TimeSpan -Minutes 5) -RepetitionDuration ([TimeSpan]::MaxValue)
#   Register-ScheduledTask -TaskName gofast-monitor -Action $a -Trigger $t -RunLevel Highest
#   # stop it:  Unregister-ScheduledTask -TaskName gofast-monitor -Confirm:$false
#
# Pointing WARN at email / Slack (not implemented here — one line in Send-Alert below):
#   Slack:  Invoke-RestMethod -Uri $env:GOFAST_SLACK_WEBHOOK -Method Post -ContentType 'application/json' `
#             -Body (@{ text = $Message } | ConvertTo-Json)
#   Email:  Send-MailMessage -To ops@you.tld -From gofast@you.tld -Subject 'gofast WARN' -Body $Message `
#             -SmtpServer smtp.you.tld
#   PagerDuty / Opsgenie: POST $Message to their events API the same way.
# Keep the external call INSIDE Send-Alert so the probe itself stays dependency-free.

param(
  [string]$Url     = '',          # health base; default $env:AKM_REMOTE, else gofast's local default
  [int]   $Minutes = 5,           # poll interval (ignored with -Once)
  [switch]$Once,                  # one probe then exit (Task Scheduler drives the recurrence)
  [switch]$Toast,                 # raise a Windows toast on WARN
  [string]$LogDir  = 'runs'
)

Set-Location $PSScriptRoot
New-Item -ItemType Directory -Force $LogDir | Out-Null
$logFile = Join-Path $LogDir ('monitor-' + (Get-Date -Format 'yyyyMMdd') + '.log')

function Send-Alert([string]$Message) {
  # ONE place to fan WARN out to email/Slack/PagerDuty — see the header. Toast is the only built-in.
  if ($Toast) {
    try {
      Add-Type -AssemblyName System.Windows.Forms -ErrorAction Stop
      $n = New-Object System.Windows.Forms.NotifyIcon
      $n.Icon = [System.Drawing.SystemIcons]::Warning
      $n.BalloonTipTitle = 'gofast canary WARN'
      $n.BalloonTipText  = $Message
      $n.Visible = $true
      $n.ShowBalloonTip(10000)
      Start-Sleep -Milliseconds 200
      $n.Dispose()
    } catch { }
  }
  # if ($env:GOFAST_SLACK_WEBHOOK) { Invoke-RestMethod -Uri $env:GOFAST_SLACK_WEBHOOK -Method Post -ContentType 'application/json' -Body (@{ text = $Message } | ConvertTo-Json) }
}

function Invoke-Probe {
  $argv = @('run', '.', 'canary', '--quiet')
  if ($Url) { $argv += @('--url', $Url) }
  $out  = & go @argv 2>&1 | Out-String
  $code = $LASTEXITCODE
  $out  = $out.TrimEnd()

  if ($code -eq 0) {
    $line = "OK   $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss')  healthy, new-shapes=0"
    Add-Content -Path $logFile -Value $line -Encoding utf8
    Write-Host $line -ForegroundColor Green
  } else {
    # --quiet printed the WARN detail (and artifact paths) on a non-zero exit.
    $banner = "WARN $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss')  gofast canary exit=$code"
    Add-Content -Path $logFile -Value $banner -Encoding utf8
    if ($out) { Add-Content -Path $logFile -Value $out -Encoding utf8 }
    Write-Host $banner -ForegroundColor Red
    if ($out) { Write-Host $out -ForegroundColor Yellow }
    Send-Alert "$banner`n$out`nPlaybook: SHAPE_TWEAK_PLAYBOOK.md"
  }
}

if ($Once) {
  Invoke-Probe
} else {
  Write-Host "gofast monitor: polling every $Minutes min (Ctrl-C to stop). Log: $logFile" -ForegroundColor Cyan
  while ($true) {
    Invoke-Probe
    Start-Sleep -Seconds ($Minutes * 60)
  }
}
