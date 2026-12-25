# Crown: makes the icon of the Simple test installer (FolkiDevv/CrownDesktop#309) from res/crown/Crown.png: the same crown
# with an orange "TEST" band, so the test install never looks like the production Crown in the Start menu, the taskbar or
# Apps & features. The repository keeps no binary: script/simple/windows/build_installer.sh runs this at every build.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File make_test_icon.ps1 <Crown.png> <out.ico>
#
# Windows PowerShell 5.1 or PowerShell 7 on Windows (System.Drawing). The .ico holds PNG images of 16 to 256 pixels.
param(
    [Parameter(Mandatory = $true)][string]$Source,
    [Parameter(Mandatory = $true)][string]$Destination
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing

$sizes = 16, 20, 24, 32, 40, 48, 64, 128, 256
$src = [System.Drawing.Image]::FromFile((Resolve-Path -LiteralPath $Source).Path)
$images = @()
try {
    foreach ($size in $sizes) {
        $bmp = New-Object System.Drawing.Bitmap($size, $size, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
        $g = [System.Drawing.Graphics]::FromImage($bmp)
        try {
            $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
            $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
            $g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAliasGridFit
            $g.Clear([System.Drawing.Color]::Transparent)
            $g.DrawImage($src, 0, 0, $size, $size)
            # The band covers the lower third: at 16 px a plain orange stripe, from 24 px the word TEST.
            $band = [Math]::Max(5, [int][Math]::Round($size * 0.34))
            $top = $size - $band
            $brush = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(255, 245, 124, 0))
            $g.FillRectangle($brush, 0, $top, $size, $band)
            $brush.Dispose()
            if ($size -ge 24) {
                $font = New-Object System.Drawing.Font('Segoe UI', [single]($band * 0.62), [System.Drawing.FontStyle]::Bold, [System.Drawing.GraphicsUnit]::Pixel)
                $format = New-Object System.Drawing.StringFormat
                $format.Alignment = [System.Drawing.StringAlignment]::Center
                $format.LineAlignment = [System.Drawing.StringAlignment]::Center
                $rect = New-Object System.Drawing.RectangleF(0, $top, $size, $band)
                $g.DrawString('TEST', $font, [System.Drawing.Brushes]::White, $rect, $format)
                $font.Dispose()
                $format.Dispose()
            }
        } finally {
            $g.Dispose()
        }
        $ms = New-Object System.IO.MemoryStream
        $bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
        $bmp.Dispose()
        $images += , @($size, $ms.ToArray())
        $ms.Dispose()
    }
} finally {
    $src.Dispose()
}

# ICONDIR, then one ICONDIRENTRY per image, then the PNG data. A width or height of 256 is written as 0.
$out = New-Object System.IO.MemoryStream
$w = New-Object System.IO.BinaryWriter($out)
$w.Write([UInt16]0)
$w.Write([UInt16]1)
$w.Write([UInt16]$images.Count)
$offset = 6 + 16 * $images.Count
foreach ($img in $images) {
    $dim = if ($img[0] -ge 256) { 0 } else { $img[0] }
    $w.Write([Byte]$dim)
    $w.Write([Byte]$dim)
    $w.Write([Byte]0)
    $w.Write([Byte]0)
    $w.Write([UInt16]1)
    $w.Write([UInt16]32)
    $w.Write([UInt32]$img[1].Length)
    $w.Write([UInt32]$offset)
    $offset += $img[1].Length
}
foreach ($img in $images) {
    $w.Write([byte[]]$img[1])
}
$w.Flush()
[System.IO.File]::WriteAllBytes($Destination, $out.ToArray())
$w.Dispose()
Write-Output "$Destination ($($images.Count) images)"
