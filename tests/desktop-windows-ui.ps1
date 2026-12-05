param(
  [Parameter(Mandatory)] [int] $AppProcessId,
  [Parameter(Mandatory)] [string] $OutputDirectory
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, WindowsBase, System.Drawing
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class RelayWindow {
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr window);
  [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr window, IntPtr target, uint flags);
}
'@

function Find-Until([scriptblock] $Lookup, [string] $Description) {
  $end = (Get-Date).AddSeconds(30)
  do {
    $result = & $Lookup
    if ($null -ne $result) { return $result }
    Start-Sleep -Milliseconds 400
  } while ((Get-Date) -lt $end)
  throw $Description
}

$window = Find-Until {
  $process = Get-Process -Id $AppProcessId
  $process.Refresh()
  if ($process.MainWindowHandle -ne [IntPtr]::Zero) {
    [System.Windows.Automation.AutomationElement]::FromHandle($process.MainWindowHandle)
  }
} 'The installed Relay process did not create its main window'

function Find-ByName([string] $Name) {
  $condition = [System.Windows.Automation.PropertyCondition]::new(
    [System.Windows.Automation.AutomationElement]::NameProperty, $Name)
  $window.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $condition)
}

function Save-Window([string] $FileName) {
  $rect = $window.Current.BoundingRectangle
  $bitmap = [System.Drawing.Bitmap]::new([int]$rect.Width, [int]$rect.Height)
  $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
  try {
    try {
      [void][RelayWindow]::SetForegroundWindow([IntPtr]$window.Current.NativeWindowHandle)
      $graphics.CopyFromScreen([int]$rect.X, [int]$rect.Y, 0, 0, $bitmap.Size)
    } catch {
      $dc = $graphics.GetHdc()
      try {
        if (-not [RelayWindow]::PrintWindow([IntPtr]$window.Current.NativeWindowHandle, $dc, 2)) {
          Write-Warning "Unable to capture the app window"
          return
        }
      } finally { $graphics.ReleaseHdc($dc) }
    }
    $bitmap.Save((Join-Path $OutputDirectory $FileName), [System.Drawing.Imaging.ImageFormat]::Png)
  } finally { $graphics.Dispose(); $bitmap.Dispose() }
}

# Automation reads the rendered accessibility tree of the installed release.
# It does not expose a WebView2 debugger endpoint.
$null = Find-Until { Find-ByName 'Website hosting' } 'WebView2 did not render the Website hosting heading'
$button = Find-Until { Find-ByName 'Local Sites' } 'WebView2 did not render the Local Sites navigation'
Save-Window 'Relay-Windows-Home.png'
$invoke = $button.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern)
$invoke.Invoke()
$null = Find-Until { Find-ByName 'Quick Publish' } 'WebView2 did not render the Local Sites publication controls'
Save-Window 'Relay-Windows-Local-Sites.png'
Write-Output 'Installed Relay rendered Home and Local Sites through WebView2'
