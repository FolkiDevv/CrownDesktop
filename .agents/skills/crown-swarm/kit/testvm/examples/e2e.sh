#!/usr/bin/env bash
# Сквозная проверка Crown в тестовой VM: деплой → тестовый сервер → импорт профиля → системный прокси → TUN →
# откат VM → сравнение сети хоста до/после.
#   examples/e2e.sh <каталог деплоя (build-crown/deployment/windows-amd64)> <каталог результатов на D:>
# Блокировку VM должен держать вызывающий: vm-lock <кто> … vm-unlock.
# Код выхода 0 — все проверки прошли. Скриншоты и логи — в каталоге результатов.
set -euo pipefail

deploy=${1:?каталог деплоя}
out=${2:?каталог результатов}
T=$(cd "$(dirname "$0")/.." && pwd)
EX="$T/examples"
SS='ss://YWVzLTEyOC1nY206Y3Jvd24tdGVzdA@127.0.0.1:18388#vm-local'
mkdir -p "$out"
rm -f "$out/fail.png"
[ -f "$deploy/Crown.exe" ] || { echo "нет $deploy/Crown.exe" >&2; exit 2; }

step() { printf '\n=== %s\n' "$*"; }
fail() { echo "FAIL: $*" >&2; "$T/vm-screenshot" "$(cygpath -w "$out")\\fail.png" || true; exit 1; }

step "сеть хоста до"
"$T/host-netstate" > "$out/host-before.txt"

step "VM → clean"
"$T/vm-reset"

step "деплой Crown и тестовый сервер"
"$T/vm-copy" "$deploy" 'C:\crown'
"$T/vm-copy" "$EX" 'C:\testvm\examples'
"$T/vm-run-interactive" -Wait 'C:\testvm\examples\start-test-server.ps1' || fail "тестовый сервер не запустился"
"$T/vm-run-interactive" -Wait '(Start-Process C:\crown\Crown.exe -WorkingDirectory C:\crown -PassThru).Id' || fail "Crown не запустился"
"$T/vm-ui" "$EX/crown_classic.py" open || fail "не открылся классический интерфейс"

step "импорт и запуск профиля"
"$T/vm-ui" "$EX/crown_classic.py" import "$SS" || fail "импорт"
"$T/vm-ui" "$EX/crown_classic.py" start || fail "запуск профиля"

step "системный прокси"
"$T/vm-ui" "$EX/crown_classic.py" proxy on || fail "чекбокс System proxy"
"$T/vm-run-interactive" -Wait '
$s = Get-ItemProperty "HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings"
"ProxyEnable=$($s.ProxyEnable) ProxyServer=$($s.ProxyServer)"
if ($s.ProxyEnable -ne 1 -or $s.ProxyServer -notmatch "127\.0\.0\.1:2080") { "системный прокси не выставлен"; exit 1 }
$n = (Get-Content C:\testvm\server\sing-box.log).Count
$r = Invoke-WebRequest -UseBasicParsing https://github.com -TimeoutSec 60
"Invoke-WebRequest github.com: $($r.StatusCode)"
Start-Sleep 1
$hit = Get-Content C:\testvm\server\sing-box.log | Select-Object -Skip $n | Select-String "ss-in.*github\.com:443"
if (-not $hit) { "в логе сервера нет github.com — трафик шёл мимо Crown"; exit 1 }
"лог сервера: $($hit[0].Line)"' || fail "системный прокси"
"$T/vm-screenshot" "$(cygpath -w "$out")\\03-system-proxy.png"
"$T/vm-ui" "$EX/crown_classic.py" proxy off || fail "выключение System proxy"

step "TUN"
"$T/vm-ui" "$EX/crown_classic.py" tun on || fail "чекбокс Tun mode"
"$T/vm-run" '
$tun = Get-NetAdapter | Where-Object InterfaceDescription -match "sing-tun|wintun"
if (-not $tun -or $tun.Status -ne "Up") { "нет TUN-адаптера"; Get-NetAdapter | Format-Table -AutoSize | Out-String; exit 1 }
"адаптер: $($tun.Name) ($($tun.InterfaceDescription))"
$n = (Get-Content C:\testvm\server\sing-box.log).Count
$res = curl.exe -s --noproxy "*" -o NUL -w "%{http_code} %{remote_ip}" https://github.com
"curl --noproxy github.com: $res"
$ip = ($res -split " ")[1]
Start-Sleep 1
$hit = Get-Content C:\testvm\server\sing-box.log | Select-Object -Skip $n | Select-String ("ss-in.*" + [regex]::Escape($ip) + ":443")
if (-not $hit) { "в логе сервера нет $ip — трафик шёл мимо TUN"; exit 1 }
"лог сервера: $($hit[0].Line)"' || fail "TUN"
"$T/vm-screenshot" "$(cygpath -w "$out")\\04-tun.png"

step "артефакты из VM"
"$T/vm-copy" -FromGuest 'C:\testvm\ui\out' "$(cygpath -w "$out")\\ui" || true
# лог открыт работающим sing-box — сначала копия внутри VM
"$T/vm-run" 'Get-Content C:\testvm\server\sing-box.log | Set-Content C:\testvm\server-log-copy.txt' || true
"$T/vm-copy" -FromGuest 'C:\testvm\server-log-copy.txt' "$(cygpath -w "$out")\\server-sing-box.log" || true

step "VM → clean и проверка отката"
"$T/vm-reset"
"$T/vm-run-interactive" -Wait '
$s = Get-ItemProperty "HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings"
$tun = Get-NetAdapter | Where-Object InterfaceDescription -match "sing-tun|wintun"
"ProxyEnable=$($s.ProxyEnable) tun=$([bool]$tun) crown=$(Test-Path C:\crown)"
if ($s.ProxyEnable -eq 1 -or $tun -or (Test-Path C:\crown)) { exit 1 }' || fail "откат VM"

step "сеть хоста после"
"$T/host-netstate" > "$out/host-after.txt"
if diff -u "$out/host-before.txt" "$out/host-after.txt" > "$out/host-diff.txt"; then
  echo "сеть хоста не изменилась"
else
  # маршруты может менять собственный VPN пользователя; прокси хоста менять не должен никто
  cat "$out/host-diff.txt"
  grep -E '^[-+].*(Proxy|WinHTTP)' "$out/host-diff.txt" && fail "изменились настройки прокси хоста"
  echo "ВНИМАНИЕ: сеть хоста отличается (см. host-diff.txt) — проверь, не от VPN ли пользователя"
fi
echo; echo "E2E OK → $out"
