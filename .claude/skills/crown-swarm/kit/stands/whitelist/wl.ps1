# INSIDE the VM via vm-run-interactive -Wait:  C:\testvm\stand\wl.ps1 on|off|ordinary-off|ordinary-on
# on:  ordinary servers stop (as in a whitelisted network) and the core's direct probes to the blocked addresses of
#      the check config fail (outbound firewall block for the core exe, IPs re-resolved every 3 s by a loop).
# off: everything back. ordinary-off/-on: only the ordinary servers (a fall back of «Авто» in an ordinary network).
param([Parameter(Mandatory)][ValidateSet('on', 'off', 'ordinary-off', 'ordinary-on')][string]$What)
$dir = 'C:\testvm\stand'
function Write-Event($text) { "$(Get-Date -Format o) $text" | Add-Content "$dir\events.log"; "$(Get-Date -Format o) $text" }
function Stop-Ordinary { Get-CimInstance Win32_Process -Filter "Name='sing-box.exe'" | Where-Object CommandLine -match 'ordinary\.json' | ForEach-Object { Stop-Process -Id $_.ProcessId -Force } }
function Start-Ordinary {
  if (-not (Get-CimInstance Win32_Process -Filter "Name='sing-box.exe'" | Where-Object CommandLine -match 'ordinary\.json')) {
    Start-Process cmd -ArgumentList "/c C:\testvm\tools\sing-box.exe run -c $dir\ordinary.json 2>> $dir\ordinary.log" -WindowStyle Hidden
  }
}
switch ($What) {
  'on' {
    Remove-Item "$dir\wl-stop" -ErrorAction SilentlyContinue
    Start-Process powershell -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File $dir\block-loop.ps1" -WindowStyle Hidden
    Stop-Ordinary
    Start-Sleep 1
    Write-Event 'WL ON (ordinary servers stopped, blocked probes firewalled)'
  }
  'off' {
    New-Item -ItemType File "$dir\wl-stop" -Force | Out-Null
    Start-Sleep 4
    Get-NetFirewallRule -DisplayName 'CrownTestWL*' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    Start-Ordinary
    Write-Event 'WL OFF'
  }
  'ordinary-off' { Stop-Ordinary; Write-Event 'ORDINARY OFF (no whitelists)' }
  'ordinary-on' { Start-Ordinary; Write-Event 'ORDINARY ON' }
}
