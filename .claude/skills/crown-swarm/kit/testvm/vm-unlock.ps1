# Освободить свою тестовую VM (обязательно, и при ошибке тоже): vm-unlock [-VM <имя>].
# Какую — как у остальных vm-*: -VM / CROWN_VM, иначе та, что занята этим агентом, иначе CrownTestVM.
param([string]$VM)
. "$PSScriptRoot\lib\common.ps1"
if ($VM) { Select-TvmVm $VM }
$li = Get-TvmLockInfo $TVM.Lock
if (-not $li) { "VM $($TVM.VmName) и так свободна"; exit 0 }
$key = Get-TvmSessionKey
if ($li.Session -and $key -and $li.Session -ne $key -and -not $VM -and -not $env:CROWN_VM) {
    Write-Error "VM $($TVM.VmName) занята другим агентом ($($li.Owner)) — не трогаю. Своя VM указывается явно: vm-unlock -VM <имя>"
    exit 1
}
Remove-Item -Recurse -Force $TVM.Lock
"VM $($TVM.VmName) свободна"
