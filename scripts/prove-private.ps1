# A password field, three ways: a WinForms box, a plain box, and a button, and
# then the same question asked of a password field inside Chromium.
#
# This is the evidence that decides which accessibility interface the recorder
# builds on. It does not wire anything: it asks both trees what they see at a
# real control's own rectangle and prints the answer, and it fails unless a
# password field is recognisable as one - by either interface - in both a
# classic Win32 control and a Chromium-hosted one. A field nobody can recognise
# is a field that gets recorded in full.

param([string]$Exe = ".\onceover.exe")

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

if (-not (Test-Path $Exe)) { throw "no binary at $Exe" }

Add-Type @"
using System;
using System.Runtime.InteropServices;
public struct WinRect { public int Left, Top, Right, Bottom; }
public class Win {
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out WinRect r);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
}
"@

# RunProbe runs the probe in a child process and pumps this process's windows
# while it works: a window that is not pumping never answers WM_GETOBJECT, so a
# form that blocks on a child process cannot be asked about at all.
function RunProbe([string[]]$probeArgs, [string]$tag) {
  $log = Join-Path $PWD "prove-private-$tag.log"
  if (Test-Path $log) { Remove-Item $log -Force }
  $p = Start-Process -FilePath $Exe -ArgumentList $probeArgs -NoNewWindow -RedirectStandardOutput $log -PassThru
  while (-not $p.HasExited) {
    [System.Windows.Forms.Application]::DoEvents()
    Start-Sleep -Milliseconds 50
  }
  $out = if (Test-Path $log) { Get-Content $log -Raw } else { "" }
  Write-Host "--- probe $($probeArgs -join ' ') ($tag) ---"
  Write-Host $out
  if ($p.ExitCode -ne 0) { throw "the probe exited $($p.ExitCode) for $tag: $out" }
  $msaa = ($out -split "`n" | Where-Object { $_ -match ': msaa ' } | Select-Object -First 1)
  $uia = ($out -split "`n" | Where-Object { $_ -match ': uia ' } | Select-Object -First 1)
  return [pscustomobject]@{ Msaa = "$msaa"; Uia = "$uia"; Raw = $out }
}

function Ask([int]$x, [int]$y, [string]$tag) {
  return RunProbe @("probe", "--ask", "$x,$y") $tag
}

function IsProtected([pscustomobject]$a) {
  return ($a.Msaa -match 'protected=true') -or ($a.Uia -match 'password=true')
}

# ------------------------------------------------------------------ WinForms
$form = New-Object System.Windows.Forms.Form
$form.Text = "Onceover private proof"
$form.StartPosition = 'Manual'
$form.Location = New-Object System.Drawing.Point(120, 120)
$form.Size = New-Object System.Drawing.Size(600, 320)

$plain = New-Object System.Windows.Forms.TextBox
$plain.Location = New-Object System.Drawing.Point(28, 40)
$plain.Size = New-Object System.Drawing.Size(340, 26)
$plain.AccessibleName = "Customer name"

$secret = New-Object System.Windows.Forms.TextBox
$secret.Location = New-Object System.Drawing.Point(28, 90)
$secret.Size = New-Object System.Drawing.Size(340, 26)
$secret.UseSystemPasswordChar = $true
$secret.AccessibleName = "Password"

$button = New-Object System.Windows.Forms.Button
$button.Location = New-Object System.Drawing.Point(28, 140)
$button.Size = New-Object System.Drawing.Size(180, 32)
$button.Text = "Save & export"

$form.Controls.Add($plain)
$form.Controls.Add($secret)
$form.Controls.Add($button)

$form.Show()
$form.Activate()
[System.Windows.Forms.Application]::DoEvents()
Start-Sleep -Milliseconds 600

function CentreOf($control) {
  $o = $control.PointToScreen([System.Drawing.Point]::Empty)
  return @(($o.X + [int]($control.Width / 2)), ($o.Y + [int]($control.Height / 2)))
}

$pPlain = CentreOf $plain
$pSecret = CentreOf $secret
$pButton = CentreOf $button

$askPlain = Ask $pPlain[0] $pPlain[1] "plain"
$askSecret = Ask $pSecret[0] $pSecret[1] "secret"
$askButton = Ask $pButton[0] $pButton[1] "button"

$form.Close()
[System.Windows.Forms.Application]::DoEvents()

if (IsProtected $askPlain) { throw "a plain text box was reported as private: $($askPlain.Raw)" }
if (-not (IsProtected $askSecret)) { throw "a password box was not reported as private by either interface: $($askSecret.Raw)" }
if ($askButton.Uia -notmatch 'name="Save & export"' -and $askButton.Msaa -notmatch 'name="Save & export"') {
  throw "the button was not named by either interface: $($askButton.Raw)"
}
$winFormsBy = if ($askSecret.Msaa -match 'protected=true') { "MSAA" } else { "UI Automation" }
Write-Host "a Win32 password box is seen as private by $winFormsBy"

# ------------------------------------------------------------------ Chromium
$html = Join-Path $PWD "prove-private.html"
@'
<!doctype html>
<html><head><title>Onceover private proof</title></head>
<body style="margin:0;background:#fff">
<input id="secret" type="password" autofocus
       style="position:fixed;inset:0;width:100%;height:100%;font-size:40px;border:0">
</body></html>
'@ | Set-Content -Path $html -Encoding UTF8

$chrome = $null
foreach ($candidate in @("$env:ProgramFiles\Google\Chrome\Application\chrome.exe",
                         "${env:ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe")) {
  if (Test-Path $candidate) { $chrome = $candidate; break }
}
if (-not $chrome) { throw "no Chrome on this runner, so the Chromium password field cannot be asked about" }

$profile = Join-Path $PWD "prove-private-profile"
$uri = ([System.Uri]$html).AbsoluteUri
$proc = Start-Process -FilePath $chrome `
  -ArgumentList @("--app=$uri", "--window-position=80,80", "--window-size=760,520",
                  "--no-first-run", "--no-default-browser-check", "--user-data-dir=$profile") `
  -PassThru

$hwnd = [IntPtr]::Zero
for ($i = 0; $i -lt 60 -and $hwnd -eq [IntPtr]::Zero; $i++) {
  Start-Sleep -Milliseconds 250
  $proc.Refresh()
  if ($proc.MainWindowHandle -ne [IntPtr]::Zero) { $hwnd = $proc.MainWindowHandle }
}
if ($hwnd -eq [IntPtr]::Zero) { throw "Chrome never opened a window" }

$r = New-Object WinRect
if (-not [Win]::GetWindowRect($hwnd, [ref]$r)) { throw "could not read Chrome's window rectangle" }
[void][Win]::SetForegroundWindow($hwnd)
Write-Host "Chrome's window is at $($r.Left),$($r.Top) to $($r.Right),$($r.Bottom)"

$cx = $r.Left + [int](($r.Right - $r.Left) / 2)
$cy = $r.Top + 140
# Chromium turns its accessibility engine on when it notices a client, so the
# first answer can be the generic one. Ask, wait, ask again, and judge the pair.
$askChrome1 = Ask $cx $cy "chromium-first"
Start-Sleep -Seconds 2
$askChrome2 = Ask $cx $cy "chromium-second"

Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue

$chromiumProtected = (IsProtected $askChrome1) -or (IsProtected $askChrome2)
if (-not $chromiumProtected) {
  throw "a password field in Chromium was not reported as private by either interface: $($askChrome2.Raw)"
}
$chromeBy = @()
if ($askChrome2.Msaa -match 'protected=true') { $chromeBy += "MSAA" }
if ($askChrome2.Uia -match 'password=true') { $chromeBy += "UI Automation" }
Write-Host "a Chromium password field is seen as private by $($chromeBy -join ' and ')"

Write-Host "PASS: a password box is private in a Win32 control ($winFormsBy) and in Chromium ($($chromeBy -join ', '))"
