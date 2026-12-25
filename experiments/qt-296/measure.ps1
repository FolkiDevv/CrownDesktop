# Run in the interactive desktop of the Windows farm VM, never on a developer PC.
param([Parameter(Mandatory)][string]$Run, [switch]$Probe, [int]$Repeats = 3, [switch]$Transitions)
$ErrorActionPreference = 'Stop'
if ($env:USERNAME -ne 'farm' -or $Run -notmatch '^[a-zA-Z0-9]+$' -or !(Get-Process -Id $PID).SessionId) {
    throw 'Use the interactive desktop of the farm VM'
}
$base = "$PSScriptRoot\$Run"
New-Item -ItemType Directory -Path "$base\evidence" | Out-Null
Start-Transcript -Path "$base\progress.txt" | Out-Null
Set-Location $base
$app = "$PSScriptRoot\app"
if ($Probe) {
    $Repeats = 1
    $app = "$base\probe"
    Copy-Item "$PSScriptRoot\app" $app -Recurse
    Copy-Item "$PSScriptRoot\probe\ThroneCore.exe" "$app\ThroneCore.exe" -Force
    $env:CROWN_QT296_STAND = "$base\requests"
    if ($Transitions) { $env:CROWN_QT296_DELAY = '1' }
    New-Item -ItemType Directory $env:CROWN_QT296_STAND | Out-Null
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

function Get-ProcessTree([int]$RootId) {
    $all = Get-CimInstance Win32_Process -Property ProcessId,ParentProcessId
    $ids = @($RootId)
    do {
        $children = @($all | Where-Object { $_.ParentProcessId -in $ids -and $_.ProcessId -notin $ids })
        foreach ($child in $children) { $ids += $child.ProcessId }
    } while ($children.Count)
    Get-Process -Id $ids
}

function Invoke-StandRequest([string]$Target) {
    $response = curl.exe -s --max-time 1 --noproxy localhost --proxy http://127.0.0.1:12080 "http://$Target`:19090/qt296"
    return ($LASTEXITCODE -eq 0 -and $response -eq 'qt296')
}

# Only answer on loopback. Forward the documentation address through Shadowsocks to this endpoint.
$origin = Start-Job {
    $server = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,19090)
    $server.Start()
    try {
        while ($true) {
            if (!$server.Pending()) {
                Start-Sleep -Milliseconds 10
                continue
            }
            $client = $server.AcceptTcpClient()
            try {
                $stream = $client.GetStream()
                $stream.ReadTimeout = 2000
                $reader = [IO.StreamReader]::new($stream)
                while ($reader.ReadLine()) {}
                $response = [Text.Encoding]::ASCII.GetBytes("HTTP/1.1 200 OK`r`nContent-Length: 5`r`nConnection: close`r`n`r`nqt296")
                $stream.Write($response,0,$response.Length)
            } finally { $client.Close() }
        }
    } finally { $server.Stop() }
}
$cfg = Get-Content -Raw "$PSScriptRoot\test-server.json" | ConvertFrom-Json
$cfg.log.output = "$base\stand.log"
$cfg.outbounds[0].PSObject.Properties.Remove('bind_interface')
$cfg.PSObject.Properties.Remove('dns')
$cfg.route = @{rules=@(
    @{ip_cidr=@('192.0.2.10/32');action='route';outbound='direct';override_address='127.0.0.1'},
    @{action='reject'}
)}
$cfg | ConvertTo-Json -Depth 10 | Set-Content -Encoding ASCII "$base\server.json"
$box = "$PSScriptRoot\stand\sing-box.exe"
& $box check -c "$base\server.json"
if ($LASTEXITCODE) { throw 'stand configuration error' }
$server = Start-Process $box -ArgumentList "run -c $base\server.json" -WindowStyle Hidden -PassThru
try {
    $deadline = (Get-Date).AddSeconds(45)
    do {
        Start-Sleep -Milliseconds 250
        $ready = curl.exe -s --max-time 1 --noproxy '*' http://127.0.0.1:19090/qt296
    } until ($ready -eq 'qt296' -or (Get-Date) -gt $deadline)
    if ($ready -ne 'qt296' -or $server.HasExited -or $origin.State -ne 'Running') { throw 'stand unavailable' }
    $platform = Get-CimInstance Win32_OperatingSystem
    $info = [ordered]@{
        os = $platform.Caption; version = $platform.Version; cpus = [Environment]::ProcessorCount
        bytes = (Get-ChildItem $app -Recurse -File | Measure-Object -Property Length -Sum).Sum
        probe = $Probe.IsPresent
    }
    $info | ConvertTo-Json | Set-Content -Encoding UTF8 "$base\evidence\platform.json"
    for ($i=1; $i -le $Repeats; $i++) {
        $work = "$base\trial$i"
        Copy-Item "$PSScriptRoot\input\stand" $work -Recurse
        $offset = @(Get-Content "$base\stand.log").Count
        $result = [ordered]@{windowMs=$null; trayWindowMs=$null; requestMs=$null}
        $clock = [Diagnostics.Stopwatch]::StartNew()
        $crown = Start-Process "$app\Crown.exe" -WorkingDirectory $app -ArgumentList "-appdata $work" -PassThru
        try {
            if ($Probe -and $Transitions) {
                & "$PSScriptRoot\transitions.ps1" $crown "$base\evidence"
                continue
            }
            while ($clock.Elapsed.TotalSeconds -lt 90) {
                $crown.Refresh()
                if ($crown.HasExited) { throw "Crown exited $($crown.ExitCode)" }
                if (!$result.windowMs -and $crown.MainWindowHandle -ne 0) { $result.windowMs = $clock.ElapsedMilliseconds }
                if (!$result.trayWindowMs -and ([QtWindows]::Classes($crown.Id) -match 'Tray')) {
                    $result.trayWindowMs = $clock.ElapsedMilliseconds
                }
                if (!$result.requestMs -and (Invoke-StandRequest '192.0.2.10')) {
                    $result.requestMs = $clock.ElapsedMilliseconds
                }
                if ($result.windowMs -and $result.requestMs -and ($result.trayWindowMs -or $clock.Elapsed.TotalSeconds -gt 5)) { break }
                Start-Sleep -Milliseconds 50
            }
            $result.classes = [QtWindows]::Classes($crown.Id)
            $result.direct = Invoke-StandRequest '127.0.0.1'
            $result.blocked = !(Invoke-StandRequest '192.0.2.11')
            $incoming = @(Get-Content "$base\stand.log" | Select-Object -Skip $offset) -match 'inbound connection to'
            $result.serverSawProxy = [bool]($incoming -match '192\.0\.2\.10:19090')
            $result.serverSawOther = [bool]($incoming -match '(192\.0\.2\.11|127\.0\.0\.1):19090')
            $result | ConvertTo-Json
            if ($result.windowMs) { $null = $crown.CloseMainWindow() }
            Start-Sleep 2
            $crown.Refresh()
            $result.hidden = !$crown.HasExited -and $crown.MainWindowHandle -eq 0
            if ($result.hidden) {
                $start = @(Get-ProcessTree $crown.Id)
                $cpu = ($start | Measure-Object -Property CPU -Sum).Sum
                $timer = [Diagnostics.Stopwatch]::StartNew()
                Start-Sleep 10
                $end = @(Get-ProcessTree $crown.Id)
                $result.interval = $timer.Elapsed.TotalSeconds
                $result.stableTree = !(Compare-Object $start.Id $end.Id)
                $result.processes = $end.ProcessName
                $result.workingSet = ($end | Measure-Object -Property WorkingSet64 -Sum).Sum
                $result.cpuSeconds = ($end | Measure-Object -Property CPU -Sum).Sum - $cpu
                if ($Probe) {
                    $prepare = Get-ChildItem "$base\requests\prepare-*.json" | Sort-Object CreationTime | Select-Object -First 1
                    $start = Get-ChildItem "$base\requests\start-*.json" | Sort-Object CreationTime | Select-Object -First 1
                    $params = Get-Content -Raw -Encoding UTF8 $prepare.FullName | ConvertFrom-Json
                    if ($params.auto_memory) { throw 'unexpected non-empty auto memory' }
                    $params | ConvertTo-Json -Depth 40 | Set-Content -Encoding UTF8 "$base\evidence\prepare.json"
                    $request = Get-Content -Raw -Encoding UTF8 $start.FullName | ConvertFrom-Json
                    $config = $request.core_config | ConvertFrom-Json
                    foreach ($service in $config.services) {
                        if ($service.type -eq 'api' -and $service.secret) { $service.secret = '<volatile>' }
                    }
                    $request.core_config = $config
                    $request | ConvertTo-Json -Depth 40 | Set-Content -Encoding UTF8 "$base\evidence\start.json"
                    $core = $end | Where-Object ProcessName -eq 'ThroneCore'
                    Stop-Process -Id $core.Id -Force
                    $result.afterKill = Invoke-StandRequest '192.0.2.10'
                    $recovery = [Diagnostics.Stopwatch]::StartNew()
                    do {
                        Start-Sleep -Milliseconds 200
                        $ok = Invoke-StandRequest '192.0.2.10'
                    } until ($ok -or $recovery.Elapsed.TotalSeconds -gt 15)
                    if ($ok) { $result.recoveryMs = $recovery.ElapsedMilliseconds }
                }
            }
            $result | ConvertTo-Json | Set-Content -Encoding UTF8 "$base\evidence\trial$i.json"
            if (!$result.requestMs -or !$result.direct -or !$result.blocked -or !$result.serverSawProxy -or $result.serverSawOther) {
                throw 'unexpected routing decision'
            }
            if (!$result.windowMs -or !$result.trayWindowMs -or !$result.hidden -or !$result.stableTree) {
                throw 'window, tray or stable process tree not observed'
            }
            if ($Probe -and ($result.afterKill -or !$result.recoveryMs)) { throw 'unexpected core recovery' }
        } finally {
            if (!$crown.HasExited) {
                $tree = @(Get-ProcessTree $crown.Id)
                $tree | Stop-Process -Force -ErrorAction SilentlyContinue
            }
            Start-Sleep -Seconds 1
        }
    }
} finally {
    if (!$server.HasExited) { $server.Kill() }
    Stop-Job $origin
    Stop-Transcript
}
