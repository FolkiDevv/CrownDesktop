# Запускается ВНУТРИ VM (через vm-run-interactive, чтобы процесс пережил сеанс PowerShell Direct):
#   vm-copy $KIT/testvm/examples C:\testvm\examples
#   vm-run-interactive -Wait 'C:\testvm\examples\start-test-server.ps1'
# Локальный тестовый сервер: shadowsocks aes-128-gcm на 127.0.0.1:18388, пароль crown-test.
# Исходящие сервера привязаны к физическому адаптеру (bind_interface), иначе при включённом TUN Crown
# его трафик снова ушёл бы в туннель и зациклился. Лог соединений: C:\testvm\server\sing-box.log.
# Ссылка для Crown: ss://YWVzLTEyOC1nY206Y3Jvd24tdGVzdA@127.0.0.1:18388#vm-local
$dir = 'C:\testvm\server'
New-Item -ItemType Directory -Force $dir | Out-Null
Get-Process sing-box -ErrorAction SilentlyContinue | Stop-Process -Force
$if = (Get-NetAdapter -Physical | Where-Object Status -eq 'Up' | Select-Object -First 1).Name
$cfg = Get-Content -Raw "$PSScriptRoot\test-server.json" | ConvertFrom-Json
$cfg.outbounds[0].bind_interface = $if
$cfg | ConvertTo-Json -Depth 10 | Set-Content -Encoding ASCII "$dir\server.json"
Remove-Item "$dir\sing-box.log" -ErrorAction SilentlyContinue
& C:\testvm\tools\sing-box.exe check -c "$dir\server.json"
if ($LASTEXITCODE) { throw 'sing-box check failed' }
$p = Start-Process C:\testvm\tools\sing-box.exe -ArgumentList "run -c $dir\server.json" -WindowStyle Hidden -PassThru
Start-Sleep 2
if ($p.HasExited) { throw "sing-box exited: $($p.ExitCode)" }
"sing-box pid $($p.Id), adapter '$if', 127.0.0.1:18388"
