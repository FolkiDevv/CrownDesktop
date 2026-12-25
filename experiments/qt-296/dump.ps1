# Only for a disposable Windows device-farm lease with the synthetic inputs.
param([Parameter(Mandatory)][string]$Run)
$ErrorActionPreference = 'Stop'
if ($env:USERNAME -ne 'farm' -or $Run -notmatch '^[a-zA-Z0-9]+$') {
    throw 'Run this script on a fresh Windows farm VM'
}
$root = "$PSScriptRoot\$Run"
New-Item -ItemType Directory -Path $root | Out-Null
foreach ($pass in 'a','b') {
    foreach ($case in Get-ChildItem "$PSScriptRoot\input" -Directory) {
        $work = "$root\work-$pass-$($case.Name)"
        Copy-Item -LiteralPath $case.FullName -Destination $work -Recurse
        $out = "$root\$pass\$($case.Name)"
        $p = Start-Process "$PSScriptRoot\app\Crown.exe" -WorkingDirectory "$PSScriptRoot\app" `
            -ArgumentList "-appdata $work -dump-configs $out" -PassThru
        if (!$p.WaitForExit(30000)) {
            $p.Kill()
            throw "$pass / $case timeout"
        }
        if ($p.ExitCode -ne 0 -or !(Test-Path "$out\manifest.json")) {
            throw "$pass / $case failed, exit $($p.ExitCode)"
        }
    }
}
# The migrated copies can contain generated secrets. Export just the dumps.
tar.exe -cf "$root.tar" -C $root a b
if ($LASTEXITCODE) { throw 'tar failed' }
