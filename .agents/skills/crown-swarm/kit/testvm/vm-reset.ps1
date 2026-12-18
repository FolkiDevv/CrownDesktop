# Откатить VM к контрольной точке «clean» и запустить. Точка снята с работающей VM (Standard checkpoint
# с памятью), поэтому после отката VM сразу в рабочем столе пользователя — ждать загрузку не нужно.
#   vm-reset            # откат + старт + ожидание PowerShell Direct
#   vm-reset -Stop      # только выключить VM (без отката), например чтобы освободить память хоста
param([switch]$Stop, [string]$VM)
. "$PSScriptRoot\lib\common.ps1"
if ($VM) { Select-TvmVm $VM }
Assert-TvmLock
$code = Invoke-TvmHyperV -TimeoutSec 900 -Arguments @{ Stop = [bool]$Stop } -Code @'
$n = $TVM.VmName
if ($A.Stop) {
    if ((Get-VM $n).State -ne 'Off') { Stop-VM -Name $n -TurnOff -Force }
    "VM выключена"; return
}
$cp = Get-VMSnapshot -VMName $n -Name $TVM.Checkpoint -ErrorAction SilentlyContinue
if (-not $cp) { throw "нет контрольной точки '$($TVM.Checkpoint)'" }
Restore-VMSnapshot -VMSnapshot $cp -Confirm:$false
if ((Get-VM $n).State -ne 'Running') { Start-VM -Name $n }
Wait-TvmGuest -TimeoutSec 300
# синхронизировать часы после отката (иначе TLS может не работать)
Invoke-Command -VMName $n -Credential (Get-TvmCredential) -ArgumentList $TVM.Checkpoint -ScriptBlock {
    param($cp)
    w32tm /resync /force 2>&1 | Out-Null
    $e = Get-CimInstance Win32_Process -Filter "Name='explorer.exe'" | Where-Object SessionId -gt 0
    "VM откачена к '$cp', explorer: $(if ($e) { 'есть' } else { 'нет' }), время VM: $(Get-Date -Format s)"
}
'@
exit $code
