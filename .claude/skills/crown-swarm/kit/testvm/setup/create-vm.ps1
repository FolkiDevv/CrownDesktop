# Создаёт VM CrownTestVM с нуля и ставит Windows полностью автоматически (autounattend).
# Запуск: powershell.exe -File create-vm.ps1 [-WinIso <путь>] ; занимает ~20–40 минут.
# Требует блокировку VM (или CROWN_VM_NOLOCK=1). Существующую VM не трогает — удали её сам, если нужно.
param(
    [string]$WinIso,   # по умолчанию <CROWN_TESTVM_SECRETS>\iso\Win11_26H2_Enterprise_Eval_en-us.iso
    [int]$InstallTimeoutMin = 75
)
. "$PSScriptRoot\..\lib\common.ps1"
Assert-TvmLock
if (-not $WinIso) { $WinIso = Join-Path $TVM.Secrets 'iso\Win11_26H2_Enterprise_Eval_en-us.iso' }

$vmRoot = $TVM.VmDir
$vmDir = Join-Path $vmRoot $TVM.VmName
$secrets = Split-Path $TVM.CredFile
if (-not (Test-Path $WinIso)) { throw "Нет ISO: $WinIso" }

# 1. Учётные данные VM: только для пользователя (наследование ACL снято).
New-Item -ItemType Directory -Force $secrets | Out-Null
& icacls $secrets /inheritance:r /grant:r "*$([Security.Principal.WindowsIdentity]::GetCurrent().User.Value):(OI)(CI)F" | Out-Null
if (-not (Test-Path $TVM.CredFile)) {
    $chars = 'abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789'.ToCharArray()
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    $bytes = New-Object byte[] 20; $rng.GetBytes($bytes)
    $pw = 'Tv-' + (-join ($bytes | ForEach-Object { $chars[$_ % $chars.Length] }))
    @{ User = 'crown'; Password = $pw } | ConvertTo-Json | Set-Content -Encoding ASCII $TVM.CredFile
}
$cred = Get-Content -Raw $TVM.CredFile | ConvertFrom-Json

# 2. ISO с autounattend.xml (IMAPI2, без ADK). Пароль попадает только в этот ISO, ISO удаляется после установки.
New-Item -ItemType Directory -Force $vmDir | Out-Null
$src = Join-Path $secrets 'unattend-src'
Remove-Item -Recurse -Force $src -ErrorAction SilentlyContinue
New-Item -ItemType Directory $src | Out-Null
$xml = Get-Content -Raw -Encoding UTF8 "$PSScriptRoot\autounattend.template.xml"
$xml = $xml.Replace('__USER__', $cred.User).Replace('__PASSWORD__', $cred.Password).Replace('__TIMEZONE__', (Get-TimeZone).Id)
[IO.File]::WriteAllText((Join-Path $src 'autounattend.xml'), $xml, (New-Object Text.UTF8Encoding $false))
$unattendIso = Join-Path $vmDir 'unattend.iso'
if (-not ('TvmIsoWriter' -as [type])) {
    Add-Type -TypeDefinition @'
using System; using System.IO; using System.Runtime.InteropServices.ComTypes;
public static class TvmIsoWriter {
    public static void Write(string path, object comStream, int blockSize, int blocks) {
        var s = (IStream)comStream; var buf = new byte[blockSize];
        using (var fs = File.Create(path)) {
            for (int i = 0; i < blocks; i++) { s.Read(buf, blockSize, IntPtr.Zero); fs.Write(buf, 0, blockSize); }
        }
    }
}
'@
}
$fsi = New-Object -ComObject IMAPI2FS.MsftFileSystemImage
$fsi.FileSystemsToCreate = 3   # ISO9660 + Joliet
$fsi.VolumeName = 'UNATTEND'
$fsi.Root.AddTree($src, $false)
$img = $fsi.CreateResultImage()
[TvmIsoWriter]::Write($unattendIso, $img.ImageStream, $img.BlockSize, $img.TotalBlocks)
Remove-Item -Recurse -Force $src
"unattend ISO: $unattendIso"

# 3. VM (через права Hyper-V).
$code = Invoke-TvmHyperV -TimeoutSec 600 -Arguments @{ VmName = $TVM.VmName; VmRoot = $vmRoot; WinIso = $WinIso; UnattendIso = $unattendIso } -Code @'
$n = $A.VmName
if (Get-VM -Name $n -ErrorAction SilentlyContinue) { throw "VM $n уже существует" }
$vhd = Join-Path $A.VmRoot "$n\disk.vhdx"
New-VM -Name $n -Generation 2 -Path $A.VmRoot -MemoryStartupBytes 4GB -NewVHDPath $vhd -NewVHDSizeBytes 80GB -SwitchName 'Default Switch' | Out-Null
Set-VM -Name $n -ProcessorCount 4 -DynamicMemory -MemoryMinimumBytes 2GB -MemoryStartupBytes 4GB -MemoryMaximumBytes 6GB `
    -CheckpointType Standard -AutomaticCheckpointsEnabled $false -AutomaticStartAction Nothing -AutomaticStopAction ShutDown
Set-VMFirmware -VMName $n -EnableSecureBoot On -SecureBootTemplate MicrosoftWindows
try { Set-VMKeyProtector -VMName $n -NewLocalKeyProtector -ErrorAction Stop; Enable-VMTPM -VMName $n -ErrorAction Stop; 'vTPM: включён' }
catch { "vTPM: недоступен ($($_.Exception.Message.Trim())), проверки TPM обходятся через LabConfig в autounattend" }
Set-VMVideo -VMName $n -HorizontalResolution 1280 -VerticalResolution 800 -ResolutionType Single
Enable-VMIntegrationService -VMName $n -Name 'Guest Service Interface'
$dvd = Add-VMDvdDrive -VMName $n -Path $A.WinIso -Passthru
Add-VMDvdDrive -VMName $n -Path $A.UnattendIso
Set-VMFirmware -VMName $n -FirstBootDevice $dvd
Start-VM -Name $n
# «Press any key to boot from CD or DVD»: жмём Enter через виртуальную клавиатуру первые ~12 с.
# Не дольше: на быстром диске WinPE грузится за ~20 с, и лишний Enter нажимает Cancel в окне установки
# («Are you sure you want to quit?» — установка стоит, пока окно не закрыть: клавиша N через Msvm_Keyboard).
$cs = Get-CimInstance -Namespace root\virtualization\v2 -ClassName Msvm_ComputerSystem -Filter "ElementName='$n'"
for ($i = 0; $i -lt 12; $i++) {
    $kb = Get-CimInstance -Namespace root\virtualization\v2 -ClassName Msvm_Keyboard -Filter "SystemName='$($cs.Name)'"
    if ($kb) { $null = Invoke-CimMethod -InputObject $kb -MethodName TypeKey -Arguments @{ keyCode = 13 } -ErrorAction SilentlyContinue }
    Start-Sleep 1
}
Get-VM -Name $n | Format-Table Name, State, CPUUsage, MemoryAssigned | Out-String
'@
if ($code -ne 0) { throw "создание VM не удалось (код $code)" }

# 4. Ждём установку: PowerShell Direct отвечает и FirstLogonCommands отработали.
"жду установку Windows (до $InstallTimeoutMin мин)..."
$deadline = (Get-Date).AddMinutes($InstallTimeoutMin)
$ready = $false
while ((Get-Date) -lt $deadline) {
    Start-Sleep 60
    $probe = Invoke-TvmHyperV -TimeoutSec 300 -Code @'
$vm = Get-VM $TVM.VmName
try {
    $r = Invoke-Command -VMName $TVM.VmName -Credential (Get-TvmCredential) -ErrorAction Stop -ScriptBlock { Test-Path C:\testvm\firstlogon.done }
    if ($r) { "$(Get-Date -f T) готово"; exit 0 }
    "$(Get-Date -f T) PowerShell Direct отвечает, первый вход ещё идёт"
} catch { "$(Get-Date -f T) установка: $($vm.State), uptime $($vm.Uptime)" }
exit 1
'@
    if ($probe -eq 0) { $ready = $true; break }
}
if (-not $ready) { throw "Windows не установилась за $InstallTimeoutMin мин — посмотри скриншот: vm-screenshot" }

# 5. Убираем установочные ISO.
$null = Invoke-TvmHyperV -Arguments @{ UnattendIso = $unattendIso } -Code @'
Get-VMDvdDrive -VMName $TVM.VmName | Remove-VMDvdDrive
'@
Remove-Item -Force $unattendIso
'OK: Windows установлена, VM готова к provision-vm.ps1'
