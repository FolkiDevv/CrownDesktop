# Резидентный диспетчер заданий Hyper-V. Запускается из задания воркера CrownTestVM-HV (тот же урезанный токен:
# Administrators — deny-only, есть Hyper-V Administrators) и сам по себе прав не добавляет. Зачем: путь через
# воркер — 6–9 с на каждый vm-* (планировщик + цепочка powershell), диспетчер берёт задание за доли секунды.
# Очередь: $Dir\jobs\<id>\ (body.ps1 + go) → out.log, rc. Задания выполняются параллельно.
# Один экземпляр (файл daemon.lock открыт монопольно); пульс — файл heartbeat; выход после $IdleMin минут простоя.
param([Parameter(Mandatory)][string]$Dir, [int]$IdleMin = 30)
$ErrorActionPreference = 'Continue'
$jobs = Join-Path $Dir 'jobs'
New-Item -ItemType Directory -Force $jobs | Out-Null
$log = Join-Path $Dir 'daemon.log'
function Write-DLog([string]$m) { try { Add-Content -LiteralPath $log -Value ("{0:s} [{1}] {2}" -f (Get-Date), $PID, $m) -Encoding UTF8 } catch { } }
try { $lockFs = [IO.File]::Open((Join-Path $Dir 'daemon.lock'), 'OpenOrCreate', 'ReadWrite', 'None') }
catch { exit 0 }   # уже работает другой экземпляр
$hb = Join-Path $Dir 'heartbeat'
$ps = "$env:windir\System32\WindowsPowerShell\v1.0\powershell.exe"
$running = @{}
$lastWork = Get-Date
$lastHb = [datetime]::MinValue
Write-DLog "start"
try {
    if ((Get-Item $log -ErrorAction SilentlyContinue).Length -gt 1MB) { Move-Item $log "$log.1" -Force }
    while ($true) {
        if (((Get-Date) - $lastHb).TotalSeconds -ge 1) { Set-Content -LiteralPath $hb -Value $PID -Encoding ASCII; $lastHb = Get-Date }
        foreach ($d in [IO.Directory]::GetDirectories($jobs)) {
            if ($running.ContainsKey($d)) { continue }
            if (-not [IO.File]::Exists("$d\go") -or [IO.File]::Exists("$d\taken")) { continue }
            # забрать атомарно: клиент, не дождавшись, забирает задание так же и уходит через воркер
            try { ([IO.File]::Open("$d\taken", 'CreateNew', 'Write', 'None')).Dispose() } catch { continue }
            try {
                $p = Start-Process "$env:windir\System32\cmd.exe" -WindowStyle Hidden -PassThru -ArgumentList @('/d', '/c',
                    "`"`"$ps`" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$d\body.ps1`" > `"$d\out.log`" 2>&1`"")
                $null = $p.Handle   # держим дескриптор, чтобы потом прочитать ExitCode
                $running[$d] = $p
            } catch {
                Add-Content -LiteralPath "$d\out.log" -Value "hv-daemon: $_" -Encoding UTF8
                Set-Content -LiteralPath "$d\rc" -Value 1 -Encoding ASCII
            }
            $lastWork = Get-Date
        }
        foreach ($d in @($running.Keys)) {
            $p = $running[$d]
            if ($p.HasExited) {
                Set-Content -LiteralPath "$d\rc" -Value $p.ExitCode -Encoding ASCII
                $running.Remove($d)
                $lastWork = Get-Date
            }
        }
        if ($running.Count -eq 0 -and ((Get-Date) - $lastWork).TotalMinutes -ge $IdleMin) { break }
        Start-Sleep -Milliseconds 150
    }
} finally {
    Write-DLog "stop"
    Remove-Item -LiteralPath $hb -ErrorAction SilentlyContinue
    $lockFs.Dispose()
}
