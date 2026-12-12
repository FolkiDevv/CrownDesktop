# INSIDE the VM via vm-run-interactive -Wait. Starts the subscription and both server groups.
$dir = 'C:\testvm\stand'
Get-CimInstance Win32_Process -Filter "Name='sing-box.exe' or Name='python.exe'" | Where-Object CommandLine -match 'stand' | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
$if = (Get-NetAdapter -Physical | Where-Object Status -eq 'Up' | Select-Object -First 1).Name
$ip = (Get-NetIPAddress -InterfaceAlias $if -AddressFamily IPv4 | Select-Object -First 1).IPAddress
Start-Process python -ArgumentList "$dir\stand.py $ip `"$if`"" -WindowStyle Hidden -RedirectStandardOutput "$dir\stand.out" -RedirectStandardError "$dir\stand.err"
Start-Sleep 3
foreach ($g in 'ordinary', 'wl') {
  & C:\testvm\tools\sing-box.exe check -c "$dir\$g.json"; if ($LASTEXITCODE) { throw "check $g failed" }
  Start-Process C:\testvm\tools\sing-box.exe -ArgumentList "run -c $dir\$g.json" -WindowStyle Hidden -RedirectStandardError "$dir\$g.log"
}
Start-Sleep 2
Get-Content "$dir\links.txt"
Get-CimInstance Win32_Process -Filter "Name='sing-box.exe'" | Select-Object ProcessId, CommandLine | Format-Table -AutoSize | Out-String -Width 300
