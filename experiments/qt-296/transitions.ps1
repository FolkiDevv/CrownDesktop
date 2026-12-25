# Called by measure.ps1 -Probe -Transitions in the farm VM's desktop session.
param($Crown, $Evidence)
$ErrorActionPreference = 'Stop'
if ($env:USERNAME -ne 'farm' -or $env:CROWN_QT296_DELAY -ne '1') { throw 'farm probe only' }
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes,System.Windows.Forms

function Wait-Button([string]$Expected) {
    $deadline = (Get-Date).AddSeconds(50)
    do {
        $Crown.Refresh()
        if ($Crown.MainWindowHandle -ne 0) {
            $window = [Windows.Automation.AutomationElement]::FromHandle($Crown.MainWindowHandle)
            $items = $window.FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition)
            foreach ($item in $items) {
                if ($item.Current.ClassName -match 'ConnectButton' -and $item.Current.Name -eq $Expected) {
                    Add-Content "$Evidence\states.txt" $Expected
                    return $item
                }
            }
        }
        Start-Sleep -Milliseconds 100
    } until ((Get-Date) -gt $deadline)
    throw "Timeout waiting for $Expected"
}

function Invoke-Button([string]$Expected) {
    $button = Wait-Button $Expected
    $button.SetFocus()
    [Windows.Forms.SendKeys]::SendWait('{ENTER}')
}

Invoke-Button 'Cancel'
$null = Wait-Button 'Connect'
Start-Sleep -Seconds 7
if (Invoke-StandRequest '192.0.2.10') { throw 'request succeeded after cancellation' }
Invoke-Button 'Connect'
$null = Wait-Button 'Cancel'
$null = Wait-Button 'Disconnect'
if (!(Invoke-StandRequest '192.0.2.10')) { throw 'request failed on restart' }

# Only the disposable guest. The task runs on its desktop, independent of SSH.
$adapter = @(Get-NetAdapter | Where-Object Status -eq 'Up')
if ($adapter.Count -ne 1) { throw 'expected a single active adapter' }
try {
    Disable-NetAdapter -Name $adapter.Name -Confirm:$false
    Start-Sleep -Seconds 5
    $status = (Get-NetAdapter -Name $adapter.Name).Status
    Add-Content "$Evidence\states.txt" "network: $status"
    if ($status -ne 'Disabled') { throw 'adapter did not go down' }
} finally {
    Enable-NetAdapter -Name $adapter.Name -Confirm:$false
}
Start-Sleep -Seconds 8
$status = (Get-NetAdapter -Name $adapter.Name).Status
Add-Content "$Evidence\states.txt" "network: $status"
$null = Wait-Button 'Disconnect'
if ($status -ne 'Up' -or !(Invoke-StandRequest '192.0.2.10')) { throw 'recovery failed' }
Add-Content "$Evidence\states.txt" 'stand recovered'
