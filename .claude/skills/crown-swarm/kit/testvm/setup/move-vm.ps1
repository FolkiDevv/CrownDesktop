# Перенести файлы тестовой VM (диски, конфигурацию, контрольные точки) в другой каталог.
#   vm-lock setup -VM CrownTestVM
#   powershell -File setup\move-vm.ps1 -Name CrownTestVM [-Destination C:\crown-testvm\CrownTestVM]
# VM выключается (после vm-reset она всё равно стартует из точки clean), точки сохраняются.
param([Parameter(Mandatory)][string]$Name, [string]$Destination)
. "$PSScriptRoot\..\lib\common.ps1"
Select-TvmVm $Name
Assert-TvmLock
if (-not $Destination) { $Destination = Join-Path $TVM.VmDir $Name }
$code = Invoke-TvmHyperV -TimeoutSec 7200 -Arguments @{ Dst = $Destination } -Code @'
$n = $TVM.VmName
$before = (Get-VM $n).Path
if ((Get-VM $n).State -ne 'Off') { Stop-VM -Name $n -TurnOff -Force }
$t = Get-Date
Move-VMStorage -VMName $n -DestinationStoragePath $A.Dst
"перенос $before -> $($A.Dst): $([int]((Get-Date) - $t).TotalSeconds) с"
Get-VM $n | Format-List Name, State, Path, ConfigurationLocation, SnapshotFileLocation | Out-String
(Get-VMHardDiskDrive -VMName $n).Path
Get-VMSnapshot -VMName $n | ForEach-Object { "точка $($_.Name) ($($_.SnapshotType)): $((Get-VMHardDiskDrive -VMSnapshot $_).Path)" }
'@
if ($code) { throw "перенос не удался ($code)" }
