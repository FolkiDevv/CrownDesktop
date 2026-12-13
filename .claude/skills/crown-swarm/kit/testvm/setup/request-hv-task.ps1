# Запрашивает UAC один раз и регистрирует задачу CrownTestVM-HV (см. install-hv-task.ps1).
# Нужна, только пока в токене входа нет группы Hyper-V Administrators (см. reference/TEST-VM.md, «Hyper-V rights»).
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\..\lib\common.ps1"
$id = [Security.Principal.WindowsIdentity]::GetCurrent()
$log = Join-Path $env:TEMP ("crown-testvm-register-{0}.log" -f $PID)
$p = Start-Process powershell.exe -Verb RunAs -PassThru -Wait -ArgumentList @(
    '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "$PSScriptRoot\install-hv-task.ps1",
    '-UserSid', $id.User.Value, '-UserName', $id.Name, '-Queue', $TVM.Queue, '-Log', $log)
Get-Content -LiteralPath $log -ErrorAction SilentlyContinue
Remove-Item -LiteralPath $log -ErrorAction SilentlyContinue
