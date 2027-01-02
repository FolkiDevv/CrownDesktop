# Crown: check the crown-library test installer (#309) only in a fresh disposable Windows VM.
# Use its non-elevated desktop user. The caller must attest the disposable VM and opt into
# the isolated library for this entire session, including any manual Cancel step.
#
#   $env:CROWN_LIBRARY_TEST_VM = '1'
#   powershell -NoProfile -ExecutionPolicy Bypass -File vm_check.ps1 -Setup <setup.exe> -Report <folder>
#       [-Sums <SHA256SUMS>] [-WithRunningApp] [-Phase All|PrepareCancel|VerifyCancel]
#
# All (default), unattended: what exists before; a fresh silent install; refusals (a folder that is not ours, a folder
# outside %LOCALAPPDATA%\Programs); a silent update; with -WithRunningApp an update while the coordinator runs and while
# a coordinator from another folder owns the same VM library; a silent uninstall; what exists after, compared with before.
# PrepareCancel / VerifyCancel: the cancelled update, which needs a hand on Cancel between them (see the doc).
# Writes <Report>\report.txt and the Inno Setup logs; exits 1 when a check failed.
param(
    [Parameter(Mandatory = $true)][string]$Setup,
    [Parameter(Mandatory = $true)][string]$Report,
    [string]$Sums = '',
    [switch]$WithRunningApp,
    [ValidateSet('All', 'PrepareCancel', 'VerifyCancel')][string]$Phase = 'All'
)
$ErrorActionPreference = 'Stop'

# A live child may keep redirected stderr open after this script exits.
# Only append once the report directory has passed the safety checks.
$script:FailureLog = $null
$script:CheckStage = 'preflight'
trap {
    $lineNumber = $_.InvocationInfo.ScriptLineNumber
    $errorClass = $_.Exception.GetBaseException().GetType().Name
    $diagnostic = "FAIL  stage=$script:CheckStage line=$lineNumber error=$errorClass"
    if ($script:FailureLog) {
        try { [IO.File]::AppendAllText($script:FailureLog, $diagnostic + [Environment]::NewLine) } catch {}
    }
    try { [Console]::Error.WriteLine($diagnostic) } catch {}
    exit 1
}

if ($env:CROWN_LIBRARY_TEST_VM -cne '1') {
    throw 'Requires a disposable test VM with CROWN_LIBRARY_TEST_VM=1 in the parent session.'
}
# HypervisorPresent alone is also true on a workstation running Hyper-V.
$machine = Get-CimInstance Win32_ComputerSystem
if (-not $machine.HypervisorPresent -or $machine.Model -notmatch 'Virtual Machine|VirtualBox|VMware|KVM|QEMU|OpenStack Nova|Standard PC \(') {
    throw 'Unrecognized VM. Refusing to install.'
}
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [Security.Principal.WindowsPrincipal]::new($identity)
if ($identity.IsSystem -or $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) -or
    -not [Environment]::UserInteractive -or [Diagnostics.Process]::GetCurrentProcess().SessionId -eq 0) {
    throw 'Run as the non-elevated VM desktop user.'
}

$AppGuid = 'AFBDBDDE-602F-4E65-AED6-F66C93E10D00'
$UninstallKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{$AppGuid}_is1"
$Programs = Join-Path $env:LOCALAPPDATA 'Programs'
$App = Join-Path $Programs 'Crown Simple Test'
$Library = Join-Path $env:LOCALAPPDATA 'CrownSimplePreviewVM'
$Database = Join-Path $Library 'library.sqlite'
$OwnerFile = Join-Path "$Library-ipc" 'owner'
$foreign = Join-Path $Programs 'Crown Simple Foreign'
$outside = Join-Path $env:PUBLIC 'Crown Simple Outside'
$named = Join-Path $Programs 'Crown'
$sibling = Join-Path $Programs 'other-install'
$StartMenu = [Environment]::GetFolderPath('Programs')
if ($env:LOCALAPPDATA -ine [Environment]::GetFolderPath('LocalApplicationData')) {
    throw 'The installer and the library must share the same VM desktop profile.'
}
$Setup = (Resolve-Path -LiteralPath $Setup).Path
$script:Failures = 0

function Write-Line([string]$Text) {
    Add-Content -LiteralPath $Log -Value $Text -Encoding UTF8
    Write-Host $Text
}
function Test-Check([string]$Name, [bool]$Ok, [string]$Detail = '') {
    if ($Ok) { Write-Line "PASS  $Name" } else { $script:Failures++; Write-Line "FAIL  $Name $Detail" }
}
# Keep the original process handle even for commands that exit immediately on Windows PowerShell 5.1.
function Invoke-ProcessExitCode([string]$FilePath, [string[]]$ArgumentList, [string]$WorkingDirectory,
    [int]$TimeoutMs, [string]$TimeoutMessage) {
    $info = [System.Diagnostics.ProcessStartInfo]::new()
    $info.FileName = $FilePath
    $info.UseShellExecute = $false
    $info.WorkingDirectory = $WorkingDirectory
    # The caller already quotes paths in /LOG and /DIR.
    $info.Arguments = $ArgumentList -join ' '
    $process = [System.Diagnostics.Process]::Start($info)
    if ($null -eq $process) { throw "Failed to start $FilePath" }
    try {
        # Wait only for this process, never for descendants such as the restarted tray.
        if (-not $process.WaitForExit($TimeoutMs)) { throw $TimeoutMessage }
        $exitCode = $process.ExitCode
        if ($null -eq $exitCode) { throw "Missing exit code for $FilePath" }
        return $exitCode
    } finally {
        $process.Dispose()
    }
}
function Invoke-Setup([string]$Name, [string[]]$Arguments) {
    $logFile = Join-Path $Report "$Name.log"
    $all = @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$logFile`"") + $Arguments
    $exitCode = Invoke-ProcessExitCode $Setup $all $PWD.Path 120000 "Setup timeout: $Name"
    Write-Line "      $Name exit $exitCode"
    return $exitCode
}
function Invoke-Uninstall([string]$Name) {
    $u = Get-ChildItem -LiteralPath $App -Filter 'unins*.exe' -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $u) { return -1 }
    $logFile = Join-Path $Report "$Name.log"
    $all = @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$logFile`"")
    $exitCode = Invoke-ProcessExitCode $u.FullName $all $PWD.Path 120000 "Uninstall timeout: $Name"
    # The uninstaller runs a copy of itself from %TEMP%: wait until the folder settles.
    for ($i = 0; $i -lt 60 -and (Test-Path -LiteralPath $UninstallKey); $i++) { Start-Sleep -Milliseconds 500 }
    Write-Line "      $Name exit $exitCode"
    return $exitCode
}
# The Start menu entry, "Crown Simple (test)" or its translation, whichever language Setup chose.
function Get-Shortcut {
    Get-ChildItem -LiteralPath $StartMenu -Filter 'Crown Simple (*).lnk' -ErrorAction SilentlyContinue
}
# Only use a live handle for the same process as the CIM row. A PID can be
# reused between calls, and CIM timestamps have microsecond precision.
function Get-CrownImagePath($Item) {
    $process = $null
    try {
        $process = Get-Process -Id $Item.ProcessId -ErrorAction Stop
        $null = $process.Handle
        if ($process.Id -ne $Item.ProcessId -or "$($process.ProcessName).exe" -ine $Item.Name -or
            $null -eq $Item.CreationDate -or
            [Math]::Abs($process.StartTime.ToUniversalTime().Ticks - $Item.CreationDate.ToUniversalTime().Ticks) -ge 10) {
            return $null
        }
        $path = $process.MainModule.FileName
        if (-not $process.HasExited) { return $path }
    } catch {
        # Exited or inaccessible. The caller must discard the entire snapshot.
        return $null
    } finally {
        if ($null -ne $process) { $process.Dispose() }
    }
}
function Get-CrownProcesses([string]$Dir, [long]$BudgetMs = 5000) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $limit = [Math]::Min([long]5000, $BudgetMs)
    $filter = "Name='Crown.exe' OR Name='CrownUI.exe' OR Name='ThroneCore.exe'"
    $attempt = 0
    $issue = 'deadline'
    while ($timer.ElapsedMilliseconds -lt $limit) {
        $attempt++
        $snapshot = [Collections.Generic.List[object]]::new()
        $issue = $null
        try {
            $items = @(Get-CimInstance Win32_Process -Filter $filter -OperationTimeoutSec 2 -ErrorAction Stop)
        } catch {
            $issue = 'CIM-query-failed'
            $items = @()
        }
        foreach ($item in $items) {
            if ($timer.ElapsedMilliseconds -ge $limit) { $issue = 'deadline'; break }
            if ($item.ProcessId -le 0 -or $item.Name -notin 'Crown.exe', 'CrownUI.exe', 'ThroneCore.exe') {
                $issue = 'invalid-process-identity'
                break
            }
            $path = $item.ExecutablePath
            if ($attempt -gt 1 -and [string]::IsNullOrWhiteSpace($path)) {
                $path = Get-CrownImagePath $item
            }
            if ([string]::IsNullOrWhiteSpace($path) -or
                $path -notmatch '^(?:[a-z]:\\|\\\\[^\\]+\\[^\\]+\\)' -or [IO.Path]::GetFileName($path) -ine $item.Name) {
                $issue = "unresolved-image name=$($item.Name) pid=$($item.ProcessId)"
                break
            }
            # Resolve every row before returning anything, even for a directory query.
            if (-not $Dir -or [IO.Path]::GetDirectoryName($path) -ieq $Dir) {
                $snapshot.Add([pscustomobject]@{
                    Name = $item.Name
                    ProcessId = $item.ProcessId
                    ParentProcessId = $item.ParentProcessId
                    ExecutablePath = $path
                })
            }
        }
        if (-not $issue) {
            if ($timer.ElapsedMilliseconds -lt $limit) { return $snapshot }
            $issue = 'deadline'
            break
        }
        Start-Sleep -Milliseconds 150
    }
    $script:CheckStage = "$script:CheckStage/process-snapshot reason=$issue attempts=$attempt"
    throw [TimeoutException]::new('Cannot confirm a complete Crown process list.')
}
function Assert-NoLibrary {
    foreach ($path in @($Library, "$Library-ipc", "$Library-transition", "$env:LOCALAPPDATA\CrownSimplePreview",
        "$env:LOCALAPPDATA\CrownSimplePreview-ipc", "$env:LOCALAPPDATA\CrownSimplePreview-transition",
        "$env:LOCALAPPDATA\crown-simple-stand", "$env:LOCALAPPDATA\crown-ipc-297")) {
        if (Test-Path -LiteralPath $path) { throw "Refusing existing data: $path" }
    }
}
function Assert-CleanVM {
    Assert-NoLibrary
    if (Get-CrownProcesses) { throw 'A Crown process already exists.' }
    foreach ($path in @($foreign, $outside, $named, $sibling, "$Programs\Throne", "$env:ProgramFiles\Crown",
        "$env:LOCALAPPDATA\Crown", "$env:ProgramFiles\Throne", "$env:LOCALAPPDATA\Throne",
        "HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{$AppGuid}_is1")) {
        if (Test-Path -LiteralPath $path) { throw "Refusing existing data: $path" }
    }
    if (Get-ChildItem -LiteralPath $env:TEMP -Directory -Force -Filter 'crown-simple-test-rollback-*') {
        throw 'Found a previous rollback directory.'
    }
    if ($Phase -eq 'VerifyCancel') {
        # Only the read-only half may see the test install left by PrepareCancel.
        if (-not (Test-Path -LiteralPath "$Report\before-cancel.txt" -PathType Leaf)) { throw 'Missing PrepareCancel report.' }
    } elseif ((Test-Path -LiteralPath $App) -or (Test-Path -LiteralPath $UninstallKey) -or (Get-Shortcut)) {
        throw 'Refusing a previous test installation.'
    }
}
# The coordinator holds owner open for writing and locks one byte at offset 4096.
# Keep both the stream buffer and the read below that lock. Retry partial records.
function Test-OwnerRecord([int]$OwnerId) {
    $stream = [IO.FileStream]::new($OwnerFile, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite, 95)
    try {
        $buffer = New-Object byte[] 95
        $count = $stream.Read($buffer, 0, $buffer.Length)
        if ($count -eq 0 -or $count -eq $buffer.Length -or $count -ne $stream.Length) { return $false }
        $record = [Text.Encoding]::ASCII.GetString($buffer, 0, $count)
        return $record -cmatch ("^" + $OwnerId + " [A-Z2-7]{26}\n\z")
    } finally {
        $stream.Dispose()
    }
}
# RunLibrary publishes the PID before opening SQLite or starting the UI. Wait for
# all three signals. -tray still opens a test window. No connection or core is needed.
function Wait-Owner([string]$Dir, [int]$ExpectedId = 0) {
    $previousStage = $script:CheckStage
    $script:CheckStage = "$previousStage/Wait-Owner"
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $items = @(Get-CrownProcesses $Dir (30000 - $timer.ElapsedMilliseconds))
        $owners = @($items | Where-Object { $_.ExecutablePath -ieq "$Dir\Crown.exe" })
        if ($owners.Count -eq 1) {
            $ownerId = $owners[0].ProcessId
            $ui = $items | Where-Object { $_.ExecutablePath -ieq "$Dir\CrownUI.exe" -and $_.ParentProcessId -eq $ownerId }
            if (($ExpectedId -eq 0 -or $ownerId -eq $ExpectedId) -and $ui -and
                (Test-Path -LiteralPath $Database -PathType Leaf) -and (Test-Path -LiteralPath $OwnerFile -PathType Leaf) -and
                (Test-OwnerRecord $ownerId)) {
                Write-Line "      $Dir\Crown.exe owner PID $ownerId"
                $process = Get-Process -Id $ownerId
                # Pin the handle before a short-lived quit command can make the PID disappear.
                $null = $process.Handle
                $script:CheckStage = $previousStage
                return $process
            }
        }
        Start-Sleep -Milliseconds 250
    } while ($timer.ElapsedMilliseconds -lt 30000)
    throw [TimeoutException]::new('Owner and UI not confirmed.')
}
function Start-Owner([string]$Dir) {
    if (Get-CrownProcesses) { throw 'Another instance is still running.' }
    $p = Start-Process -FilePath "$Dir\Crown.exe" -ArgumentList '-tray' -WorkingDirectory $Dir -NoNewWindow -PassThru
    return Wait-Owner $Dir $p.Id
}
function Invoke-CrownCommand([string]$Dir, [string[]]$Arguments, [int]$ExpectedExit) {
    $exitCode = Invoke-ProcessExitCode "$Dir\Crown.exe" $Arguments $Dir 20000 "Timeout: $Dir\Crown.exe $Arguments"
    Test-Check "$Dir\Crown.exe $Arguments exits $ExpectedExit" ($exitCode -eq $ExpectedExit) "exit $exitCode"
    if ($exitCode -ne $ExpectedExit) { throw 'Unexpected command result.' }
}
function Test-OwnerAlive([string]$Name, [string]$Dir, $Owner) {
    # Keep the original process handle as well as checking the current IPC owner.
    if (-not $Owner.HasExited) { $null = Wait-Owner $Dir $Owner.Id }
    $alive = -not $Owner.HasExited
    Test-Check "$Name keeps Crown.exe PID $($Owner.Id) alive" $alive
    if (-not $alive) { throw 'The original coordinator exited.' }
}
function Test-OwnerExit([string]$Dir, $Owner, [string[]]$Arguments) {
    Test-OwnerAlive 'before quit' $Dir $Owner
    Invoke-CrownCommand $Dir $Arguments 0
    $exited = $Owner.WaitForExit(20000)
    $detail = "owner PID $($Owner.Id) still running"
    if ($exited) {
        # The UI can outlive the coordinator briefly. Require a complete, empty
        # snapshot of this installation before the next start or library hash.
        $timer = [Diagnostics.Stopwatch]::StartNew()
        do {
            $remaining = @(Get-CrownProcesses $Dir (5000 - $timer.ElapsedMilliseconds))
            $exited = $remaining.Count -eq 0
            if ($exited) { break }
            $detail = "still running: " + (($remaining | ForEach-Object { "$($_.Name) PID $($_.ProcessId)" }) -join ', ')
            Start-Sleep -Milliseconds 150
        } while ($timer.ElapsedMilliseconds -lt 5000)
    }
    Test-Check "$Dir $Arguments stops all of it" $exited $detail
    if (-not $exited) { throw 'The installation is still running.' }
}
function Get-Hashes([string]$Dir) {
    $h = @{}
    if (Test-Path -LiteralPath $Dir) {
        Get-ChildItem -LiteralPath $Dir -Recurse -File | ForEach-Object {
            $h[$_.FullName.Substring($Dir.Length)] = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash
        }
    }
    return $h
}
# What production Crown, Throne and the system own, and what the lab installer must never change.
function Get-Snapshot {
    $s = [ordered]@{}
    $s['HKCU crown:// class'] = Test-Path 'HKCU:\Software\Classes\crown'
    $s['HKCU Crown.Config'] = Test-Path 'HKCU:\Software\Classes\Crown.Config'
    $run = Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -ErrorAction SilentlyContinue
    $s['HKCU Run values'] = if ($run) { ($run.PSObject.Properties | Where-Object { $_.Name -notlike 'PS*' } | ForEach-Object Name | Sort-Object) -join ',' } else { '' }
    $s['HKLM Crown key'] = Test-Path 'HKLM:\Software\Crown'
    $s['HKLM uninstall entries'] = (Get-ChildItem 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall' | ForEach-Object PSChildName | Sort-Object) -join ','
    $s['HKCU uninstall entries'] = (Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall' -ErrorAction SilentlyContinue | ForEach-Object PSChildName | Where-Object { $_ -ne "{$AppGuid}_is1" } | Sort-Object) -join ','
    $s['scheduled tasks'] = (Get-ScheduledTask | Where-Object { $_.TaskName -match 'Crown|Throne' } | ForEach-Object TaskName | Sort-Object) -join ','
    $s['services'] = (Get-Service | Where-Object { $_.Name -match 'Crown|Throne|sing|wintun' } | ForEach-Object Name | Sort-Object) -join ','
    $s['firewall rules'] = (Get-NetFirewallRule -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -match 'Crown|Throne' } | Measure-Object).Count
    $s['network adapters'] = (Get-NetAdapter -IncludeHidden -ErrorAction SilentlyContinue | ForEach-Object Name | Sort-Object) -join ','
    $s['proxy'] = (Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings').ProxyEnable
    $s['startup folder'] = (Get-ChildItem ([Environment]::GetFolderPath('Startup')) -ErrorAction SilentlyContinue | ForEach-Object Name | Sort-Object) -join ','
    foreach ($dir in @("$env:ProgramFiles\Crown", "$env:LOCALAPPDATA\Crown", "$env:ProgramFiles\Throne")) {
        $h = Get-Hashes $dir
        $s["files $dir"] = ($h.Keys | Sort-Object | ForEach-Object { "$_=$($h[$_])" }) -join ';'
    }
    return $s
}
function Compare-Snapshot($Before, $After) {
    foreach ($k in $Before.Keys) {
        Test-Check "unchanged: $k" ("$($Before[$k])" -eq "$($After[$k])") "before '$($Before[$k])' after '$($After[$k])'"
    }
}
function Test-Installed([string]$Name) {
    Test-Check "$Name`: Crown.exe, CrownUI.exe, ThroneCore.exe installed" ((Test-Path "$App\Crown.exe") -and (Test-Path "$App\CrownUI.exe") -and (Test-Path "$App\ThroneCore.exe"))
    Test-Check "$Name`: marker of this installer" ((Test-Path "$App\.crown-simple-test-install") -and ((Get-Content "$App\.crown-simple-test-install" -Raw) -match $AppGuid))
    Test-Check "$Name`: own uninstall entry in HKCU" (Test-Path $UninstallKey)
    Test-Check "$Name`: no uninstall entry in HKLM" (-not (Test-Path "HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{$AppGuid}_is1"))
    Test-Check "$Name`: Start menu entry of its own" ([bool](Get-Shortcut))
    if ($Sums) {
        $seen = @{}
        foreach ($line in Get-Content -LiteralPath $Sums) {
            if ($line -match '^([0-9a-f]{64}) [ *]?(?:stage/)?(?:Crown/)?(Crown|CrownUI|ThroneCore)\.exe$') {
                $seen[$Matches[2]] = $true
                $got = (Get-FileHash -LiteralPath "$App\$($Matches[2]).exe" -Algorithm SHA256).Hash.ToLower()
                Test-Check "$Name`: $($Matches[2]).exe matches SHA256SUMS" ($got -eq $Matches[1]) $got
            }
        }
        Test-Check "$Name`: hashes found for all three programs" ($seen.Count -eq 3)
    }
}

Assert-CleanVM
if ($Phase -ne 'VerifyCancel' -and -not (Test-Path -LiteralPath $Report)) {
    New-Item -ItemType Directory -Path $Report | Out-Null
    Assert-CleanVM
}
$Report = (Resolve-Path -LiteralPath $Report).Path
$Log = Join-Path $Report 'report.txt'
if ($Phase -ne 'VerifyCancel' -and (Test-Path -LiteralPath $Log)) { throw 'Use a fresh report directory.' }
$script:FailureLog = $Log
$script:CheckStage = $Phase
Write-Line "== vm_check.ps1 $Phase $(Get-Date -Format s) on $env:COMPUTERNAME as $env:USERNAME"
Write-Line "   setup $Setup sha256 $((Get-FileHash -LiteralPath $Setup -Algorithm SHA256).Hash)"
Write-Line "   elevated: $(([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator))"

if ($Phase -eq 'PrepareCancel') {
    # An installed test build whose LICENSE says "rollback sentinel": an update replaces it, so after a cancelled update
    # it must say so again, and the sums of the programs must be the earlier ones.
    Test-Check 'cancel: install first' ((Invoke-Setup 'cancel-install' @()) -eq 0)
    Test-Installed 'cancel'
    if ($script:Failures) { exit 1 }
    Set-Content -LiteralPath "$App\LICENSE" -Value 'rollback sentinel' -Encoding ASCII
    Set-Content -LiteralPath "$App\user-note.txt" -Value 'a file of the user' -Encoding ASCII
    $h = Get-Hashes $App
    $h.GetEnumerator() | Sort-Object Name | ForEach-Object { "$($_.Name)=$($_.Value)" } | Set-Content -LiteralPath (Join-Path $Report 'before-cancel.txt') -Encoding UTF8
    Write-Line "Now start $Setup by hand, go to Installing and press Cancel, then run -Phase VerifyCancel."
    exit 0
}
if ($Phase -eq 'VerifyCancel') {
    $before = Get-Content -LiteralPath (Join-Path $Report 'before-cancel.txt')
    $h = Get-Hashes $App
    $after = $h.GetEnumerator() | Where-Object { $_.Name -notmatch '^\\unins' } | Sort-Object Name | ForEach-Object { "$($_.Name)=$($_.Value)" }
    $before = $before | Where-Object { $_ -notmatch '^\\unins' }
    $diff = Compare-Object @($before) @($after)
    Test-Check 'cancel: every earlier file is back, nothing added' (-not $diff) (($diff | ForEach-Object { "$($_.SideIndicator)$($_.InputObject)" }) -join ' ')
    Test-Check 'cancel: LICENSE is the sentinel again' ((Get-Content -LiteralPath "$App\LICENSE" -Raw).Trim() -eq 'rollback sentinel')
    Test-Check 'cancel: the rollback copy in %TEMP% is gone' (-not (Get-ChildItem -LiteralPath $env:TEMP -Filter 'crown-simple-test-rollback-*' -Directory -ErrorAction SilentlyContinue))
    Write-Line "== $script:Failures failure(s)"
    exit [int]($script:Failures -gt 0)
}

$script:CheckStage = 'snapshot-before'
$before = Get-Snapshot
$before.GetEnumerator() | ForEach-Object { "$($_.Key) = $($_.Value)" } | Set-Content -LiteralPath (Join-Path $Report 'snapshot-before.txt') -Encoding UTF8

# 1. Fresh install into the default folder.
$script:CheckStage = 'fresh'
Test-Check 'fresh: no earlier test install' (-not (Test-Path -LiteralPath $App))
if ($script:Failures) { exit 1 }
Test-Check 'fresh: setup exits 0' ((Invoke-Setup 'fresh' @()) -eq 0)
Test-Installed 'fresh'
if ($script:Failures) { exit 1 }

# 2. A folder of something else: refused, left as it was.
$script:CheckStage = 'foreign'
New-Item -ItemType Directory -Path $foreign | Out-Null
Set-Content -LiteralPath "$foreign\keep.txt" -Value 'not the installer''s' -Encoding ASCII
$code = Invoke-Setup 'foreign' @("/DIR=`"$foreign`"")
Test-Check 'foreign folder: refused' ($code -ne 0) "exit $code"
Test-Check 'foreign folder: left as it was' (((Get-ChildItem -LiteralPath $foreign -Force | ForEach-Object Name) -join ',') -eq 'keep.txt')

# 3. Outside %LOCALAPPDATA%\Programs, and a production folder name inside it: refused, nothing created.
$script:CheckStage = 'outside'
$code = Invoke-Setup 'outside' @("/DIR=`"$outside`"")
Test-Check 'outside the user folder: refused' (($code -ne 0) -and -not (Test-Path -LiteralPath $outside)) "exit $code"
$script:CheckStage = 'named-crown'
$hadNamed = Test-Path -LiteralPath $named
$code = Invoke-Setup 'named-crown' @("/DIR=`"$named`"")
Test-Check 'a folder named Crown: refused' (($code -ne 0) -and ((Test-Path -LiteralPath $named) -eq $hadNamed)) "exit $code"

# 4. Update over its own install.
$script:CheckStage = 'update'
Set-Content -LiteralPath "$App\user-note.txt" -Value 'a file of the user' -Encoding ASCII
Test-Check 'update: setup exits 0' ((Invoke-Setup 'update' @()) -eq 0)
Test-Installed 'update'
Test-Check 'update: the user''s file stays' (Test-Path -LiteralPath "$App\user-note.txt")
Test-Check 'update: no rollback copy left in %TEMP%' (-not (Get-ChildItem -LiteralPath $env:TEMP -Filter 'crown-simple-test-rollback-*' -Directory -ErrorAction SilentlyContinue))

if ($WithRunningApp) {
    if ($script:Failures) { exit 1 }
    $script:CheckStage = 'running-start'
    Assert-NoLibrary

    # 5. A silent update must replace the running owner and all of its children.
    $original = Start-Owner $App
    $old = @(Get-CrownProcesses $App | ForEach-Object ProcessId)
    Write-Line "      running before: $($old -join ',')"
    Test-Check 'running: the coordinator started' ($old -contains $original.Id)
    $script:CheckStage = 'running-update'
    Test-Check 'running: update exits 0' ((Invoke-Setup 'update-running' @()) -eq 0)
    $restarted = Wait-Owner $App
    $new = @(Get-CrownProcesses $App | ForEach-Object ProcessId)
    Write-Line "      running after: $($new -join ',')"
    Test-Check 'running: the old processes are gone' ($original.HasExited -and -not ($old | Where-Object { $new -contains $_ }))
    Test-Check 'running: the coordinator runs again' ($new -contains $restarted.Id -and $restarted.Id -ne $original.Id)
    Test-OwnerExit $App $restarted @('-quit')

    # A supported command must reject both an invalid PID and a live non-owner.
    $script:CheckStage = 'quit-owner'
    $own = Start-Owner $App
    foreach ($wrongId in 0, $PID) {
        Invoke-CrownCommand $App @('--quit-owner', "$wrongId") 1
        Test-OwnerAlive "wrong PID $wrongId" $App $own
    }
    Test-OwnerExit $App $own @('--quit-owner', "$($own.Id)")

    # 6. Only one folder at a time can own the shared VM library. Use the
    # installed binary against the actual owner in each other folder.
    $script:CheckStage = 'other-install'
    foreach ($where in 'sibling','nested') {
        $other = if ($where -eq 'nested') { Join-Path $App 'other-install' } else { $sibling }
        New-Item -ItemType Directory -Path $other | Out-Null
        Copy-Item -LiteralPath "$App\Crown.exe", "$App\CrownUI.exe", "$App\ThroneCore.exe" -Destination $other
        if (Test-Path -LiteralPath "$App\libcronet.dll" -PathType Leaf) {
            Copy-Item -LiteralPath "$App\libcronet.dll" -Destination $other
        }
        $p = Start-Owner $other
        Invoke-CrownCommand $App @('--quit-owner', "$($p.Id)") 1
        Test-OwnerAlive "$where folder: foreign quit refused" $other $p
        Test-Check "$where folder: update exits 0" ((Invoke-Setup "update-$where-running" @()) -eq 0)
        Test-OwnerAlive "$where folder: update" $other $p
        Test-OwnerExit $other $p @('-quit')
    }
    $script:CheckStage = 'library-hash'
    if (Get-CrownProcesses) { throw 'Cannot hash an active library.' }
    $libraryHash = (Get-FileHash -LiteralPath $Database -Algorithm SHA256).Hash
    Write-Line "      library.sqlite SHA256 before uninstall $libraryHash"
}

# 7. Uninstall: the installed files go, the user's file and the coordinator's data stay.
$script:CheckStage = 'uninstall'
Test-Check 'uninstall: exits 0' ((Invoke-Uninstall 'uninstall') -eq 0)
Test-Check 'uninstall: programs removed' (-not (Test-Path "$App\Crown.exe") -and -not (Test-Path "$App\CrownUI.exe") -and -not (Test-Path "$App\ThroneCore.exe") -and -not (Test-Path "$App\.crown-simple-test-install"))
Test-Check 'uninstall: the user''s file stays' (Test-Path -LiteralPath "$App\user-note.txt")
Test-Check 'uninstall: uninstall entry removed' (-not (Test-Path $UninstallKey))
Test-Check 'uninstall: Start menu entry removed' (-not (Get-Shortcut))
if ($WithRunningApp) {
    $remainingHash = if (Test-Path -LiteralPath $Database -PathType Leaf) {
        (Get-FileHash -LiteralPath $Database -Algorithm SHA256).Hash
    }
    Write-Line "      library.sqlite SHA256 after uninstall $remainingHash"
    Test-Check 'uninstall: library.sqlite retained byte for byte' ($libraryHash -and $remainingHash -eq $libraryHash)
}
Test-Check 'uninstall: the foreign folder stays' (Test-Path -LiteralPath "$foreign\keep.txt")

$script:CheckStage = 'snapshot-after'
$after = Get-Snapshot
$after.GetEnumerator() | ForEach-Object { "$($_.Key) = $($_.Value)" } | Set-Content -LiteralPath (Join-Path $Report 'snapshot-after.txt') -Encoding UTF8
Compare-Snapshot $before $after

Write-Line "== $script:Failures failure(s)"
exit [int]($script:Failures -gt 0)
