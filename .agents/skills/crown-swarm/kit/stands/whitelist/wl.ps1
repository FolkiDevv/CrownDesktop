# INSIDE the VM via vm-run-interactive -Wait:  C:\testvm\stand\wl.ps1 <what> [servers]
# on:  ordinary servers stop (as in a whitelisted network) and the core's direct probes to the blocked addresses of
#      the check config fail (outbound firewall block for the core exe, IPs re-resolved every 3 s by a loop).
# off: everything back. ordinary-off/-on: only the ordinary servers (a fall back of «Авто» in an ordinary network).
# hang|down|refuse|ok [servers]: a relay mode for servers (S01,W02 | ordinary | wl | all; default ordinary), see
#      relay.py. hang = the server accepts and stays silent, as a server blocked by whitelists does.
param([Parameter(Mandatory)][ValidateSet('on', 'off', 'ordinary-off', 'ordinary-on', 'hang', 'down', 'refuse', 'ok')][string]$What,
  [string]$Servers = 'ordinary')
$dir = 'C:\testvm\stand'
function Write-Event($text) { "$(Get-Date -Format o) $text" | Add-Content "$dir\events.log"; "$(Get-Date -Format o) $text" }
function Set-Relay($who, $mode) { Invoke-RestMethod "http://127.0.0.1:18099/mode?srv=$who&m=$mode" | ConvertTo-Json -Compress }
switch ($What) {
  'on' {
    Remove-Item "$dir\wl-stop" -ErrorAction SilentlyContinue
    Start-Process powershell -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File $dir\block-loop.ps1" -WindowStyle Hidden
    Set-Relay ordinary down
    Start-Sleep 1
    Write-Event 'WL ON (ordinary servers stopped, blocked probes firewalled)'
  }
  'off' {
    New-Item -ItemType File "$dir\wl-stop" -Force | Out-Null
    Start-Sleep 4
    Get-NetFirewallRule -DisplayName 'CrownTestWL*' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    Set-Relay ordinary ok
    Write-Event 'WL OFF'
  }
  'ordinary-off' { Set-Relay ordinary down; Write-Event 'ORDINARY OFF (no whitelists)' }
  'ordinary-on' { Set-Relay ordinary ok; Write-Event 'ORDINARY ON' }
  default { Set-Relay $Servers $What; Write-Event "$($What.ToUpper()) $Servers" }
}
