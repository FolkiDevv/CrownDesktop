# Crown: checks the Simple test installer (FolkiDevv/CrownDesktop#309) inside a disposable test VM: a device farm "clean
# Windows 11" lease or one of the Hyper-V test VMs. Never on a workstation: it installs, upgrades, uninstalls and, with
# -WithRunningApp, starts the test coordinator. Run it as the VM's desktop user (HKCU, Start menu, the user's
# %LOCALAPPDATA%). Steps and evidence: docs/design/migration/windows-test-installer.md.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File vm_check.ps1 -Setup <setup.exe> -Report <folder>
#       [-Sums <SHA256SUMS>] [-WithRunningApp] [-Phase All|PrepareCancel|VerifyCancel]
#
# All (default), unattended: what exists before; a fresh silent install; refusals (a folder that is not ours, a folder
# outside %LOCALAPPDATA%\Programs); a silent update; with -WithRunningApp an update while the coordinator runs and while
# a coordinator of another folder runs; a silent uninstall; what exists after, compared with before.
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

$AppGuid = 'AFBDBDDE-602F-4E65-AED6-F66C93E10D00'
$UninstallKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{$AppGuid}_is1"
$Programs = Join-Path $env:LOCALAPPDATA 'Programs'
$App = Join-Path $Programs 'Crown Simple Test'
$Stand = Join-Path $env:LOCALAPPDATA 'crown-simple-stand'
$StartMenu = [Environment]::GetFolderPath('Programs')
$Setup = (Resolve-Path -LiteralPath $Setup).Path
New-Item -ItemType Directory -Force -Path $Report | Out-Null
$Report = (Resolve-Path -LiteralPath $Report).Path
$Log = Join-Path $Report 'report.txt'
$script:Failures = 0

function Write-Line([string]$Text) {
    Add-Content -LiteralPath $Log -Value $Text -Encoding UTF8
    Write-Host $Text
}
function Test-Check([string]$Name, [bool]$Ok, [string]$Detail = '') {
    if ($Ok) { Write-Line "PASS  $Name" } else { $script:Failures++; Write-Line "FAIL  $Name $Detail" }
}
function Invoke-Setup([string]$Name, [string[]]$Arguments) {
    $logFile = Join-Path $Report "$Name.log"
    $all = @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$logFile`"") + $Arguments
    # -Wait would wait for descendants too, including the restarted tray.
    $p = Start-Process -FilePath $Setup -ArgumentList $all -PassThru
    if (-not $p.WaitForExit(120000)) { throw "Setup timeout: $Name" }
    Write-Line "      $Name exit $($p.ExitCode)"
    return $p.ExitCode
}
function Invoke-Uninstall([string]$Name) {
    $u = Get-ChildItem -LiteralPath $App -Filter 'unins*.exe' -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $u) { return -1 }
    $logFile = Join-Path $Report "$Name.log"
    $p = Start-Process -FilePath $u.FullName -ArgumentList @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$logFile`"") -Wait -PassThru
    # The uninstaller runs a copy of itself from %TEMP%: wait until the folder settles.
    for ($i = 0; $i -lt 60 -and (Test-Path -LiteralPath $UninstallKey); $i++) { Start-Sleep -Milliseconds 500 }
    Write-Line "      $Name exit $($p.ExitCode)"
    return $p.ExitCode
}
# The Start menu entry, "Crown Simple (test)" or its translation, whichever language Setup chose.
function Get-Shortcut {
    Get-ChildItem -LiteralPath $StartMenu -Filter 'Crown Simple (*).lnk' -ErrorAction SilentlyContinue
}
function Get-Ours {
    Get-CimInstance Win32_Process -Filter "Name='Crown.exe' OR Name='CrownUI.exe' OR Name='ThroneCore.exe'" |
        Where-Object { $_.ExecutablePath -and [IO.Path]::GetDirectoryName($_.ExecutablePath) -ieq $App }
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

Write-Line "== vm_check.ps1 $Phase $(Get-Date -Format s) on $env:COMPUTERNAME as $env:USERNAME"
Write-Line "   setup $Setup sha256 $((Get-FileHash -LiteralPath $Setup -Algorithm SHA256).Hash)"
Write-Line "   elevated: $(([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator))"

if ($Phase -eq 'PrepareCancel') {
    # An installed test build whose LICENSE says "rollback sentinel": an update replaces it, so after a cancelled update
    # it must say so again, and the sums of the programs must be the earlier ones.
    if (-not (Test-Path "$App\Crown.exe")) { Test-Check 'cancel: install first' ((Invoke-Setup 'cancel-install' @()) -eq 0) }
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

$before = Get-Snapshot
$before.GetEnumerator() | ForEach-Object { "$($_.Key) = $($_.Value)" } | Set-Content -LiteralPath (Join-Path $Report 'snapshot-before.txt') -Encoding UTF8
$standBefore = Test-Path -LiteralPath $Stand

# 1. Fresh install into the default folder.
Test-Check 'fresh: no earlier test install' (-not (Test-Path -LiteralPath $App))
Test-Check 'fresh: setup exits 0' ((Invoke-Setup 'fresh' @()) -eq 0)
Test-Installed 'fresh'

# 2. A folder of something else: refused, left as it was.
$foreign = Join-Path $Programs 'Crown Simple Foreign'
New-Item -ItemType Directory -Force -Path $foreign | Out-Null
Set-Content -LiteralPath "$foreign\keep.txt" -Value 'not the installer''s' -Encoding ASCII
$code = Invoke-Setup 'foreign' @("/DIR=`"$foreign`"")
Test-Check 'foreign folder: refused' ($code -ne 0) "exit $code"
Test-Check 'foreign folder: left as it was' (((Get-ChildItem -LiteralPath $foreign -Force | ForEach-Object Name) -join ',') -eq 'keep.txt')

# 3. Outside %LOCALAPPDATA%\Programs, and a production folder name inside it: refused, nothing created.
$outside = Join-Path $env:PUBLIC 'Crown Simple Outside'
$code = Invoke-Setup 'outside' @("/DIR=`"$outside`"")
Test-Check 'outside the user folder: refused' (($code -ne 0) -and -not (Test-Path -LiteralPath $outside)) "exit $code"
$named = Join-Path $Programs 'Crown'
$hadNamed = Test-Path -LiteralPath $named
$code = Invoke-Setup 'named-crown' @("/DIR=`"$named`"")
Test-Check 'a folder named Crown: refused' (($code -ne 0) -and ((Test-Path -LiteralPath $named) -eq $hadNamed)) "exit $code"

# 4. Update over its own install.
Set-Content -LiteralPath "$App\user-note.txt" -Value 'a file of the user' -Encoding ASCII
Test-Check 'update: setup exits 0' ((Invoke-Setup 'update' @()) -eq 0)
Test-Installed 'update'
Test-Check 'update: the user''s file stays' (Test-Path -LiteralPath "$App\user-note.txt")
Test-Check 'update: no rollback copy left in %TEMP%' (-not (Get-ChildItem -LiteralPath $env:TEMP -Filter 'crown-simple-test-rollback-*' -Directory -ErrorAction SilentlyContinue))

if ($WithRunningApp) {
    # 5. Update while the coordinator of this install runs: it is asked to quit and started again in the tray.
    Start-Process -FilePath "$App\Crown.exe" -ArgumentList '-tray' -WorkingDirectory $App | Out-Null
    Start-Sleep -Seconds 8
    $old = @(Get-Ours | ForEach-Object ProcessId)
    Write-Line "      running before: $($old -join ',')"
    Test-Check 'running: the coordinator started' ($old.Count -gt 0)
    Test-Check 'running: update exits 0' ((Invoke-Setup 'update-running' @()) -eq 0)
    Start-Sleep -Seconds 8
    $new = @(Get-Ours | ForEach-Object ProcessId)
    Write-Line "      running after: $($new -join ',')"
    Test-Check 'running: the old processes are gone' (-not ($old | Where-Object { $new -contains $_ }))
    Test-Check 'running: the coordinator runs again' ($new.Count -gt 0)
    Start-Process -FilePath "$App\Crown.exe" -ArgumentList '-quit' -WorkingDirectory $App -Wait | Out-Null
    Start-Sleep -Seconds 5
    Test-Check 'running: -quit stops all of it' (-not (Get-Ours))

    # 6. A coordinator of another folder owns the stand: the update leaves it alone.
    foreach ($where in 'sibling','nested') {
        $parent = if ($where -eq 'nested') { $App } else { $Report }
        $other = Join-Path $parent 'other-install'
        New-Item -ItemType Directory -Path $other | Out-Null
        Copy-Item -Path "$App\Crown.exe", "$App\CrownUI.exe", "$App\ThroneCore.exe", "$App\libcronet.dll" -Destination $other
        $p = Start-Process -FilePath "$other\Crown.exe" -ArgumentList '-tray' -WorkingDirectory $other -PassThru
        Start-Sleep -Seconds 8
        Test-Check "$where folder: update exits 0" ((Invoke-Setup "update-$where-running" @()) -eq 0)
        Test-Check "$where folder: its coordinator still runs" (-not $p.HasExited)
        Start-Process -FilePath "$other\Crown.exe" -ArgumentList '-quit' -WorkingDirectory $other -Wait | Out-Null
        Start-Sleep -Seconds 5
        Test-Check "$where folder: its own -quit works" ($p.WaitForExit(10000))
    }
}

# 7. Uninstall: the installed files go, the user's file and the coordinator's data stay.
Test-Check 'uninstall: exits 0' ((Invoke-Uninstall 'uninstall') -eq 0)
Test-Check 'uninstall: programs removed' (-not (Test-Path "$App\Crown.exe") -and -not (Test-Path "$App\ThroneCore.exe") -and -not (Test-Path "$App\.crown-simple-test-install"))
Test-Check 'uninstall: the user''s file stays' (Test-Path -LiteralPath "$App\user-note.txt")
Test-Check 'uninstall: uninstall entry removed' (-not (Test-Path $UninstallKey))
Test-Check 'uninstall: Start menu entry removed' (-not (Get-Shortcut))
if ($standBefore -or $WithRunningApp) {
    Test-Check 'uninstall: the coordinator''s data stays' (Test-Path -LiteralPath $Stand)
}
Test-Check 'uninstall: the foreign folder stays' (Test-Path -LiteralPath "$foreign\keep.txt")

$after = Get-Snapshot
$after.GetEnumerator() | ForEach-Object { "$($_.Key) = $($_.Value)" } | Set-Content -LiteralPath (Join-Path $Report 'snapshot-after.txt') -Encoding UTF8
Compare-Snapshot $before $after

Write-Line "== $script:Failures failure(s)"
exit [int]($script:Failures -gt 0)
