# Снимок экрана консоли VM (= интерактивный сеанс автовхода) в PNG на хосте.
# Берётся снаружи через Hyper-V (Msvm_VirtualSystemManagementService.GetVirtualSystemThumbnailImage),
# поэтому работает и на экране установки/входа, и без каких-либо инструментов внутри VM.
# vm-screenshot <файл.png> [-Width W -Height H]  (по умолчанию — текущее разрешение VM)
param([Parameter(Mandatory, Position = 0)][string]$Path, [int]$Width = 0, [int]$Height = 0, [string]$VM)
. "$PSScriptRoot\lib\common.ps1"
if ($VM) { Select-TvmVm $VM }
Assert-TvmLock
$Path = [IO.Path]::GetFullPath($Path)
$tmp = Join-Path $TVM.Queue ("shot-{0}.raw" -f ([guid]::NewGuid().ToString('N')))
$code = Invoke-TvmHyperV -TimeoutSec 120 -Arguments @{ Raw = $tmp; W = $Width; H = $Height } -Code @'
$ns = 'root\virtualization\v2'
$cs = Get-CimInstance -Namespace $ns -ClassName Msvm_ComputerSystem -Filter "ElementName='$($TVM.VmName)'"
if (-not $cs) { throw "нет VM $($TVM.VmName)" }
$w = [int]$A.W; $h = [int]$A.H
if ($w -le 0 -or $h -le 0) {
    $vh = Get-CimInstance -Namespace $ns -ClassName Msvm_VideoHead -Filter "SystemName='$($cs.Name)'" | Select-Object -First 1
    $w = [int]$vh.CurrentHorizontalResolution; $h = [int]$vh.CurrentVerticalResolution
    if ($w -le 0 -or $h -le 0) { $w = 1024; $h = 768 }
}
$vsd = Get-CimInstance -Namespace $ns -ClassName Msvm_VirtualSystemSettingData -Filter "VirtualSystemIdentifier='$($cs.Name)' and VirtualSystemType='Microsoft:Hyper-V:System:Realized'"
$svc = Get-CimInstance -Namespace $ns -ClassName Msvm_VirtualSystemManagementService
$r = Invoke-CimMethod -InputObject $svc -MethodName GetVirtualSystemThumbnailImage -Arguments @{ TargetSystem = $vsd; WidthPixels = [uint16]$w; HeightPixels = [uint16]$h }
if ($r.ReturnValue -ne 0 -or -not $r.ImageData) { throw "GetVirtualSystemThumbnailImage вернул $($r.ReturnValue) (VM выключена?)" }
[IO.File]::WriteAllBytes($A.Raw, [byte[]]$r.ImageData)
Set-Content -LiteralPath ($A.Raw + '.size') -Value "$w $h" -Encoding ASCII
'@
if ($code -ne 0) { Remove-Item $tmp -ErrorAction SilentlyContinue; exit $code }
# RGB565 -> PNG
Add-Type -AssemblyName System.Drawing
$bytes = [IO.File]::ReadAllBytes($tmp); Remove-Item $tmp
$wh = (Get-Content -Raw ($tmp + '.size')).Trim() -split ' '; Remove-Item ($tmp + '.size')
$w = [int]$wh[0]; $h = [int]$wh[1]
if ($w * $h * 2 -gt $bytes.Length) { throw "не удалось определить размер кадра ($($bytes.Length) байт); передай -Width/-Height" }
$skip = $bytes.Length - $w * $h * 2   # GetVirtualSystemThumbnailImage отдаёт 4 лишних байта в начале
$bmp = New-Object System.Drawing.Bitmap($w, $h, [System.Drawing.Imaging.PixelFormat]::Format16bppRgb565)
$data = $bmp.LockBits((New-Object System.Drawing.Rectangle(0, 0, $w, $h)), 'WriteOnly', $bmp.PixelFormat)
for ($y = 0; $y -lt $h; $y++) {
    [Runtime.InteropServices.Marshal]::Copy($bytes, $skip + $y * $w * 2, [IntPtr]($data.Scan0.ToInt64() + $y * $data.Stride), $w * 2)
}
$bmp.UnlockBits($data)
New-Item -ItemType Directory -Force (Split-Path $Path) | Out-Null
$bmp.Save($Path, [System.Drawing.Imaging.ImageFormat]::Png); $bmp.Dispose()
"$Path (${w}x$h)"
