# Windows farm only. Use the existing synthetic stand, after confirming
# the first server and connecting in the Simple window.
param([switch]$FarmVM)
$ErrorActionPreference = 'Stop'
if (!$FarmVM -or $env:USERNAME -ne 'farm' -or !(Get-Process -Id $PID).SessionId) {
    throw 'Use an interactive Windows farm trial only'
}
Set-Location -LiteralPath $PSScriptRoot
$log = Join-Path $PWD 'compare.log'
$dir = Join-Path $PWD 'mirror-qt'
$app = Join-Path $PWD 'lab\app'
if ((Test-Path -LiteralPath $dir) -or (Test-Path -LiteralPath $log)) { throw 'Use a fresh trial' }

function Test-ProxiedRequest([int]$Port) {
    $offset = @(Get-Content -LiteralPath server.log).Count
    $until = (Get-Date).AddSeconds(90)
    do {
        $message = curl.exe -s --max-time 2 --noproxy nonexistent --proxy "http://127.0.0.1:$Port" -o NUL -w '%{http_code} %{size_download}' http://127.0.0.1:18080/sub
        if (!$LASTEXITCODE -and $message -match '^200 [1-9]\d{2,}$') { break }
        Start-Sleep -Milliseconds 250
    } until ((Get-Date) -ge $until)
    if ($LASTEXITCODE -or $message -notmatch '^200 [1-9]\d{2,}$') { throw "No HTTP 200 on $Port" }
    Start-Sleep -Milliseconds 500
    $hit = Get-Content -LiteralPath server.log | Select-Object -Skip $offset |
        Select-String -SimpleMatch 'inbound/shadowsocks[ss-0]: inbound connection to 127.0.0.1:18080'
    if (!$hit) { throw "No proof of ss-0 on $Port" }
    Add-Content $log "port=$Port http_bytes=$message path=ss-0"
    $message
}

try {
    if (Get-NetTCPConnection -LocalPort 12080 -State Listen -ErrorAction SilentlyContinue) { throw 'The Qt port is occupied' }
    & .\stand\python.exe -I .\mirror.py
    if ($LASTEXITCODE) { throw 'Fixture mismatch' }
    $simple = Test-ProxiedRequest 2081
    & .\Crown.exe -quit
    if ($LASTEXITCODE) { throw 'No acknowledgement from Simple' }
    for ($i=0; $i -lt 50; $i++) {
        $live = Get-Process -Name Crown,CrownUI,ThroneCore -ErrorAction SilentlyContinue | Where-Object { $_.Path -in @("$PWD\Crown.exe","$PWD\CrownUI.exe","$PWD\ThroneCore.exe") }
        if (!$live) { break }
        Start-Sleep -Milliseconds 200
    }
    if ($live -or (Get-NetTCPConnection -LocalPort 2081 -State Listen -ErrorAction SilentlyContinue)) { throw 'Simple still running' }
    $qt = Start-Process -FilePath "$app\Crown.exe" -WorkingDirectory $app -ArgumentList "-appdata `"$dir`" -tray" -PassThru
    try {
        $classic = Test-ProxiedRequest 12080
        if ($simple -ne $classic) { throw 'Different response sizes' }
        Add-Content $log 'PASS same server, request, status and byte count'
    } finally {
        if (!$qt.HasExited) { Stop-Process -Id $qt.Id -Force -ErrorAction SilentlyContinue }
    }
} catch {
    Add-Content $log "FAIL $_"
    throw
} finally {
    Set-Content compare.done 'done'
}
