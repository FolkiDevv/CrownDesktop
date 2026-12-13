# Вторая (третья…) тестовая VM — клон контрольной точки clean другой VM, без переустановки Windows.
#   vm-lock setup -VM CrownTestVM2
#   powershell -File setup\clone-vm.ps1 -Name CrownTestVM2 -ComputerName CROWNTEST2   [-Source CrownTestVM]
#   vm-unlock -VM CrownTestVM2; затем допиши имя в vms.txt, чтобы vm-lock начал её выдавать.
# Источник не трогается (Export-VMSnapshot читает точку clean, VM-источник может работать у другого агента).
# Клон: новый ID, свой статический MAC, имя компьютера, автовход под новым именем, своя точка clean.
param(
    [Parameter(Mandatory)][string]$Name,
    [Parameter(Mandatory)][string]$ComputerName,
    [string]$Source = 'CrownTestVM'
)
. "$PSScriptRoot\..\lib\common.ps1"
Select-TvmVm $Name
Assert-TvmLock
New-Item -ItemType Directory -Force $TVM.VmDir | Out-Null
$mac = '00155D' + (-join (1..3 | ForEach-Object { '{0:X2}' -f (Get-Random -Maximum 256) }))
$code = Invoke-TvmHyperV -TimeoutSec 7200 -Arguments @{ Source = $Source; Root = $TVM.VmDir; Cn = $ComputerName; Mac = $mac } -Code @'
$n = $TVM.VmName
$dst = Join-Path $A.Root $n
$exp = Join-Path $A.Root "export-$n"
if (Get-VM -Name $n -ErrorAction SilentlyContinue) { throw "VM $n уже есть" }
if (Test-Path $exp) { Remove-Item $exp -Recurse -Force }
$t = Get-Date
Export-VMSnapshot -VMName $A.Source -Name $TVM.Checkpoint -Path $exp
"экспорт точки $($A.Source)/$($TVM.Checkpoint): $([int]((Get-Date) - $t).TotalSeconds) с"
$vmcx = Get-ChildItem $exp -Recurse -Filter *.vmcx | Select-Object -First 1
$t = Get-Date
$vm = Import-VM -Path $vmcx.FullName -Copy -GenerateNewId -VirtualMachinePath $dst -VhdDestinationPath $dst -SnapshotFilePath $dst -SmartPagingFilePath $dst
Rename-VM -VM $vm -NewName $n
Remove-Item $exp -Recurse -Force
"импорт в $($dst): $([int]((Get-Date) - $t).TotalSeconds) с"
# состояние памяти клона — копия источника (тот же MAC и имя в работающей Windows): холодный старт
if ((Get-VM $n).State -eq 'Saved') { Remove-VMSavedState -VMName $n }
Set-VMNetworkAdapter -VMName $n -StaticMacAddress $A.Mac
Get-VMNetworkAdapter -VMName $n | Connect-VMNetworkAdapter -SwitchName 'Default Switch'
Set-VMMemory -VMName $n -DynamicMemoryEnabled $true -MinimumBytes 2GB -StartupBytes 4GB -MaximumBytes 6GB
Start-VM $n
Wait-TvmGuest -TimeoutSec 900
$cred = Get-TvmCredential
Invoke-Command -VMName $n -Credential $cred -ArgumentList $A.Cn -ScriptBlock {
    param($cn)
    Set-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon' DefaultDomainName $cn
    Rename-Computer -NewName $cn -Force -WarningAction SilentlyContinue
}
# Первая загрузка клона — холодный старт с диска, снятого на работающей VM; перезагрузка после неё иногда
# застревает в «Automatic Repair» (heartbeat не приходит). Тогда жёсткий сброс: со второго раза грузится.
try { Restart-VM -Name $n -Force -Wait -For Heartbeat -Timeout 300 -ErrorAction Stop }
catch {
    "мягкая перезагрузка не дождалась heartbeat ($($_.Exception.Message.Trim())), жёсткий сброс"
    Stop-VM -Name $n -TurnOff -Force
    Start-VM -Name $n
}
Wait-TvmGuest -TimeoutSec 900
$deadline = (Get-Date).AddMinutes(10)
do {
    Start-Sleep 5
    $ok = Invoke-Command -VMName $n -Credential $cred -ScriptBlock { [bool](Get-CimInstance Win32_Process -Filter "Name='explorer.exe'" | Where-Object SessionId -gt 0) }
} until ($ok -or (Get-Date) -gt $deadline)
if (-not $ok) { throw 'после перезагрузки нет рабочего стола (автовход?)' }
Start-Sleep 30   # дать рабочему столу догрузиться
Invoke-Command -VMName $n -Credential $cred -ScriptBlock { w32tm /resync /force 2>&1 | Out-Null; "в VM: $env:COMPUTERNAME, $(Get-Date -Format s)" }
Checkpoint-VM -Name $n -SnapshotName $TVM.Checkpoint
Get-VM $n | Format-List Name, State, Path, @{n = 'Mac'; e = { (Get-VMNetworkAdapter -VMName $_.Name).MacAddress } } | Out-String
Get-VMSnapshot -VMName $n | Format-Table Name, CreationTime, SnapshotType | Out-String
'@
if ($code) { throw "клон не создан ($code)" }
"OK: $Name готова"
