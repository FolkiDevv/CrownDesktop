# Only in a fresh Windows farm VM, never on a developer PC. Beside this script: app\Crown.exe (the Qt build of
# #296), crown-storage-lab.exe and input\<case>\config from experiments/qt-296/fixtures.py.
param([Parameter(Mandatory)][string]$Run, [switch]$FarmVM, [switch]$Desktop)
$ErrorActionPreference = 'Stop'
if ($env:USERNAME -ne 'farm' -or $Run -notmatch '^[a-zA-Z0-9]+$') {
    throw 'Run this script on a fresh Windows farm VM'
}
Set-Location -LiteralPath $PSScriptRoot
$scratch = "$PSScriptRoot\$Run"
$logPath = "$PSScriptRoot\$Run.log"
$completePath = "$PSScriptRoot\$Run.complete"
if (-not $Desktop) {
    if (-not $FarmVM) { throw 'Use -FarmVM only inside a fresh Windows farm VM' }
    if ((Test-Path -LiteralPath $scratch) -or (Test-Path -LiteralPath $logPath)) { throw 'Use a new -Run name' }
    # Qt needs the interactive desktop: the same script runs again there as a scheduled task.
    $task = 'storage299-' + [guid]::NewGuid().ToString('N')
    $action = New-ScheduledTaskAction -Execute powershell.exe -Argument ('-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $PSCommandPath + '" -Run ' + $Run + ' -Desktop')
    $principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType Interactive -RunLevel Limited
    Register-ScheduledTask -TaskName $task -Principal $principal -Action $action | Out-Null
    try {
        Start-ScheduledTask -TaskName $task
        for ($i=0; $i -lt 1200; $i++) {
            Start-Sleep -Seconds 1
            if (Test-Path -LiteralPath $completePath) { break }
        }
        if (Test-Path -LiteralPath $logPath) { Get-Content -LiteralPath $logPath }
        if (-not (Test-Path -LiteralPath $completePath) -or (Get-Content -LiteralPath $completePath) -ne 'pass') { throw 'handover run failed' }
    } finally {
        Unregister-ScheduledTask -TaskName $task -Confirm:$false
    }
    exit 0
}

Add-Type @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
public static class QtWindows {
    delegate bool Callback(IntPtr window, IntPtr param);
    [DllImport("user32.dll")] static extern bool EnumWindows(Callback callback, IntPtr param);
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr window, out int pid);
    [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetClassName(IntPtr window, StringBuilder value, int size);
    public static string[] Classes(int pid) {
        var classes = new HashSet<string>();
        EnumWindows((window, param) => {
            int id;
            GetWindowThreadProcessId(window, out id);
            if (pid == id) {
                var value = new StringBuilder(256);
                GetClassName(window, value, 256);
                classes.Add(value.ToString());
            }
            return true;
        }, IntPtr.Zero);
        return new List<string>(classes).ToArray();
    }
}
'@

$lab = "$PSScriptRoot\crown-storage-lab.exe"
$app = "$PSScriptRoot\app"
$evidence = "$scratch\evidence"

function Write-Evidence([string]$Line) {
    Add-Content -LiteralPath $logPath -Value $Line -Encoding UTF8
}
# The lab prints verdicts, ids and hash prefixes only; its exit code is the result.
function Invoke-Lab([int]$Expect, [string[]]$Arguments) {
    $output = & $lab @Arguments
    $code = $LASTEXITCODE
    foreach ($line in @($output)) { Write-Evidence "  $line" }
    if ($code -ne $Expect) { throw "lab $($Arguments[0]) exit $code, expected $Expect" }
}
function Start-Qt([string]$AppData, [string]$Extra) {
    $p = Start-Process -FilePath "$app\Crown.exe" -WorkingDirectory $app -ArgumentList "-appdata `"$AppData`" $Extra" -PassThru
    $null = $p.Handle  # keeps ExitCode readable after the exit
    $p
}
function Stop-Qt($Process) {
    # The Qt process holds the lock. Parent PIDs can be reused on a long-lived
    # VM, so never stop other programs just because a PID appears in their ancestry.
    if (-not $Process.HasExited) {
        $children = Get-CimInstance Win32_Process -Filter "ParentProcessId=$($Process.Id) AND Name='ThroneCore.exe'"
        foreach ($child in $children) {
            $core = Get-Process -Id $child.ProcessId -ErrorAction SilentlyContinue
            if ($core -and $core.Path -eq "$app\ThroneCore.exe" -and $core.StartTime -ge $Process.StartTime) {
                $null = $core.Handle
                if (-not $core.HasExited) { $core.Kill() }
            }
        }
        if (-not $Process.HasExited) { $Process.Kill() }
    }
    if (-not $Process.WaitForExit(30000)) { throw 'Qt did not stop' }
}
# Qt took its lock and finished starting: Go is refused with owner mode "gui", and the tray window exists.
function Wait-QtOwner($Process, [string]$AppData) {
    $deadline = (Get-Date).AddSeconds(90)
    do {
        Start-Sleep -Milliseconds 250
        if ($Process.HasExited) { throw "Qt exited $($Process.ExitCode) instead of taking the directory" }
        $null = & $lab probe -appdata $AppData
        $busy = $LASTEXITCODE -eq 4
        $tray = [QtWindows]::Classes($Process.Id) -match 'Tray'
    } until (($busy -and $tray) -or (Get-Date) -gt $deadline)
    if (-not ($busy -and $tray)) { throw 'Qt did not take the directory' }
    Start-Sleep -Seconds 3
}
function Invoke-Dump([string]$AppData, [string]$Out, [int]$Expect) {
    $p = Start-Qt $AppData "-dump-configs `"$Out`""
    if (-not $p.WaitForExit(60000)) { $p.Kill(); throw 'dump timeout' }
    Write-Evidence "  qt -dump-configs exit $($p.ExitCode)"
    if ($p.ExitCode -ne $Expect) { throw "qt -dump-configs exit $($p.ExitCode), expected $Expect" }
}

function Test-Handover([string]$Case) {
    $dir = "$scratch\$Case"
    $out = "$evidence\$Case"
    Write-Evidence "== ${Case}: first Qt start"
    $qt = Start-Qt $dir '-tray'
    try {
        Wait-QtOwner $qt $dir
        Write-Evidence '  Qt holds the directory; Go probe and Go change are refused'
        Invoke-Lab 4 @('probe', '-appdata', $dir)
        Invoke-Lab 4 @('edit', '-appdata', $dir, '-work', "$scratch\work-$Case-refused", '-out', "$out-edit-refused.json")
    } finally { Stop-Qt $qt }
    Invoke-Lab 0 @('inspect', '-appdata', $dir, '-work', "$scratch\work", '-out', "$out-before.json")

    Write-Evidence "== ${Case}: Go holds the directory, Qt GUI and -dump-configs must stay out"
    $ready = "$scratch\$Case-ready.json"
    $release = "$scratch\$Case-release"
    $hold = Start-Process -FilePath $lab -ArgumentList "hold -appdata `"$dir`" -ready `"$ready`" -release `"$release`" -timeout 10m" -PassThru -WindowStyle Hidden -RedirectStandardOutput "$scratch\$Case-hold.txt"
    $null = $hold.Handle
    try {
        for ($i=0; $i -lt 200 -and -not (Test-Path -LiteralPath $ready); $i++) { Start-Sleep -Milliseconds 100 }
        if (-not (Test-Path -LiteralPath $ready)) { throw 'Go did not take the lock' }
        Invoke-Lab 0 @('inspect', '-appdata', $dir, '-work', "$scratch\work", '-out', "$out-held-before.json")
        $qt = Start-Qt $dir '-tray'
        try {
            # Qt tries a hand-off for 10 s, finds no answer and exits without touching the data.
            if (-not $qt.WaitForExit(60000)) { throw 'Qt GUI kept running while Go held the directory' }
            Write-Evidence "  qt gui exit $($qt.ExitCode) while Go held the lock"
        } finally { Stop-Qt $qt }
        Invoke-Dump $dir "$scratch\$Case-dump-held" 3
        if (Test-Path -LiteralPath "$scratch\$Case-dump-held\manifest.json") { throw 'Qt dumped a held directory' }
        Invoke-Lab 0 @('inspect', '-appdata', $dir, '-work', "$scratch\work", '-out', "$out-held-after.json")
        Invoke-Lab 0 @('compare', '-mode', 'unchanged', '-appdata', $dir, '-before', "$out-held-before.json", '-after', "$out-held-after.json", '-out', "$out-held-result.json")
    } finally {
        Set-Content -LiteralPath $release -Value 'release'
        if (-not $hold.WaitForExit(30000)) { $hold.Kill(); throw 'hold did not release' }
    }
    if ($hold.ExitCode -ne 0) { throw "hold exit $($hold.ExitCode)" }

    Write-Evidence "== ${Case}: Go takes over, changes and hands back"
    Invoke-Lab 0 @('edit', '-appdata', $dir, '-support', 'lab', '-work', "$scratch\work-$Case-edit", '-out', "$out-edit.json")

    Write-Evidence "== ${Case}: Qt reopens the changed data"
    Invoke-Dump $dir "$scratch\$Case-dump" 0
    $qt = Start-Qt $dir '-tray'
    try {
        Wait-QtOwner $qt $dir
        Invoke-Lab 4 @('probe', '-appdata', $dir)
    } finally { Stop-Qt $qt }
    Invoke-Lab 0 @('inspect', '-appdata', $dir, '-work', "$scratch\work", '-dump', "$scratch\$Case-dump", '-out', "$out-after.json")
    Invoke-Lab 0 @('compare', '-mode', 'handover', '-appdata', $dir, '-before', "$out-before.json", '-after', "$out-after.json", '-edit', "$out-edit.json", '-out', "$out-result.json")
}

function Test-Blocked([string]$Case) {
    $dir = "$scratch\$Case"
    $out = "$evidence\$Case"
    Write-Evidence "== ${Case}: a blocked transfer leaves Qt's data as it was"
    $qt = Start-Qt $dir '-tray'
    try { Wait-QtOwner $qt $dir } finally { Stop-Qt $qt }
    Invoke-Lab 0 @('inspect', '-appdata', $dir, '-work', "$scratch\work", '-out', "$out-before.json")
    Invoke-Lab 3 @('edit', '-appdata', $dir, '-support', 'default', '-work', "$scratch\work-$Case-edit", '-out', "$out-edit.json")
    Invoke-Lab 0 @('inspect', '-appdata', $dir, '-work', "$scratch\work", '-out', "$out-after.json")
    Invoke-Lab 0 @('compare', '-mode', 'unchanged', '-appdata', $dir, '-before', "$out-before.json", '-after', "$out-after.json", '-out', "$out-result.json")
}

$result = 'failed'
try {
    if (-not (Get-Process -Id $PID).SessionId) { throw 'Use the interactive desktop of the farm VM' }
    Set-Content -LiteralPath $logPath -Value ([Environment]::OSVersion.VersionString) -Encoding UTF8
    $handover = @('upgrade', 'subscriptions', 'repair')
    Invoke-Lab 0 @('init', '-scratch', $scratch, '-input', "$PSScriptRoot\input", '-cases', (($handover + 'dependencies') -join ','))
    New-Item -ItemType Directory -Path $evidence | Out-Null
    foreach ($case in $handover) { Test-Handover $case }
    Test-Blocked 'dependencies'
    Write-Evidence 'PASS lock exclusion both ways, handover, identity, unknown data, edits, Qt reopen'
    $result = 'pass'
} catch {
    Write-Evidence "FAIL $_"
} finally {
    # Only the lab reports leave the VM: dumps and copies hold the fixtures' credentials.
    if (Test-Path -LiteralPath $evidence) {
        Copy-Item -LiteralPath $logPath -Destination "$evidence\run.log"
        tar.exe -cf "$scratch-evidence.tar" -C $scratch evidence
    }
    Set-Content -LiteralPath $completePath -Value $result
}
