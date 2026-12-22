# Скопировать файл или каталог в VM (по умолчанию) или из VM (-FromGuest) через PowerShell Direct.
# Цель перезаписывается целиком: после копирования путь назначения = копия источника.
#   vm-copy <tmp>\build-crown\deployment\windows-amd64 C:\crown
#   vm-copy -FromGuest C:\crown\config\logs <tmp>\vm-logs
param(
    [Parameter(Mandatory, Position = 0)][string]$Source,
    [Parameter(Mandatory, Position = 1)][string]$Destination,
    [switch]$FromGuest,
    [string]$VM
)
. "$PSScriptRoot\lib\common.ps1"
if ($VM) { Select-TvmVm $VM }
Assert-TvmLock
if (-not $FromGuest) {
    $Source = (Resolve-Path -LiteralPath $Source).Path
} else {
    $Destination = [IO.Path]::GetFullPath($Destination)
}
$code = Invoke-TvmHyperV -TimeoutSec 3600 -Arguments @{ Src = $Source; Dst = $Destination; From = [bool]$FromGuest } -Code @'
$s = New-TvmSession
try {
    if (-not $A.From) {
        Invoke-Command -Session $s -ArgumentList $A.Dst -ScriptBlock {
            param($d)
            if (Test-Path -LiteralPath $d) { Remove-Item -LiteralPath $d -Recurse -Force }
            $parent = Split-Path $d
            if ($parent -and -not (Test-Path -LiteralPath $parent)) { New-Item -ItemType Directory -Force $parent | Out-Null }
        }
        Copy-Item -LiteralPath $A.Src -Destination $A.Dst -ToSession $s -Recurse -Force
        $n = Invoke-Command -Session $s -ArgumentList $A.Dst -ScriptBlock { param($d) @(Get-ChildItem -LiteralPath $d -Recurse -File -ErrorAction SilentlyContinue).Count + [int](Test-Path -LiteralPath $d -PathType Leaf) }
        "скопировано в VM: $($A.Dst) (файлов: $n)"
    } else {
        if (Test-Path -LiteralPath $A.Dst) { Remove-Item -LiteralPath $A.Dst -Recurse -Force }
        $parent = Split-Path $A.Dst
        if ($parent -and -not (Test-Path -LiteralPath $parent)) { New-Item -ItemType Directory -Force $parent | Out-Null }
        Copy-Item -LiteralPath $A.Src -Destination $A.Dst -FromSession $s -Recurse -Force
        "скопировано из VM: $($A.Dst)"
    }
} finally { Remove-PSSession $s }
'@
exit $code
