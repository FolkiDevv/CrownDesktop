# Общие настройки и функции тестовых VM. Подключается dot-source из vm-*.ps1.
# Windows PowerShell 5.1 и PowerShell 7 — оба подходят для клиента; задания Hyper-V выполняются в powershell.exe 5.1.

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2
try { [Console]::OutputEncoding = New-Object Text.UTF8Encoding $false } catch { }

# Пути этой машины — в machine.env (см. kit/machine.env.example): скрипты лежат в репозитории, а состояние
# (блокировки, очередь, vms.txt, READY), файлы VM и секреты — на машине.
function Get-CrownMachineEnv {
    $f = if ($env:CROWN_MACHINE_ENV) { $env:CROWN_MACHINE_ENV } else { Join-Path $env:USERPROFILE '.crown-swarm\machine.env' }
    if (-not (Test-Path -LiteralPath $f)) { throw "нет ${f}: скопируй kit/machine.env.example туда и поправь пути" }
    $m = @{ '__File' = $f }
    foreach ($line in Get-Content -LiteralPath $f) {
        if ($line -match '^\s*([A-Z_][A-Z0-9_]*)=(.*)$') {
            $k = $Matches[1]
            $v = [Environment]::GetEnvironmentVariable($k)
            $m[$k] = if ($v) { $v } else { $Matches[2].Trim() }
        }
    }
    foreach ($k in 'CROWN_TESTVM_STATE', 'CROWN_TESTVM_DIR', 'CROWN_TESTVM_SECRETS') {
        if (-not $m[$k]) { throw "в $f нет $k" }
        $m[$k] = $m[$k] -replace '/', '\'
    }
    $m
}
$script:CrownMachine = Get-CrownMachineEnv
$tvmState = $CrownMachine.CROWN_TESTVM_STATE
$tvmDir = $CrownMachine.CROWN_TESTVM_DIR

$script:TVM = [ordered]@{
    Code       = Split-Path $PSScriptRoot -Parent   # kit/testvm в репозитории
    Root       = $tvmState                         # состояние: блокировки, очередь воркера, vms.txt, READY
    VmName     = 'CrownTestVM'        # выбранная VM (см. Select-TvmVm ниже)
    Lock       = Join-Path $tvmState 'lock'
    VmDir      = $tvmDir              # файлы VM (NVMe)
    Secrets    = $CrownMachine.CROWN_TESTVM_SECRETS   # ISO, дистрибутивы, secrets\vm-credentials.json
    CredFile   = Join-Path $CrownMachine.CROWN_TESTVM_SECRETS 'secrets\vm-credentials.json'
    Queue      = Join-Path $tvmState 'queue'      # очередь задачи CrownTestVM-HV (путь вписан в установленный воркер)
    Hvd        = Join-Path $tvmDir 'hvd'          # очередь резидентного диспетчера (lib/hv-daemon.ps1)
    TaskName   = 'CrownTestVM-HV'
    Checkpoint = 'clean'
    GuestWork  = 'C:\testvm'          # рабочий каталог внутри VM
}
# Все тестовые VM и их блокировки (каталог lock у первой — как было до появления второй VM).
$script:TvmVms = @(
    [pscustomobject]@{ Name = 'CrownTestVM';  Lock = (Join-Path $tvmState 'lock') }
    [pscustomobject]@{ Name = 'CrownTestVM2'; Lock = (Join-Path $tvmState 'lock2') }
)
# Какие из них выдаёт vm-lock: vms.txt (по имени в строке); без файла — только CrownTestVM.
function Get-TvmEnabledVms {
    $f = Join-Path $TVM.Root 'vms.txt'
    $names = if (Test-Path -LiteralPath $f) { @(Get-Content -LiteralPath $f | ForEach-Object { $_.Trim() } | Where-Object { $_ -and $_ -notmatch '^#' }) } else { @('CrownTestVM') }
    @($TvmVms | Where-Object { $names -contains $_.Name })
}

function Get-TvmSessionKey {
    # Чем агент помечает свою блокировку, чтобы следующие vm-* (отдельные процессы) нашли его VM.
    foreach ($v in @($env:CROWN_VM_SESSION, $env:T3CODE_THREAD_ID, $env:CLAUDE_CODE_SESSION_ID)) {
        if ($v) { return ($v -replace '\s', '_') }
    }
    return $null
}

function Get-TvmLockInfo([string]$LockDir) {
    # $null — свободна; иначе {Owner, Session, Text}
    if (-not (Test-Path -LiteralPath $LockDir)) { return $null }
    $t = (Get-Content -Raw -LiteralPath (Join-Path $LockDir 'owner') -ErrorAction SilentlyContinue)
    if (-not $t) { $t = '' }
    $t = $t.Trim()
    $s = if ($t -match '(?:^|\s)session=(\S+)') { $Matches[1] } else { $null }
    [pscustomobject]@{ Owner = $t; Session = $s; Text = $t }
}

function Select-TvmVm([string]$Name) {
    # Явный выбор VM: параметр -VM или переменная CROWN_VM (наследуется вложенными vm-*).
    $vm = $TvmVms | Where-Object Name -eq $Name
    if (-not $vm) { throw "нет такой тестовой VM: $Name (есть: $(($TvmVms.Name) -join ', '))" }
    $TVM.VmName = $vm.Name
    $TVM.Lock = $vm.Lock
    $env:CROWN_VM = $vm.Name
}

function Resolve-TvmVm {
    # CROWN_VM → VM, чью блокировку держит этот агент (по ключу сеанса) → CrownTestVM.
    if ($env:CROWN_VM) { Select-TvmVm $env:CROWN_VM; return }
    $key = Get-TvmSessionKey
    if ($key) {
        foreach ($vm in $TvmVms) {
            $li = Get-TvmLockInfo $vm.Lock
            if ($li -and $li.Session -eq $key) { $TVM.VmName = $vm.Name; $TVM.Lock = $vm.Lock; return }
        }
    }
}
Resolve-TvmVm

function Test-TvmHyperVToken {
    # $true, если токен текущего процесса уже даёт доступ к Hyper-V:
    # включённая группа Hyper-V Administrators (S-1-5-32-578) или повышенный администратор.
    $id = [Security.Principal.WindowsIdentity]::GetCurrent()
    if ($id.Groups | Where-Object { $_.Value -eq 'S-1-5-32-578' }) { return $true }
    return ([Security.Principal.WindowsPrincipal]$id).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

function Assert-TvmLock {
    if ($env:CROWN_VM_NOLOCK -eq '1') { return }
    $li = Get-TvmLockInfo $TVM.Lock
    if (-not $li) {
        throw "VM $($TVM.VmName) не занята: сначала возьми блокировку (vm-lock <задача>), в конце отпусти (vm-unlock). См. reference/TEST-VM.md навыка crown-swarm"
    }
    $key = Get-TvmSessionKey
    if ($li.Session -and $key -and $li.Session -ne $key -and -not $env:CROWN_VM) {
        throw "VM $($TVM.VmName) занята другим агентом ($($li.Owner)). Твоя блокировка не найдена: возьми её (vm-lock <задача>) или укажи VM явно: CROWN_VM=<имя> vm-..."
    }
}

function Clear-TvmQueue {
    # Завершённые задания старше 10 минут и брошенные старше суток. Задание завершено, когда есть rc
    # (тело отработало) или — у старых заданий без body.ps1 — done.
    Get-ChildItem -LiteralPath $TVM.Queue, (Join-Path $TVM.Hvd 'jobs') -Directory -ErrorAction SilentlyContinue | Where-Object {
        $p = $_.FullName
        $finished = (Test-Path -LiteralPath (Join-Path $p 'rc')) -or
            ((Test-Path -LiteralPath (Join-Path $p 'done')) -and -not (Test-Path -LiteralPath (Join-Path $p 'body.ps1')))
        ($finished -and $_.LastWriteTime -lt (Get-Date).AddMinutes(-10)) -or $_.LastWriteTime -lt (Get-Date).AddDays(-1)
    } | Remove-Item -Recurse -Force -ErrorAction SilentlyContinue
    Get-ChildItem -LiteralPath $TVM.Queue -File -ErrorAction SilentlyContinue | Where-Object LastWriteTime -lt (Get-Date).AddDays(-1) |
        Remove-Item -Force -ErrorAction SilentlyContinue
}

function Test-TvmDaemon {
    # Диспетчер (lib/hv-daemon.ps1) жив: пульс обновлялся в последние 5 с.
    $hb = Join-Path $TVM.Hvd 'heartbeat'
    try { return ([DateTime]::UtcNow - [IO.File]::GetLastWriteTimeUtc($hb)).TotalSeconds -lt 5 -and [IO.File]::Exists($hb) } catch { return $false }
}

function Wait-TvmJob {
    # Печатает out.log задания по мере появления строк и возвращает код из rc.
    # $Abort — scriptblock, вызывается в цикле; вернул текст — задание считается сорвавшимся.
    param([string]$Dir, [string]$Id, [int]$TimeoutSec, [scriptblock]$Abort)
    $out = Join-Path $Dir 'out.log'
    $rcFile = Join-Path $Dir 'rc'
    $deadline = (Get-Date).AddSeconds($TimeoutSec)
    $pos = 0L
    $nextCheck = (Get-Date).AddSeconds(2)
    while ($true) {
        $finished = Test-Path -LiteralPath $rcFile
        if (Test-Path -LiteralPath $out) {
            try {
                $fs = [IO.File]::Open($out, 'Open', 'Read', 'ReadWrite')
                try {
                    if ($fs.Length -gt $pos) {
                        $fs.Position = $pos
                        $buf = New-Object byte[] ($fs.Length - $pos)
                        $n = $fs.Read($buf, 0, $buf.Length)
                        # печатаем только целые строки, хвост дочитаем позже
                        $text = [Text.Encoding]::UTF8.GetString($buf, 0, $n)
                        $cut = if ($finished) { $text.Length } else { $text.LastIndexOf("`n") + 1 }
                        if ($cut -gt 0) {
                            $chunk = $text.Substring(0, $cut)
                            $pos += [Text.Encoding]::UTF8.GetByteCount($chunk)
                            $chunk.TrimEnd("`r", "`n") -split "`r?`n" | ForEach-Object { $_.TrimStart([char]0xFEFF) } | ForEach-Object { [Console]::Out.WriteLine($_) }
                        }
                    }
                } finally { $fs.Dispose() }
            } catch [IO.IOException] { }
        }
        if ($finished) { break }
        if ((Get-Date) -gt $deadline) { throw "Задание $Id не завершилось за $TimeoutSec с (каталог $Dir оставлен)" }
        if ($Abort -and (Get-Date) -gt $nextCheck) {
            $why = & $Abort
            if ($why -and -not (Test-Path -LiteralPath $rcFile)) { throw "Задание $Id сорвалось: $why (каталог $Dir)" }
            $nextCheck = (Get-Date).AddSeconds(2)
        }
        Start-Sleep -Milliseconds 100
    }
    # каталог не удаляем сразу (см. Clear-TvmQueue)
    return [int]((Get-Content -Raw -LiteralPath $rcFile).Trim())
}

function Invoke-TvmHyperV {
    <#
      Выполняет PowerShell-код с правами Hyper-V и печатает его вывод; возвращает код выхода.
      $Code — текст скрипта, $Arguments — hashtable, доступна в коде как $A; $TVM.VmName — выбранная VM.
      Если у токена текущего процесса нет прав Hyper-V (сеанс входа старше членства в Hyper-V Administrators):
      1) жив диспетчер (lib/hv-daemon.ps1) — задание кладётся в его очередь $TVM.Hvd\jobs, старт за доли секунды;
      2) иначе — через задачу планировщика CrownTestVM-HV (S4U, свежий токен того же пользователя; 6–9 с). Её воркер
         выполняет задания по одному, поэтому job.ps1 только запускает тело (lib/run-detached.ps1) и диспетчер
         отдельными процессами и сразу завершается: задания для разных VM идут параллельно.
    #>
    param(
        [Parameter(Mandatory)][string]$Code,
        [hashtable]$Arguments = @{},
        [int]$TimeoutSec = 3600
    )
    $Arguments['__Vm'] = $TVM.VmName
    $id = '{0:yyyyMMdd-HHmmss}-{1}-{2}' -f (Get-Date), $PID, ([guid]::NewGuid().ToString('N').Substring(0, 8))
    $utf8bom = New-Object Text.UTF8Encoding $true
    $newJob = {
        param([string]$Parent)
        New-Item -ItemType Directory -Force $Parent | Out-Null
        $d = Join-Path $Parent $id
        New-Item -ItemType Directory $d | Out-Null
        [IO.File]::WriteAllText((Join-Path $d 'args.json'), ($Arguments | ConvertTo-Json -Depth 6), $utf8bom)
        $body = @"
`$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
`$OutputEncoding = [Text.Encoding]::UTF8
`$env:CROWN_VM = ''
`$env:CROWN_MACHINE_ENV = '$($CrownMachine.__File)'
. '$($TVM.Code)\lib\common.ps1'
`$A = Get-Content -Raw -Encoding UTF8 '$d\args.json' | ConvertFrom-Json
Select-TvmVm `$A.__Vm
`$global:LASTEXITCODE = 0
try {
    & {
$Code
    } *>&1 | Out-String -Stream -Width 400
} catch {
    Write-Output ("ERROR: " + (`$_ | Out-String))
    exit 1
}
exit `$global:LASTEXITCODE
"@
        [IO.File]::WriteAllText((Join-Path $d 'body.ps1'), $body, $utf8bom)
        $d
    }
    Clear-TvmQueue

    if (Test-TvmHyperVToken) {
        $dir = & $newJob $TVM.Queue
        $out = Join-Path $dir 'out.log'
        # Из PowerShell 7 дочерний powershell.exe 5.1 наследует PSModulePath pwsh и не грузит свои модули
        # (ConvertTo-SecureString и т. п.): без переменной 5.1 строит пути сам.
        $pmp = $env:PSModulePath
        if ($PSVersionTable.PSEdition -eq 'Core') { $env:PSModulePath = $null }
        try {
            $p = Start-Process cmd.exe -ArgumentList @("/d", "/c", "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$dir\body.ps1`" > `"$out`" 2>&1") -NoNewWindow -PassThru -Wait
        } finally { $env:PSModulePath = $pmp }
        Get-Content -LiteralPath $out -Encoding UTF8 -ErrorAction SilentlyContinue | ForEach-Object { $_.TrimStart([char]0xFEFF) } | ForEach-Object { [Console]::Out.WriteLine($_) }
        Set-Content -LiteralPath (Join-Path $dir 'rc') -Value $p.ExitCode -Encoding ASCII
        return $p.ExitCode
    }

    if (Test-TvmDaemon) {
        $dir = & $newJob (Join-Path $TVM.Hvd 'jobs')
        New-Item -ItemType File (Join-Path $dir 'go') | Out-Null
        $deadline = (Get-Date).AddSeconds(5)
        while (-not (Test-Path -LiteralPath (Join-Path $dir 'taken')) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 50 }
        $mine = $false
        if (-not (Test-Path -LiteralPath (Join-Path $dir 'taken'))) {
            # диспетчер не взял (завершается?) — забираем сами и идём через воркер
            try { ([IO.File]::Open((Join-Path $dir 'taken'), 'CreateNew', 'Write', 'None')).Dispose(); $mine = $true } catch { }
        }
        if (-not $mine) {
            $abort = { if (-not (Test-TvmDaemon)) { 'диспетчер hv-daemon остановился' } }
            return Wait-TvmJob -Dir $dir -Id $id -TimeoutSec $TimeoutSec -Abort $abort
        }
        Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
    }

    $dir = & $newJob $TVM.Queue
    # job.ps1 выполняет воркер: запустить тело и диспетчер отдельными процессами и выйти
    $launcher = @"
`$ps = "`$env:windir\System32\WindowsPowerShell\v1.0\powershell.exe"
`$p = Start-Process `$ps -WindowStyle Hidden -PassThru -ArgumentList @(
    '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', '$($TVM.Code)\lib\run-detached.ps1', '-Dir', '$dir')
"launched `$(`$p.Id)"
try {
    New-Item -ItemType Directory -Force '$($TVM.Hvd)' | Out-Null
    Start-Process `$ps -WindowStyle Hidden -ArgumentList @(
        '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', '$($TVM.Code)\lib\hv-daemon.ps1', '-Dir', '$($TVM.Hvd)')
} catch { "hv-daemon не запущен: `$_" }
"@
    [IO.File]::WriteAllText((Join-Path $dir 'job.ps1'), $launcher, $utf8bom)
    New-Item -ItemType File (Join-Path $dir 'ready') | Out-Null
    try { Start-ScheduledTask -TaskName $TVM.TaskName -ErrorAction Stop }
    catch { Remove-Item -Recurse -Force $dir; throw "Нет прав Hyper-V и не удалось запустить задачу $($TVM.TaskName): $_. См. reference/TEST-VM.md навыка crown-swarm, раздел «Hyper-V rights»." }
    $doneFile = Join-Path $dir 'done'
    $abort = {
        # воркер отработал, а тело не стартовало
        if (Test-Path -LiteralPath $doneFile) {
            $d = (Get-Content -Raw -LiteralPath $doneFile -ErrorAction SilentlyContinue)
            if ($d -and $d.Trim() -ne '0') { "запуск через воркер не удался (код $($d.Trim()); $((Get-Content -Raw (Join-Path $dir 'output.log') -ErrorAction SilentlyContinue)))" }
        }
    }.GetNewClosure()
    return Wait-TvmJob -Dir $dir -Id $id -TimeoutSec $TimeoutSec -Abort $abort
}

# ---- функции ниже вызываются ВНУТРИ заданий Hyper-V ----

function Get-TvmCredential {
    # JSON {User, Password}; файл доступен только пользователю (DPAPI в S4U-сеансе недоступен, поэтому не Clixml).
    # Обе VM — клоны одной установки, учётные данные общие.
    $c = Get-Content -Raw -LiteralPath $TVM.CredFile | ConvertFrom-Json
    New-Object System.Management.Automation.PSCredential($c.User, (ConvertTo-SecureString $c.Password -AsPlainText -Force))
}

function Wait-TvmGuest {
    # Ждёт, пока PowerShell Direct начнёт отвечать.
    param([int]$TimeoutSec = 600)
    $cred = Get-TvmCredential
    $deadline = (Get-Date).AddSeconds($TimeoutSec)
    while ((Get-Date) -lt $deadline) {
        try {
            $r = Invoke-Command -VMName $TVM.VmName -Credential $cred -ScriptBlock { $env:COMPUTERNAME } -ErrorAction Stop
            if ($r) { return }
        } catch { }
        Start-Sleep 3
    }
    throw "PowerShell Direct в $($TVM.VmName) не ответил за $TimeoutSec с"
}

function New-TvmSession {
    New-PSSession -VMName $TVM.VmName -Credential (Get-TvmCredential)
}
