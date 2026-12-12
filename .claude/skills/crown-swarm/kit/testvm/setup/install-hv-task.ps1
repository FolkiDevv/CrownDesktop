# ОДНОРАЗОВО, с повышением (UAC), запускать через request-hv-task.ps1.
# 1) Кладёт воркер в C:\ProgramData\CrownTestVM (запись — только Administrators/SYSTEM, пользователю чтение).
# 2) Регистрирует задачу CrownTestVM-HV: от имени пользователя, LogonType S4U (пароль не хранится).
#    S4U-токен свежий, поэтому в нём есть Hyper-V Administrators, но он полный админский — поэтому
#    воркер исполняет задания только через drop-admin.exe (Administrators — deny-only, без привилегий).
# 3) Самопроверкой подбирает ключи drop-admin, при которых задание стартует в сеансе задачи и видит Hyper-V.
param([Parameter(Mandatory)][string]$UserSid, [Parameter(Mandatory)][string]$UserName, [Parameter(Mandatory)][string]$Queue, [string]$Log)
$ErrorActionPreference = 'Stop'
$src = Join-Path $PSScriptRoot 'hvtask'
$bin = 'C:\ProgramData\CrownTestVM'
$queue = $Queue
$out = New-Object System.Collections.Generic.List[string]
function Say([string]$m) { $out.Add($m); Write-Host $m }

try {
    $acl = @('/inheritance:r', '/grant:r', '*S-1-5-18:(OI)(CI)F', '*S-1-5-32-544:(OI)(CI)F', "*${UserSid}:(OI)(CI)RX")
    New-Item -ItemType Directory -Force $bin, "$bin\logs" | Out-Null
    & icacls $bin @acl | Out-Null
    & icacls $bin /setowner '*S-1-5-32-544' /T /C | Out-Null
    Copy-Item "$src\run-job.ps1" $bin -Force
    # Воркер получает путь очереди из machine.env: в репозитории вместо него заглушка __QUEUE__.
    $worker = (Get-Content -Raw -Encoding UTF8 "$src\hv-worker.ps1").Replace('__QUEUE__', $queue)
    [IO.File]::WriteAllText("$bin\hv-worker.ps1", $worker, (New-Object Text.UTF8Encoding $true))
    # drop-admin.exe собирается из исходника компилятором .NET Framework, который есть в каждой Windows.
    $csc = "$env:windir\Microsoft.NET\Framework64\v4.0.30319\csc.exe"
    & $csc /nologo /optimize /target:exe "/out:$bin\drop-admin.exe" (Join-Path $PSScriptRoot 'drop-admin.cs')
    if ($LASTEXITCODE) { throw "csc не собрал drop-admin.exe (код $LASTEXITCODE)" }
    & icacls "$bin\*" /reset /T /C | Out-Null
    & icacls $bin /setowner '*S-1-5-32-544' /T /C | Out-Null
    Remove-Item "$bin\strategy.txt" -ErrorAction SilentlyContinue

    $svc = New-Object -ComObject Schedule.Service
    $svc.Connect()
    $root = $svc.GetFolder('\')
    $def = $svc.NewTask(0)
    $def.RegistrationInfo.Description = "CrownDesktop test VM: выполняет задания Hyper-V из $queue"
    $def.Settings.MultipleInstances = 0          # TASK_INSTANCES_PARALLEL (сами задания сериализует мьютекс)
    $def.Settings.ExecutionTimeLimit = 'PT8H'
    $def.Settings.DisallowStartIfOnBatteries = $false
    $def.Settings.StopIfGoingOnBatteries = $false
    $def.Settings.AllowDemandStart = $true
    $def.Principal.UserId = $UserName
    $def.Principal.LogonType = 2                 # TASK_LOGON_S4U
    $def.Principal.RunLevel = 0                  # TASK_RUNLEVEL_LUA
    $act = $def.Actions.Create(0)
    $act.Path = "$env:windir\System32\WindowsPowerShell\v1.0\powershell.exe"
    $act.Arguments = "-NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File $bin\hv-worker.ps1"
    $sddl = "D:(A;;FA;;;BA)(A;;FA;;;SY)(A;;GRGX;;;$UserSid)"
    $null = $root.RegisterTaskDefinition('CrownTestVM-HV', $def, 6, $UserName, $null, 2, $sddl)
    Say "задача CrownTestVM-HV зарегистрирована для $UserName (S4U)"

    $selftest = @'
$g = whoami /groups /fo csv | ConvertFrom-Csv
$adm = $g | Where-Object SID -eq 'S-1-5-32-544'
$hv = $g | Where-Object SID -eq 'S-1-5-32-578'
if ($adm -and $adm.Attributes -notmatch 'deny only') { 'ADMIN-ENABLED'; exit 2 }
if (-not $hv -or $hv.Attributes -notmatch 'Enabled group') { 'NO-HYPERV-GROUP'; exit 3 }
$null = Get-VMSwitch -ErrorAction Stop
'SELFTEST-OK'
'@
    New-Item -ItemType Directory -Force $queue | Out-Null
    # старые задания (в т.ч. от прошлой неудачной установки) убираем, чтобы воркер их не крутил
    Get-ChildItem $queue -Directory -ErrorAction SilentlyContinue | Remove-Item -Recurse -Force -ErrorAction SilentlyContinue
    # Воркер сам перебирает стратегии drop-admin и запоминает первую, при которой задание стартовало.
    $name = 'selftest-{0:HHmmss}-{1}' -f (Get-Date), ([guid]::NewGuid().ToString('N').Substring(0, 6))
    $dir = Join-Path $queue $name
    New-Item -ItemType Directory $dir | Out-Null
    Set-Content "$dir\job.ps1" $selftest -Encoding UTF8
    New-Item -ItemType File "$dir\ready" | Out-Null
    $root.GetTask('CrownTestVM-HV').Run($null) | Out-Null
    $deadline = (Get-Date).AddSeconds(180)
    while ((Get-Date) -lt $deadline -and -not (Test-Path "$dir\done")) { Start-Sleep -Milliseconds 500 }
    Start-Sleep 3
    $o = Get-Content "$dir\output.log" -Raw -ErrorAction SilentlyContinue
    if (Test-Path "$bin\logs\worker.log") {
        Get-Content "$bin\logs\worker.log" | Where-Object { $_ -like "*$name*" } | ForEach-Object { Say "воркер: $_" }
    }
    Say "вывод самопроверки: $(if ($o) { $o.Trim() } else { '<нет>' })"
    Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
    if ($o -match 'SELFTEST-OK') { Say "OK: стратегия '$((Get-Content -Raw "$bin\strategy.txt" -ErrorAction SilentlyContinue))'".Trim() }
    else { Say 'ERROR: самопроверка не прошла' }
} catch {
    Say "ERROR: $_"
}
if ($Log) { Set-Content -LiteralPath $Log -Value $out -Encoding UTF8 }
