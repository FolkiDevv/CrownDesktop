# INSIDE the VM via vm-run-interactive: C:\testvm\stand\start-stand.ps1 [-Ordinary 3]
# Starts the subscription, both server groups (sing-box on 127.0.0.1) and the relay on the public ports.
param([int]$Ordinary = 3)
$dir = 'C:\testvm\stand'
Get-CimInstance Win32_Process -Filter "Name='sing-box.exe' or Name='python.exe'" | Where-Object CommandLine -match 'stand' | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
Remove-Item "$dir\relay.json", "$dir\links.txt" -ErrorAction SilentlyContinue
$if = (Get-NetAdapter -Physical | Where-Object Status -eq 'Up' | Select-Object -First 1).Name
$ip = (Get-NetIPAddress -InterfaceAlias $if -AddressFamily IPv4 | Select-Object -First 1).IPAddress
# The relay listens on all addresses: allow its ports once, so no firewall prompt covers the desktop.
$py = (Get-Command python).Source
foreach ($proto in 'TCP', 'UDP') {
  if (-not (Get-NetFirewallRule -DisplayName "CrownTestStand-$proto" -ErrorAction SilentlyContinue)) {
    New-NetFirewallRule -DisplayName "CrownTestStand-$proto" -Direction Inbound -Program $py -Protocol $proto -LocalPort 18501-18699 -Action Allow | Out-Null
  }
}
Start-Process python -ArgumentList "$dir\stand.py --host $ip --iface `"$if`" --ordinary $Ordinary" -WindowStyle Hidden -RedirectStandardOutput "$dir\stand.out" -RedirectStandardError "$dir\stand.err"
for ($i = 0; $i -lt 30 -and -not (Test-Path "$dir\links.txt"); $i++) { Start-Sleep 1 }
foreach ($g in 'ordinary', 'wl') {
  & C:\testvm\tools\sing-box.exe check -c "$dir\$g.json"; if ($LASTEXITCODE) { throw "check $g failed" }
  Start-Process C:\testvm\tools\sing-box.exe -ArgumentList "run -c $dir\$g.json" -WindowStyle Hidden -RedirectStandardError "$dir\$g.log"
}
Start-Process python -ArgumentList "$dir\relay.py" -WindowStyle Hidden -RedirectStandardOutput "$dir\relay.out" -RedirectStandardError "$dir\relay.err"
Start-Sleep 3
Get-Content "$dir\links.txt"
Get-Content "$dir\relay.out", "$dir\relay.err" -ErrorAction SilentlyContinue
Get-CimInstance Win32_Process -Filter "Name='sing-box.exe' or Name='python.exe'" | Select-Object ProcessId, CommandLine | Format-Table -AutoSize | Out-String -Width 300
