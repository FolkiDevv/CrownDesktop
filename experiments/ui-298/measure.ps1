# Run on a disposable, signed-in Windows device-farm desktop.
# Place the binaries, app/ and input/subscriptions/ from #296 beside this script.
$ErrorActionPreference = 'Stop'
if ($env:USERNAME -ne 'farm' -or !(Get-Process -Id $PID).SessionId) { throw 'Use an interactive farm desktop' }
Set-Location $PSScriptRoot
$results = (New-Item -ItemType Directory -Path "run-$PID").FullName
Start-Transcript -Path "$results\series.txt" | Out-Null
Add-Type @"
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
public static class LabWindows {
    delegate bool Callback(IntPtr window, IntPtr param);
    [StructLayout(LayoutKind.Sequential)] struct Rect { public int Left,Top,Right,Bottom; }
    [DllImport("user32.dll")] static extern bool EnumWindows(Callback callback, IntPtr param);
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr window, out int pid);
    [DllImport("user32.dll",CharSet=CharSet.Unicode)] static extern int GetWindowText(IntPtr hwnd,StringBuilder s,int n);
    [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll")] static extern bool GetWindowRect(IntPtr hwnd, out Rect r);
    [DllImport("user32.dll")] static extern bool PostMessage(IntPtr hwnd,uint msg,IntPtr wp,IntPtr lp);
    public static IntPtr Find(int pid) {
        IntPtr found=IntPtr.Zero;
        EnumWindows((hwnd,param)=>{
            int id; Rect r;
            GetWindowThreadProcessId(hwnd,out id);
            if(id!=pid || !IsWindowVisible(hwnd) || !GetWindowRect(hwnd,out r) ||
                r.Right-r.Left<300 || r.Bottom-r.Top<200) return true;
            var text=new StringBuilder(256);
            GetWindowText(hwnd,text,256);
            if(text.ToString().IndexOf("Crown",StringComparison.OrdinalIgnoreCase)<0) return true;
            found=hwnd;
            return false;
        },IntPtr.Zero);
        return found;
    }
    public static void Close(int pid) {
        var hwnd=Find(pid);
        if (hwnd!=IntPtr.Zero) PostMessage(hwnd,0x10,IntPtr.Zero,IntPtr.Zero);
    }
}
"@
$names = @('iced','slint','gpui','qt')
function Start-Candidate($name, $tag, $script) {
    $env:CROWN_LAB_LOG = "$results\$name-$tag.log"
    $env:CROWN_LAB_SCRIPT = $script
    if ($name -eq "qt") {
        $path = "$results\qt-$tag"
        Copy-Item input\subscriptions $path -Recurse
        $exe = "$PSScriptRoot\app\Crown.exe"
        $arguments = "-appdata $path"
    } else {
        $exe = "$PSScriptRoot\crown-$name.exe"
        $arguments = "--en"
    }
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $proc = Start-Process $exe -WorkingDirectory (Split-Path $exe) -ArgumentList $arguments -PassThru
    do {
        $proc.Refresh()
        if ($proc.HasExited) { break }
        if ([LabWindows]::Find($proc.Id) -ne 0) { break }
        Start-Sleep -Milliseconds 5
    } while ($clock.Elapsed.TotalSeconds -lt 25)
    $clock.Stop()
    $opened = !$proc.HasExited -and [LabWindows]::Find($proc.Id) -ne 0
    [pscustomobject]@{proc=$proc; opened=$opened; ms=$clock.Elapsed.TotalMilliseconds}
}
function Stop-Candidate($p) {
    if (!$p.HasExited) { taskkill.exe /PID $p.Id /T /F | Out-Null }
    $null = $p.WaitForExit(3000)
}
function Get-Sample($p) {
    $p.Refresh()
    $children = @(Get-CimInstance Win32_Process -Filter "ParentProcessId=$($p.Id)" |
        ForEach-Object {Get-Process -Id $_.ProcessId -ErrorAction SilentlyContinue})
    $tree = @($p) + $children
    [pscustomobject]@{
        ids=($tree.Id -join ','); cpu=($tree | Measure-Object CPU -Sum).Sum
        bytes=($tree | Measure-Object WorkingSet64 -Sum).Sum; main=$p.WorkingSet64
        hidden=(!$p.HasExited -and [LabWindows]::Find($p.Id) -eq 0)
    }
}
$running = @{}
try {
    Get-CimInstance Win32_OperatingSystem | Select-Object Caption, Version
    Get-CimInstance Win32_VideoController | Select-Object Name
    foreach ($name in $names) {
        for ($i=1; $i -le 10; $i++) {
            $r = Start-Candidate $name $i '40000:quit'
            $p = $r.proc
            try {
                if (!$r.opened) { Write-Output "FAIL $name $i $($p.ExitCode)"; break }
                Start-Sleep -Milliseconds 450
                $p.Refresh()
                Write-Output ("OPEN {0} {1} {2:F1} {3}" -f $name,$i,$r.ms,$p.WorkingSet64)
            } finally { Stop-Candidate $p }
            Start-Sleep -Milliseconds 300
        }
    }
    foreach ($name in $names) {
        $r = Start-Candidate $name 'idle' '500000:quit'
        if (!$r.opened) { Stop-Candidate $r.proc; continue }
        $running[$name] = $r.proc
        Start-Sleep -Milliseconds 1600
        [LabWindows]::Close($r.proc.Id)
    }
    Start-Sleep -Seconds 3
    $samples = @{}
    foreach ($name in $names) {
        $p = $running[$name]
        if (!$p -or $p.HasExited) { Write-Output "EXIT $name"; continue }
        $samples[$name] = Get-Sample $p
        Write-Output "START $name $($samples[$name] | ConvertTo-Json -Compress)"
    }
    Start-Sleep -Seconds 300
    foreach ($name in $samples.Keys) {
        $p = $running[$name]
        if ($p.HasExited) { Write-Output "EXIT $name"; continue }
        $end = Get-Sample $p
        Write-Output "END $name $($end | ConvertTo-Json -Compress)"
    }
} finally {
    foreach ($p in $running.Values) { Stop-Candidate $p }
    Stop-Transcript
}
