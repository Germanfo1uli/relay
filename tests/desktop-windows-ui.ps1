param(
  [Parameter(Mandatory)] [int] $AppProcessId,
  [Parameter(Mandatory)] [string] $OutputDirectory
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, WindowsBase, System.Drawing, System.Windows.Forms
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

function Find-AnyName([string[]] $Names) {
  foreach ($name in $Names) {
    $found = Find-ByName $name
    if ($null -ne $found) { return $found }
  }
  return $null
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

$rect = $window.Current.BoundingRectangle
$workArea = [System.Windows.Forms.Screen]::FromHandle([IntPtr]$window.Current.NativeWindowHandle).WorkingArea
if ($rect.Left -lt $workArea.Left - 8 -or $rect.Right -gt $workArea.Right + 8 -or
    $rect.Top -lt $workArea.Top - 8 -or $rect.Bottom -gt $workArea.Bottom + 8) {
  throw "Relay window extends beyond the desktop work area. Window: $rect. Work area: $workArea"
}

# Automation reads the rendered accessibility tree of the installed release.
# It does not expose a WebView2 debugger endpoint.
try {
  [void][RelayWindow]::SetForegroundWindow([IntPtr]$window.Current.NativeWindowHandle)
  $null = Find-Until { Find-AnyName @('Добро пожаловать в Relay', 'Welcome to Relay') } 'WebView2 did not render the Welcome dialog'
  $null = Find-Until {
    $skip = Find-AnyName @('Пропустить обучение', 'Skip the guide')
    if ($null -ne $skip) {
      try { $skip.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke() } catch {}
      Start-Sleep -Milliseconds 300
    }
    Find-AnyName @('Обзор', 'Overview', 'Relay Cloud')
  } 'WebView2 did not render the Overview screen'
  $button = Find-Until { Find-AnyName @('Локальные сайты', 'Local Sites') } 'WebView2 did not render the Local Sites navigation'
  Save-Window 'Relay-Windows-Home.png'
  $null = Find-Until {
    $nav = Find-AnyName @('Локальные сайты', 'Local Sites')
    if ($null -ne $nav) {
      try { $nav.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke() } catch {}
      Start-Sleep -Milliseconds 300
    }
    Find-AnyName @('Порт вручную', 'Manual port')
  } 'WebView2 did not render the Local Sites controls'
  Save-Window 'Relay-Windows-Local-Sites.png'
  Write-Output 'Installed Relay 0.6.2 rendered Overview and Local Sites through WebView2'
} catch {
  try { Save-Window 'Relay-Windows-Failure.png' } catch {}
  throw
}
