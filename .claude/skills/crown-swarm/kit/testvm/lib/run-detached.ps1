# Тело задания Hyper-V, отвязанное от воркера CrownTestVM-HV: воркер выполняет задания по одному,
# поэтому job.ps1 лишь запускает этот скрипт и сразу завершается — задания разных VM идут параллельно.
# Запускает body.ps1 из каталога задания, вывод — в out.log, код выхода — в rc (клиент ждёт rc).
param([Parameter(Mandatory)][string]$Dir)
$ps = "$env:windir\System32\WindowsPowerShell\v1.0\powershell.exe"
$code = 1
try {
    $p = Start-Process "$env:windir\System32\cmd.exe" -ArgumentList @('/d', '/c',
        "`"`"$ps`" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$Dir\body.ps1`" > `"$Dir\out.log`" 2>&1`"") `
        -WindowStyle Hidden -PassThru -Wait
    $code = $p.ExitCode
} catch {
    Add-Content -LiteralPath "$Dir\out.log" -Value "run-detached: $_" -Encoding UTF8
} finally {
    Set-Content -LiteralPath "$Dir\rc" -Value $code -Encoding ASCII
}
