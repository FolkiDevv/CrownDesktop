# Started by wl.ps1 on. Blocks the core's direct connections to the blocked probe hosts of the check config.
# Changed against the original: the known ranges are applied at once (before the slow DNS rounds), so "WL ON" takes
# effect within a second; fresh DNS answers are added afterwards.
$dir = 'C:\testvm\stand'
$hosts = 'www.google.com', 'github.com', 'www.wikipedia.org', 'www.microsoft.com'
$ranges = @('142.250.0.0/15', '172.217.0.0/16', '172.253.0.0/16', '173.194.0.0/16', '216.58.192.0/19', '74.125.0.0/16',
  '64.233.160.0/19', '108.177.0.0/17', '209.85.128.0/17', '140.82.112.0/20', '185.15.56.0/22', '208.80.152.0/22',
  '198.35.26.0/23', '103.102.166.0/24', '195.200.68.0/24')
$programs = (Get-ChildItem C:\crown\*Core*.exe).FullName
$if = (Get-NetAdapter -Physical | Where-Object Status -eq 'Up' | Select-Object -First 1).ifIndex
$dns = (Get-DnsClientServerAddress -InterfaceIndex $if -AddressFamily IPv4).ServerAddresses
$seen = [System.Collections.Generic.HashSet[string]]::new()
$ranges | ForEach-Object { [void]$seen.Add($_) }
$applied = 0
function Apply-Rules {
  if ($seen.Count -eq $script:applied) { return }
  $i = 0
  foreach ($p in $programs) {
    $name = "CrownTestWL-$i"; $i++
    $rule = Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue
    if ($rule) { Set-NetFirewallRule -DisplayName $name -RemoteAddress @($seen) }
    else { New-NetFirewallRule -DisplayName $name -Direction Outbound -Program $p -RemoteAddress @($seen) -Action Block | Out-Null }
  }
  $script:applied = $seen.Count
  "$(Get-Date -Format o) block-loop: $($script:applied) addresses for $($programs -join ',')" | Add-Content "$dir\events.log"
}
while (-not (Test-Path "$dir\wl-stop")) {
  Apply-Rules
  foreach ($h in $hosts) {
    foreach ($server in $dns) {
      foreach ($type in 'A', 'AAAA') {
        try { Resolve-DnsName $h -Server $server -Type $type -DnsOnly -QuickTimeout -ErrorAction Stop |
            Where-Object { $_.IPAddress } | ForEach-Object { [void]$seen.Add($_.IPAddress) } } catch {}
      }
    }
  }
  Apply-Rules
  Start-Sleep 3
}
Get-NetFirewallRule -DisplayName 'CrownTestWL*' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
"$(Get-Date -Format o) block-loop: stopped, rules removed" | Add-Content "$dir\events.log"
