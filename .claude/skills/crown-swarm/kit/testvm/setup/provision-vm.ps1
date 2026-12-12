# Ставит в свежую VM инструменты для проверок и снимает контрольную точку «clean».
# Запуск после create-vm.ps1, под блокировкой VM. Повторный запуск безопасен (пересоздаёт «clean»).
#   Python 3.13 (для всех пользователей, в PATH) + pywinauto + Pillow — UIA и скриншоты изнутри;
#   sing-box (официальный релиз, sha256 сверен) в C:\testvm\tools — локальный тестовый сервер;
#   исключение Defender только для C:\testvm (инструменты), сам Crown не исключается;
#   Windows Update выключен, экран не гаснет, подсказки OOBE/«завершите настройку» отключены.
param([switch]$NoCheckpoint, [switch]$SkipCopy)
. "$PSScriptRoot\..\lib\common.ps1"
Assert-TvmLock
$dl = Join-Path $TVM.Secrets 'dl'
# Загрузки проверены при скачивании: подписи Authenticode (Python Software Foundation, Microsoft) и sha256 sing-box
# из релиза GitHub (2d92eebb...84f6). Повторно не проверяем: Get-AuthenticodeSignature ходит в сеть за CRL и может висеть.
if (-not $SkipCopy) {
    & "$PSScriptRoot\..\vm-copy.ps1" $dl 'C:\testvm\dl'
    if ($LASTEXITCODE) { throw 'копирование не удалось' }
}

& "$PSScriptRoot\..\vm-run.ps1" -TimeoutSec 1800 @'
$ErrorActionPreference = 'Continue'   # native-команды пишут предупреждения в stderr; проверяем коды
Add-MpPreference -ExclusionPath 'C:\testvm'
# Windows Update и лишнее
Stop-Service wuauserv -Force -ErrorAction SilentlyContinue
Set-Service wuauserv -StartupType Disabled
Set-Service UsoSvc -StartupType Disabled -ErrorAction SilentlyContinue
powercfg /change monitor-timeout-ac 0; powercfg /change standby-timeout-ac 0
# Python
if (-not (Test-Path 'C:\Program Files\Python313\python.exe')) {
    $p = Start-Process C:\testvm\dl\python-3.13.17-amd64.exe -ArgumentList '/quiet InstallAllUsers=1 PrependPath=1 Include_test=0 Include_launcher=1' -Wait -PassThru
    "python installer exit: $($p.ExitCode)"
}
# VC++ runtime: без него pywin32 (win32ui, нужен pywinauto) не загружается
$vc = Start-Process C:\testvm\dl\vc_redist.x64.exe -ArgumentList '/install /quiet /norestart' -Wait -PassThru
"vc_redist exit: $($vc.ExitCode)"
$py = 'C:\Program Files\Python313\python.exe'
& $py -m pip install --disable-pip-version-check -q --no-warn-script-location pywinauto pillow 2>&1 | ForEach-Object { "$_" }
if ($LASTEXITCODE) { throw "pip install: $LASTEXITCODE" }
& $py -c "import pywinauto, PIL; print('pywinauto', pywinauto.__version__, 'Pillow', PIL.__version__)"
if ($LASTEXITCODE) { throw 'import pywinauto/PIL failed' }
# sing-box
$t = 'C:\testvm\tools'
New-Item -ItemType Directory -Force $t | Out-Null
Expand-Archive -Force C:\testvm\dl\sing-box-1.14.8-windows-amd64.zip $t
$exe = Get-ChildItem $t -Recurse -Filter sing-box.exe | Select-Object -First 1
Copy-Item $exe.FullName "$t\sing-box.exe" -Force
& "$t\sing-box.exe" version | Select-Object -First 1
'@
if ($LASTEXITCODE) { throw "установка инструментов не удалась ($LASTEXITCODE)" }

# Настройки пользователя автовхода (HKCU) — из его интерактивного сеанса.
& "$PSScriptRoot\..\vm-run-interactive.ps1" -Wait @'
$cdm = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\ContentDeliveryManager'
New-Item -Force $cdm | Out-Null
foreach ($v in 'SubscribedContent-310093Enabled', 'SubscribedContent-338389Enabled', 'SubscribedContent-338388Enabled', 'SystemPaneSuggestionsEnabled', 'SoftLandingEnabled') {
    Set-ItemProperty $cdm $v 0 -Type DWord
}
New-Item -Force 'HKCU:\Software\Microsoft\Windows\CurrentVersion\UserProfileEngagement' | Out-Null
Set-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\UserProfileEngagement' ScoobeSystemSettingEnabled 0 -Type DWord
Set-ItemProperty 'HKCU:\Control Panel\Desktop' ScreenSaveActive 0
"HKCU настроен для $env:USERNAME"
'@
if ($LASTEXITCODE) { throw "настройка HKCU не удалась ($LASTEXITCODE)" }

# Перезагрузка, чтобы всё применилось, и ожидание рабочего стола.
$code = Invoke-TvmHyperV -TimeoutSec 900 -Code @'
Restart-VM -Name $TVM.VmName -Force -Wait -For Heartbeat
Wait-TvmGuest -TimeoutSec 600
$cred = Get-TvmCredential
$deadline = (Get-Date).AddMinutes(5)
do {
    Start-Sleep 5
    $ok = Invoke-Command -VMName $TVM.VmName -Credential $cred -ScriptBlock { [bool](Get-CimInstance Win32_Process -Filter "Name='explorer.exe'" | Where-Object SessionId -gt 0) }
} until ($ok -or (Get-Date) -gt $deadline)
if (-not $ok) { throw 'после перезагрузки нет рабочего стола (автовход?)' }
Start-Sleep 30   # дать рабочему столу догрузиться
'рабочий стол после перезагрузки готов'
'@
if ($code) { throw "перезагрузка не удалась ($code)" }

if (-not $NoCheckpoint) {
    $code = Invoke-TvmHyperV -TimeoutSec 900 -Code @'
Get-VMSnapshot -VMName $TVM.VmName -Name $TVM.Checkpoint -ErrorAction SilentlyContinue | Remove-VMSnapshot
Checkpoint-VM -Name $TVM.VmName -SnapshotName $TVM.Checkpoint
Get-VMSnapshot -VMName $TVM.VmName | Format-Table Name, CreationTime, SnapshotType | Out-String
'@
    if ($code) { throw "контрольная точка не создана ($code)" }
}
'OK: provision завершён'
