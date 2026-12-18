# Состояние тестовых VM, только чтение: READY, какие VM выдаёт vm-lock, кто держит блокировки и сколько,
# состояние каждой VM в Hyper-V (если права есть или жив диспетчер/задача), диспетчер. Блокировку не берёт.
#   vm-status            # всё
#   vm-status -NoHyperV  # без вызова Hyper-V (быстро, только файлы состояния)
param([switch]$NoHyperV)
. "$PSScriptRoot\lib\common.ps1"
$ready = Test-Path -LiteralPath (Join-Path $TVM.Root 'READY')
"READY: $(if ($ready) { 'да' } else { 'НЕТ — VM не готовы, см. Rebuild в reference/TEST-VM.md' })"
$enabled = @(Get-TvmEnabledVms | ForEach-Object Name)
$key = Get-TvmSessionKey
foreach ($vm in $TvmVms) {
    $li = Get-TvmLockInfo $vm.Lock
    $lock = 'свободна'
    if ($li) {
        $age = [int]((Get-Date) - (Get-Item -LiteralPath $vm.Lock).CreationTime).TotalMinutes
        $mine = if ($key -and $li.Session -eq $key) { ' (твоя)' } else { '' }
        $stale = if ($age -gt 30) { ' — дольше 30 мин' } else { '' }
        $lock = "занята $age мин$mine$stale`: $($li.Owner)"
    }
    "$($vm.Name): $(if ($enabled -contains $vm.Name) { 'выдаётся' } else { 'не в vms.txt' }); $lock"
}
"Диспетчер Hyper-V: $(if (Test-TvmDaemon) { 'жив' } else { 'не запущен (поднимется при первом вызове)' })"
if ($NoHyperV) { exit 0 }
$code = Invoke-TvmHyperV -TimeoutSec 120 -Code @'
foreach ($n in 'CrownTestVM', 'CrownTestVM2') {
    $v = Get-VM $n -ErrorAction SilentlyContinue
    if (-not $v) { "${n}: нет в Hyper-V"; continue }
    $cp = @(Get-VMSnapshot -VMName $n -ErrorAction SilentlyContinue | ForEach-Object Name) -join ', '
    "${n}: $($v.State), uptime $([int]$v.Uptime.TotalMinutes) мин, память $([int]($v.MemoryAssigned / 1MB)) МБ, точки: $cp"
}
'@
exit $code
