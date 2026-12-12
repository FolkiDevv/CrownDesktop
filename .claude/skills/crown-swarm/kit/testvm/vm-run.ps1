# Выполнить PowerShell-команду в VM (PowerShell Direct, от админа VM, неинтерактивно, сеанс 0).
# Печатает stdout+stderr, возвращает код выхода команды.
#   vm-run 'Get-Process | Select -First 3'
#   vm-run -TimeoutSec 3600 'C:\testvm\setup.exe /S; exit $LASTEXITCODE'
# Для GUI и всего, что требует рабочего стола пользователя, — vm-run-interactive.
param(
    [Parameter(Mandatory, Position = 0, ValueFromRemainingArguments)][string[]]$Command,
    [int]$TimeoutSec = 1800,
    [string]$VM
)
. "$PSScriptRoot\lib\common.ps1"
if ($VM) { Select-TvmVm $VM }
Assert-TvmLock
$code = Invoke-TvmHyperV -TimeoutSec ($TimeoutSec + 60) -Arguments @{ Cmd = ($Command -join ' ') } -Code @'
$r = Invoke-Command -VMName $TVM.VmName -Credential (Get-TvmCredential) -ArgumentList $A.Cmd -ScriptBlock {
    param($c)
    $pre = '[Console]::OutputEncoding = New-Object Text.UTF8Encoding $false; $ProgressPreference = ''SilentlyContinue''; '
    $enc = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($pre + $c))
    $psi = New-Object Diagnostics.ProcessStartInfo 'powershell.exe', "-NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand $enc"
    $psi.UseShellExecute = $false; $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true
    $psi.StandardOutputEncoding = [Text.Encoding]::UTF8; $psi.StandardErrorEncoding = [Text.Encoding]::UTF8
    $p = [Diagnostics.Process]::Start($psi)
    $errTask = $p.StandardError.ReadToEndAsync()
    $out = $p.StandardOutput.ReadToEnd()
    $p.WaitForExit()
    [pscustomobject]@{ Out = $out; Err = $errTask.Result; Code = $p.ExitCode }
}
if ($r.Out) { $r.Out.TrimEnd() }
$err = [string]$r.Err
if ($err -match '^#< CLIXML') {
    # powershell.exe пишет в перенаправленный stderr CLIXML: оставляем только записи ошибок
    $err = ([regex]::Matches($err, '<S S="Error">(.*?)</S>') | ForEach-Object {
        [regex]::Replace($_.Groups[1].Value, '_x([0-9A-Fa-f]{4})_', { param($m) [string][char][Convert]::ToInt32($m.Groups[1].Value, 16) })
    }) -join ''
    $err = [Net.WebUtility]::HtmlDecode($err)
}
if ($err.Trim()) { $err.TrimEnd() }
exit $r.Code
'@
exit $code
