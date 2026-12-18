# Действие задачи планировщика CrownTestVM-HV. Лежит в C:\ProgramData\CrownTestVM (только чтение для
# пользователя). Токен задачи (S4U) — полный админский, поэтому сам воркер в пользовательский каталог
# ничего не пишет и задания запускает через drop-admin.exe: Administrators — deny-only, привилегий нет,
# группа Hyper-V Administrators остаётся. Задания обрабатываются по одному под глобальным мьютексом.
# Способ запуска (ключи drop-admin) — в strategy.txt, его подбирает install-hv-task.ps1 самопроверкой.
$env:PSModulePath = "$env:windir\System32\WindowsPowerShell\v1.0\Modules"
$ErrorActionPreference = 'Continue'
$bin = 'C:\ProgramData\CrownTestVM'
$logs = "$bin\logs"
$queue = '__QUEUE__'   # install-hv-task.ps1 вписывает очередь из machine.env
$ps = "$env:windir\System32\WindowsPowerShell\v1.0\powershell.exe"

function Write-WorkerLog([string]$m) {
    try {
        $f = "$logs\worker.log"
        if ((Test-Path $f) -and (Get-Item $f).Length -gt 1MB) { Move-Item $f "$f.1" -Force }
        Add-Content -LiteralPath $f -Value ("{0:s} [{1}] {2}" -f (Get-Date), $PID, $m) -Encoding UTF8
    } catch { }
}

$mutex = New-Object System.Threading.Mutex($false, 'Global\CrownTestVM-HV')
try {
    try { $null = $mutex.WaitOne() } catch [System.Threading.AbandonedMutexException] { }
    $tried = @{}
    $idle = (Get-Date).AddSeconds(20)
    while ((Get-Date) -lt $idle) {
        $ran = $false
        foreach ($d in (Get-ChildItem -LiteralPath $queue -Directory -ErrorAction SilentlyContinue | Sort-Object Name)) {
            if ($d.Name -notmatch '^[0-9A-Za-z-]{1,80}$') { continue }
            if (($d.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) { continue }
            if ($tried.ContainsKey($d.Name)) { continue }
            $dir = Join-Path $queue $d.Name
            if (-not (Test-Path -LiteralPath "$dir\ready") -or (Test-Path -LiteralPath "$dir\done")) { continue }
            $tried[$d.Name] = $true
            $ran = $true
            # Сначала запомненная стратегия, потом остальные: задание считается запущенным,
            # если run-job.ps1 успел записать done (он делает это всегда, когда стартовал).
            $all = @('--il high', '--il medium', '--il high --grant', '--il medium --grant', '--il high --grant --desktop')
            $saved = $null
            if (Test-Path "$bin\strategy.txt") { $saved = (Get-Content -Raw "$bin\strategy.txt").Trim() }
            $order = @($all | Where-Object { $_ -eq $saved }) + @($all | Where-Object { $_ -ne $saved })
            foreach ($strategy in $order) {
                $err = "$logs\drop-admin.err"
                $p = Start-Process "$bin\drop-admin.exe" -WindowStyle Hidden -Wait -PassThru -RedirectStandardError $err -ArgumentList (
                    "$strategy -- `"$ps`" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$bin\run-job.ps1`" -Dir `"$dir`"")
                $e = (Get-Content -Raw $err -ErrorAction SilentlyContinue)
                $started = Test-Path -LiteralPath "$dir\done"
                Write-WorkerLog ("job {0} strategy '{1}' exit 0x{2:X8} started={3} {4}" -f $d.Name, $strategy, $p.ExitCode, $started, $e)
                if ($started) {
                    if ($strategy -ne $saved) { Set-Content "$bin\strategy.txt" $strategy -Encoding ASCII }
                    break
                }
            }
        }
        if ($ran) { $idle = (Get-Date).AddSeconds(20) } else { Start-Sleep -Milliseconds 500 }
    }
} finally {
    try { $mutex.ReleaseMutex() } catch { }
    $mutex.Dispose()
}
