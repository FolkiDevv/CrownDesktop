# Выполнить PowerShell-команду в ИНТЕРАКТИВНОМ сеансе пользователя VM (рабочий стол автовхода):
# GUI-приложения, трей, UIA, системный прокси пользователя (HKCU). Права — админ VM (UAC в VM выключен).
# Через одноразовую задачу планировщика в VM (LogonType Interactive).
#   vm-run-interactive -Wait '(Start-Process C:\crown\Crown.exe -PassThru).Id'   # вернёт PID
#   vm-run-interactive 'notepad'                                                 # не ждать
# -Wait: дождаться окончания команды, напечатать её вывод и вернуть код выхода.
param(
    [Parameter(Mandatory, Position = 0, ValueFromRemainingArguments)][string[]]$Command,
    [switch]$Wait,
    [int]$TimeoutSec = 600,
    [string]$VM
)
. "$PSScriptRoot\lib\common.ps1"
if ($VM) { Select-TvmVm $VM }
Assert-TvmLock
$code = Invoke-TvmHyperV -TimeoutSec ($TimeoutSec + 120) -Arguments @{ Cmd = ($Command -join ' '); Wait = [bool]$Wait; Timeout = $TimeoutSec } -Code @'
$cred = Get-TvmCredential
$r = Invoke-Command -VMName $TVM.VmName -Credential $cred -ArgumentList $A.Cmd, $A.Wait, $A.Timeout, $cred.UserName -ScriptBlock {
    param($c, $wait, $timeout, $user)
    $ProgressPreference = 'SilentlyContinue'
    $dir = 'C:\testvm\it'
    New-Item -ItemType Directory -Force $dir | Out-Null
    $id = [guid]::NewGuid().ToString('N').Substring(0, 10)
    $log = "$dir\$id.log"; $exit = "$dir\$id.exit"
    # Команда — отдельным powershell -File: так `exit N` в ней задаёт код выхода, а не обрывает обёртку.
    # Вывод дочернего powershell — в UTF-8, иначе кириллица становится «?» (консоль VM en-US, OEM 437).
    $enc = "try { [Console]::OutputEncoding = [Text.Encoding]::UTF8 } catch {}`r`n"
    [IO.File]::WriteAllText("$dir\$id.cmd.ps1", $enc + $c, (New-Object Text.UTF8Encoding $true))
    $wrapper = @"
`$code = 1
try { [Console]::OutputEncoding = [Text.Encoding]::UTF8 } catch {}
try {
    & powershell.exe -NoProfile -ExecutionPolicy Bypass -File '$dir\$id.cmd.ps1' *>&1 | Out-String -Stream -Width 300 | Out-File -Encoding utf8 -LiteralPath '$log'
    `$code = `$LASTEXITCODE
} catch {
    (`$_ | Out-String) | Out-File -Append -Encoding utf8 -LiteralPath '$log'
}
Set-Content -LiteralPath '$exit' -Value `$code
"@
    [IO.File]::WriteAllText("$dir\$id.ps1", $wrapper, (New-Object Text.UTF8Encoding $true))
    $explorer = Get-CimInstance Win32_Process -Filter "Name='explorer.exe'" | Where-Object { $_.SessionId -gt 0 }
    if (-not $explorer) { return [pscustomobject]@{ Out = 'ERROR: в VM нет интерактивного сеанса (автовход не выполнен?)'; Code = 2 } }
    $act = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File $dir\$id.ps1"
    $pr = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Highest
    $set = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit (New-TimeSpan -Hours 12) -MultipleInstances Parallel
    $tn = "testvm-it-$id"
    Register-ScheduledTask -TaskName $tn -Action $act -Principal $pr -Settings $set -Force | Out-Null
    Start-ScheduledTask -TaskName $tn
    if (-not $wait) {
        Start-Sleep 2
        Unregister-ScheduledTask -TaskName $tn -Confirm:$false
        return [pscustomobject]@{ Out = "запущено в интерактивном сеансе (лог: $log)"; Code = 0 }
    }
    $deadline = (Get-Date).AddSeconds($timeout)
    while (-not (Test-Path $exit) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 300 }
    Unregister-ScheduledTask -TaskName $tn -Confirm:$false
    $out = if (Test-Path $log) { [string]([IO.File]::ReadAllText($log, [Text.Encoding]::UTF8)) } else { '' }
    if (-not (Test-Path $exit)) { return [pscustomobject]@{ Out = "$out`nERROR: не завершилось за $timeout с"; Code = 124 } }
    [pscustomobject]@{ Out = $out; Code = [int](Get-Content -Raw $exit).Trim() }
}
if ($r.Out) { ([string]$r.Out).TrimEnd() }
exit $r.Code
'@
exit $code
