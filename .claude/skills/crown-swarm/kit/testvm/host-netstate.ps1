# Снимок сетевых настроек ХОСТА для сравнения до/после проверок в VM (хост меняться не должен):
#   host-netstate > before.txt ; ...проверки... ; host-netstate > after.txt ; diff before.txt after.txt
# Системный прокси (HKCU и WinHTTP), адаптеры, маршруты IPv4/IPv6, DNS. Только чтение.
$ErrorActionPreference = 'SilentlyContinue'
try { [Console]::OutputEncoding = New-Object Text.UTF8Encoding $false } catch { }
'## HKCU Internet Settings'
Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings' |
    Select-Object ProxyEnable, ProxyServer, ProxyOverride, AutoConfigURL, AutoDetect | Format-List | Out-String -Width 300
'## WinHTTP'
(netsh winhttp show proxy) -join "`n"
'## Adapters'
Get-NetAdapter -IncludeHidden | Sort-Object Name | Format-Table Name, InterfaceDescription, Status, ifIndex -AutoSize | Out-String -Width 300
'## Routes'
Get-NetRoute | Where-Object { $_.DestinationPrefix -notmatch '^(ff00::/8|fe80::|224\.0\.0\.0/4|255\.255\.255\.255/32)' } |
    Sort-Object AddressFamily, DestinationPrefix, InterfaceAlias, NextHop |
    Format-Table DestinationPrefix, NextHop, InterfaceAlias, RouteMetric -AutoSize | Out-String -Width 300
'## DNS'
Get-DnsClientServerAddress | Where-Object ServerAddresses | Sort-Object InterfaceAlias, AddressFamily |
    Format-Table InterfaceAlias, AddressFamily, @{ n = 'Servers'; e = { $_.ServerAddresses -join ',' } } -AutoSize | Out-String -Width 300
