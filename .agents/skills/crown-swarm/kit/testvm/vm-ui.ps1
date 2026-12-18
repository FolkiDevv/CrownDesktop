# UIA-автоматизация в интерактивном сеансе VM: копирует Python-скрипт в VM и запускает его
# на рабочем столе пользователя (Python 3 + pywinauto + Pillow установлены в VM).
#   vm-ui <tmp>\click_start.py [аргументы...]
# Вывод скрипта печатается, код выхода возвращается. Файлы, которые скрипт пишет в C:\testvm\ui\out,
# забирай через vm-copy -FromGuest C:\testvm\ui\out <каталог>.
param(
    [Parameter(Mandatory, Position = 0)][string]$Script,
    [Parameter(Position = 1, ValueFromRemainingArguments)][string[]]$ScriptArgs = @(),
    [int]$TimeoutSec = 600,
    [string]$VM
)
. "$PSScriptRoot\lib\common.ps1"
if ($VM) { Select-TvmVm $VM }
Assert-TvmLock
$Script = (Resolve-Path -LiteralPath $Script).Path
$name = Split-Path $Script -Leaf
$guest = "C:\testvm\ui\$name"
& "$PSScriptRoot\vm-copy.ps1" $Script $guest | Out-Null
if ($LASTEXITCODE) { exit $LASTEXITCODE }
$quoted = ($ScriptArgs | ForEach-Object { "'" + ($_ -replace "'", "''") + "'" }) -join ' '
& "$PSScriptRoot\vm-run-interactive.ps1" -Wait -TimeoutSec $TimeoutSec "New-Item -ItemType Directory -Force C:\testvm\ui\out | Out-Null; Set-Location C:\testvm\ui; & python.exe -X utf8 '$guest' $quoted 2>&1 | ForEach-Object { `"`$_`" }; exit `$LASTEXITCODE"
exit $LASTEXITCODE
