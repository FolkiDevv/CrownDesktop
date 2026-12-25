# Only in a disposable Windows VM, in an isolated folder beside the three binaries.
param([switch]$FarmVM, [switch]$Interactive, [switch]$Standard)
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot
if ($Interactive) {
    # The farm account can have an unsplit administrator token even with
    # RunLevel Limited. Use a disposable standard user in this clean VM.
    $account = 'ipc' + [guid]::NewGuid().ToString('N').Substring(0,8)
    $password = ConvertTo-SecureString ('T7!' + [guid]::NewGuid().ToString('N')) -AsPlainText -Force
    $user = New-LocalUser -Name $account -Password $password
    try {
        Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $user
        $credential = [System.Management.Automation.PSCredential]::new(".\$account", $password)
        $argLine = '-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $PSCommandPath + '" -Standard'
        Start-Process -FilePath powershell.exe -ArgumentList $argLine -LoadUserProfile -Credential $credential -Wait -WindowStyle Hidden
    } catch {
        Set-Content -LiteralPath .\verify.log -Value "$_"
        Set-Content -LiteralPath .\complete -Value 'failed'
    } finally { Remove-LocalUser -InputObject $user }
    exit 0
}
if (-not $Standard) {
    if (-not $FarmVM) { throw 'Use -FarmVM only inside a fresh Windows farm VM' }
    if (Test-Path .\complete) { throw 'Use an empty staging directory for each run' }
    $task = "ipc297-" + [guid]::NewGuid().ToString('N')
    $action = New-ScheduledTaskAction -Execute powershell.exe -Argument ('-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $PSCommandPath + '" -Interactive')
    $principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType Interactive -RunLevel Highest
    Register-ScheduledTask -TaskName $task -Principal $principal -Action $action | Out-Null
    try {
        Start-ScheduledTask -TaskName $task
        for ($i=0; $i -lt 180; $i++) {
            Start-Sleep -Seconds 1
            if (Test-Path .\complete) { break }
        }
        Get-Content .\verify.log
        if ((Get-Content .\complete) -ne 'pass') { throw 'probe failed' }
    } finally {
        Unregister-ScheduledTask -TaskName $task -Confirm:$false
    }
    exit 0
}

function Write-Evidence([string]$Line) {
    Add-Content -LiteralPath .\verify.log -Value $Line -Encoding UTF8
}
function Wait-ForLine([string]$Pattern, [int]$Count = 1) {
    for ($i=0; $i -lt 150; $i++) {
        if (@(Select-String -LiteralPath .\owner.log -Pattern $Pattern).Count -ge $Count) { return }
        Start-Sleep -Milliseconds 100
    }
    throw "Timeout waiting for $Pattern"
}
function Get-ProbeChild([string]$Pattern) {
    $match = Select-String -LiteralPath .\owner.log -Pattern "$Pattern pid=(\d+)" | Select-Object -Last 1
    Get-Process -Id $match.Matches[0].Groups[1].Value
}
function Start-Probe([string]$Arguments) {
    Start-Process -FilePath .\Crown.exe -ArgumentList $Arguments -PassThru -WindowStyle Hidden -RedirectStandardError .\owner.log
}
function Assert-Stopped($Process) {
    if (-not $Process.WaitForExit(35000)) { throw 'Process hung' }
}
$result = 'failed'
try {
    Set-Content -LiteralPath .\verify.log -Value ([Environment]::OSVersion.VersionString) -Encoding UTF8
    $me = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if ($me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'expected a limited token' }
    $owner = Start-Probe '-once'
    Assert-Stopped $owner
    Wait-ForLine 'privileged=false'
    Wait-ForLine 'ui ready'
    Write-Evidence (Get-Content .\owner.log -Raw)
    Write-Evidence 'PASS limited token, stock core, snapshot, normal exit'
    $owner = Start-Probe '-tray'
    Wait-ForLine 'ui ready'
    Wait-ForLine 'core_ready=true visible=false links=0'
    $core = Get-ProbeChild 'core verified'
    $ui = Get-ProbeChild 'ui started'
    & .\Crown.exe 'crown://test/fixture'
    if ($LASTEXITCODE) { throw 'activation failed' }
    Wait-ForLine 'core_ready=true visible=true links=1'
    if (Select-String -Quiet .\owner.log -Pattern fixture) { throw 'link in diagnostics' }
    Stop-Process -InputObject $ui -Force
    Wait-ForLine 'attempt=2'
    Wait-ForLine 'ui ready' 2
    Stop-Process -InputObject (Get-ProbeChild 'ui started') -Force
    Wait-ForLine 'ui ready' 3
    Stop-Process -InputObject (Get-ProbeChild 'ui started') -Force
    Wait-ForLine 'ui lost' 3
    & .\Crown.exe -tray
    if ($LASTEXITCODE -or @(Select-String -LiteralPath .\owner.log -Pattern 'ui started').Count -ne 3) { throw 'tray reset launch budget' }
    & .\Crown.exe
    if ($LASTEXITCODE) { throw 'manual activation failed' }
    Wait-ForLine 'ui ready' 4
    Wait-ForLine 'view revision=3 core_ready=true visible=true links=1'
    Write-Evidence 'PASS explicit reactivation after automatic restart limit'
    $ui = Get-ProbeChild 'ui started'
    Stop-Process -InputObject $core -Force
    Wait-ForLine 'core_ready=false visible=true links=1'
    & .\Crown.exe -quit
    if ($LASTEXITCODE) { throw 'quit failed' }
    Assert-Stopped $owner
    Assert-Stopped $ui
    Write-Evidence (Get-Content .\owner.log -Raw)
    Write-Evidence 'PASS tray, activation, UI restart, same core, core failure, shutdown'
    $owner = Start-Probe '-tray'
    Wait-ForLine 'ui ready'
    $core = Get-ProbeChild 'core verified'
    $ui = Get-ProbeChild 'ui started'
    Stop-Process -InputObject $owner -Force
    Assert-Stopped $ui
    Assert-Stopped $core
    Write-Evidence 'PASS parent failure, both children stopped'
    foreach ($mode in 'version','partial','stall') {
        $owner = Start-Probe "-once -probe=$mode"
        Assert-Stopped $owner
        Wait-ForLine 'ui unavailable'
        if (@(Select-String -LiteralPath .\owner.log -Pattern 'ui started').Count -ne 3) { throw 'wrong launch count' }
        if ($mode -eq 'version') { Wait-ForLine 'version rejected' }
        Write-Evidence "PASS $mode, at most three launches"
    }
    $result = 'pass'
} catch {
    Write-Evidence "$_ ($($_.InvocationInfo.ScriptLineNumber))"
    if (Test-Path .\owner.log) { Write-Evidence (Get-Content .\owner.log -Raw) }
} finally {
    if ($owner -and -not $owner.HasExited) { Stop-Process -InputObject $owner -Force }
    Set-Content -LiteralPath .\complete -Value $result
}
