# This experiment restarts Explorer. Use a disposable device-farm desktop only.
param([switch]$FarmVM)
$ErrorActionPreference = 'Stop'
if (!$FarmVM -or $env:USERNAME -ne 'farm' -or !(Get-Process -Id $PID).SessionId) { throw 'Use -FarmVM on an interactive farm desktop' }
Set-Location $PSScriptRoot
$dir = (New-Item -ItemType Directory -Path "shell-$PID").FullName
Start-Transcript -Path "$dir\shell.txt" | Out-Null
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes,System.Drawing,System.Windows.Forms
$root = [System.Windows.Automation.AutomationElement]::RootElement
$all = [System.Windows.Automation.Condition]::TrueCondition
$child = [System.Windows.Automation.TreeScope]::Children
$desc = [System.Windows.Automation.TreeScope]::Descendants
function Save-Screen($name) {
    $bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
    $bmp = [System.Drawing.Bitmap]::new($bounds.Width,$bounds.Height)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.CopyFromScreen($bounds.Location,[System.Drawing.Point]::Empty,$bounds.Size)
    $bmp.Save("$dir\$name.png")
    $g.Dispose()
    $bmp.Dispose()
}
function Read-Tray($tag) {
    $bar = $root.FindAll($child,$all) | Where-Object { $_.Current.ClassName -eq "Shell_TrayWnd" } | Select-Object -First 1
    if (!$bar) { Write-Output 'No taskbar'; return }
    $buttons = $bar.FindAll($desc,$all)
    $buttons | ForEach-Object { $_.Current.Name } | Set-Content "$dir\$tag-bar.txt" -Encoding UTF8
    $more = $buttons | Where-Object { $_.Current.Name -match 'hidden icons|hidden system tray|overflow' } | Select-Object -First 1
    if ($more) {
        try {
            $more.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
        } catch { Write-Output 'Cannot expand overflow' }
    }
    Start-Sleep -Milliseconds 850
    Save-Screen $tag
    foreach($window in $root.FindAll($child,$all)) {
        if ($window.Current.ClassName -match 'Overflow|TrayWnd|TopLevelWindowForOverflow') {
            $window.FindAll($desc,$all) | ForEach-Object { $_.Current.Name } |
                Where-Object { $_ -match 'Crown' } | ForEach-Object { Write-Output "$tag $_" }
        }
    }
    [Windows.Forms.SendKeys]::SendWait('{ESC}')
}
$apps = @()
try {
    foreach ($t in 'iced','slint','gpui') {
        $env:CROWN_LAB_LOG = "$dir\$t.log"
        $env:CROWN_LAB_SCRIPT = '4000:toggle,120:toggle,1200:toggle,1150:toggle,300:lost,450:restore,500:hide,700:server,200:mode,300:show,1400:hide,85000:quit'
        $p = Start-Process "$PSScriptRoot\crown-$t.exe" -ArgumentList '--en --narrow --dark' -PassThru
        $apps += $p
        Start-Sleep -Milliseconds 2200
        $w = $root.FindAll($child,$all) | Where-Object { $_.Current.ProcessId -eq $p.Id -and $_.Current.Name -match 'Crown' } | Select-Object -First 1
        if ($w) {
            $w.FindAll($desc,$all) | ForEach-Object {
                "$($_.Current.ControlType.ProgrammaticName) $($_.Current.Name)"
            } | Set-Content "$dir\$t-uia.txt" -Encoding UTF8
        }
        Save-Screen "$t-win"
        Start-Sleep -Seconds 10
    }
    Read-Tray 'before'
    $session = (Get-Process -Id $PID).SessionId
    $shell = Get-Process -Name explorer | Where-Object { $_.SessionId -eq $session }
    Write-Output "Explorer before $($shell.Id)"
    $shell | Stop-Process -Force
    Start-Sleep -Seconds 4
    if (!(Get-Process -Name explorer -ErrorAction SilentlyContinue | Where-Object { $_.SessionId -eq $session })) {
        Start-Process explorer.exe
    }
    Start-Sleep -Seconds 7
    Write-Output "Explorer after $((Get-Process -Name explorer).Id)"
    Read-Tray 'after'
} finally {
    foreach ($p in $apps) { if (!$p.HasExited) { $p.Kill() } }
    Stop-Transcript
}
