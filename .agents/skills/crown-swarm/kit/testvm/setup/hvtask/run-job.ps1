# Выполняется уже с урезанным токеном (см. drop-admin.cs): запускает job.ps1 из каталога задания,
# пишет вывод в output.log и код выхода в done.
param([Parameter(Mandatory)][string]$Dir)
$ps = "$env:windir\System32\WindowsPowerShell\v1.0\powershell.exe"
$code = 1
try {
    $p = Start-Process "$env:windir\System32\cmd.exe" -ArgumentList @('/d', '/c',
        "`"`"$ps`" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$Dir\job.ps1`" > `"$Dir\output.log`" 2>&1`"") `
        -WindowStyle Hidden -PassThru -Wait
    $code = $p.ExitCode
} catch {
    Add-Content -LiteralPath "$Dir\output.log" -Value "run-job: $_" -Encoding UTF8
} finally {
    Set-Content -LiteralPath "$Dir\done" -Value $code -Encoding ASCII
}
