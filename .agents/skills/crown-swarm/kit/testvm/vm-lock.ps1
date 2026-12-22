# Занять тестовую VM: vm-lock <задача> [-VM CrownTestVM2] [-WaitMin 60].
# Берёт первую свободную VM из vms.txt (CrownTestVM, затем CrownTestVM2) и ждёт, если заняты все.
# Какую VM взял, печатает и запоминает в блокировке вместе с ключом сеанса агента (T3CODE_THREAD_ID /
# CLAUDE_CODE_SESSION_ID): остальные vm-* этого агента работают с ней сами. Без такого ключа
# (или из другого агента/дочернего потока) VM указывают явно: CROWN_VM=<имя> vm-... или -VM <имя>.
param([Parameter(Mandatory, Position = 0)][string]$Owner, [int]$WaitMin = 60, [string]$VM)
. "$PSScriptRoot\lib\common.ps1"
$key = Get-TvmSessionKey
$want = if ($VM) { $VM } else { $env:CROWN_VM }
$candidates = if ($want) { @($TvmVms | Where-Object Name -eq $want) } else { Get-TvmEnabledVms }
if (-not $candidates) { Write-Error "нет такой тестовой VM: $want (есть: $(($TvmVms.Name) -join ', '))"; exit 2 }

# уже держим блокировку этим сеансом — повторно не берём
if ($key) {
    foreach ($c in $candidates) {
        $li = Get-TvmLockInfo $c.Lock
        if ($li -and $li.Session -eq $key) { "VM уже занята этим агентом: $($c.Name) ($($li.Owner))"; exit 0 }
    }
}
$deadline = (Get-Date).AddMinutes($WaitMin)
while ($true) {
    foreach ($c in $candidates) {
        try { New-Item -ItemType Directory -Path $c.Lock -ErrorAction Stop | Out-Null } catch { continue }
        $line = "$($Owner -replace '\s+', '_') $(Get-Date -Format s) pid=$PID vm=$($c.Name)"
        if ($key) { $line += " session=$key" }
        Set-Content -Path (Join-Path $c.Lock 'owner') -Value $line -Encoding UTF8
        "VM занята: $Owner → $($c.Name)"
        if (-not $key) { "Ключа сеанса нет: указывай VM явно в каждом вызове — CROWN_VM=$($c.Name) vm-..." }
        exit 0
    }
    if ((Get-Date) -gt $deadline) {
        $busy = ($candidates | ForEach-Object { "$($_.Name): $((Get-TvmLockInfo $_.Lock).Owner)" }) -join '; '
        Write-Error "VM заняты дольше $WaitMin мин — $busy"; exit 1
    }
    Start-Sleep 20
}
