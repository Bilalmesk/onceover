# A password field, three ways: a WinForms box, a plain box and a button, and
# then the same question asked of a password field inside Chromium.
#
# This is the evidence that decides which accessibility interface the recorder
# builds on, and the proof that the answer reaches the take file. It asks both
# trees what they see at a real control's own rectangle, prints both answers,
# then records a real typing run into each box and checks what was written:
# the password box must be marked private and must not keep its text, and the
# plain box must do neither.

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
  if ($p.ExitCode -ne 0) { throw "the probe exited $($p.ExitCode) for ${tag}: $out" }
  if ($out -notmatch 'dpi process=system') {
    throw "the probe is not DPI aware, so its rectangles are not the recorder's: $out"
  }
  $msaa = ($out -split "`n" | Where-Object { $_ -match ': msaa ' } | Select-Object -First 1)
  $uia = ($out -split "`n" | Where-Object { $_ -match ': uia ' } | Select-Object -First 1)
  $dpi = ($out -split "`n" | Where-Object { $_ -match ': dpi ' } | Select-Object -First 1)
  $typed = ($out -split "`n" | Where-Object { $_ -match '^type ' } | Select-Object -First 1)
  return [pscustomobject]@{ Msaa = "$msaa"; Uia = "$uia"; Dpi = "$dpi"; Typed = "$typed"; Raw = $out }
}

function Ask([int]$x, [int]$y, [string]$tag) {
  return RunProbe @("probe", "--ask", "$x,$y") $tag
}

function Record([int]$x, [int]$y, [string]$text, [string]$tag, [string]$moveTo = "") {
  $takeDir = Join-Path $PWD "prove-private-take-$tag"
  if (Test-Path $takeDir) { Remove-Item -Recurse -Force $takeDir }
  $probeArgs = @("probe", "--click", "$x,$y", "--type", $text, "--wait", "1.5", "--take", $takeDir)
  if ($moveTo -ne "") { $probeArgs += @("--move", $moveTo) }
  $r = RunProbe $probeArgs $tag
  $r | Add-Member -NotePropertyName TakeDir -NotePropertyValue $takeDir
  return $r
}

# AssertTakeFileKeepsNothing reads the take file the recorder wrote and fails if
# the text is in it. The event line is the recorder's own account of what it
# did; the file is what a person would send to someone.
function AssertTakeFileKeepsNothing([string]$dir, [string]$secret, [string]$tag) {
  $file = Join-Path $dir "events.jsonl"
  if (-not (Test-Path $file)) { throw "no take file was written for ${tag}: $file" }
  $raw = Get-Content $file -Raw
  Write-Host "--- take file ($tag) ---"
  Write-Host $raw
  if ($raw -match [regex]::Escape($secret)) {
    throw "the text '$secret' is in the take file for ${tag}: $file"
  }
  $typeLine = ($raw -split "`n" | Where-Object { $_ -match '"type":\s*"type"' } | Select-Object -First 1)
  if (-not $typeLine) { throw "the take file for ${tag} has no typing run: $raw" }
  if ($typeLine -notmatch '"sensitive":\s*true') {
    throw "the take file's typing run for ${tag} is not marked private: $typeLine"
  }
}

function IsProtected([pscustomobject]$a) {
  return ($a.Msaa -match 'protected=true') -or ($a.Uia -match 'isPassword=true')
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
# The double ampersand is how WinForms writes one literal ampersand: a single
# one marks the mnemonic and is not part of the text or the name.
$button.Text = "Save && export"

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

# Every question and every recording is made before anything is judged, so a
# failure still leaves all of the evidence in the log.
$askPlain = Ask $pPlain[0] $pPlain[1] "plain"
$askSecret = Ask $pSecret[0] $pSecret[1] "secret"
$askButton = Ask $pButton[0] $pButton[1] "button"
$recPlain = Record $pPlain[0] $pPlain[1] "acme" "record-plain"
# The password run moves the pointer off the field before typing, so the answer
# has to come from the control that has the keyboard focus. If it came from the
# pointer instead, this run would be recorded in full and the check would fail.
$formTop = $form.Bounds.Y + 10
$formMiddle = $form.Bounds.X + [int]($form.Bounds.Width / 2)
$recSecret = Record $pSecret[0] $pSecret[1] "hunter2" "record-secret" "$formMiddle,$formTop"
# And a run typed where there is no field at all: the button takes the focus,
# and a button is not a control anyone types into. Neither tree can say what
# the text went into, so it is withheld rather than recorded.
$recButton = Record $pButton[0] $pButton[1] "hunter2" "record-button"

$form.Close()
[System.Windows.Forms.Application]::DoEvents()

if (IsProtected $askPlain) { throw "a plain text box was reported as private: $($askPlain.Raw)" }
if (-not (IsProtected $askSecret)) { throw "a password box was not reported as private by either interface: $($askSecret.Raw)" }
if ($askButton.Uia -notmatch 'name="Save & export"' -and $askButton.Msaa -notmatch 'name="Save & export"') {
  throw "the button was not named by either interface: $($askButton.Raw)"
}
if ($recSecret.Typed -notmatch 'sensitive=true') {
  throw "a typing run into a password box was not marked private: $($recSecret.Typed)"
}
if ($recSecret.Typed -notmatch '^type "":') {
  throw "a typing run into a password box kept its text: $($recSecret.Typed)"
}
if ($recPlain.Typed -notmatch 'sensitive=false') {
  throw "a typing run into a plain box was marked private: $($recPlain.Typed)"
}
if ($recPlain.Typed -notmatch 'acme') {
  throw "a typing run into a plain box lost its text: $($recPlain.Typed)"
}
if ($recSecret.Typed -notmatch 'because="password"') {
  throw "a password run does not say why it was withheld: $($recSecret.Typed)"
}
if ($recButton.Typed -notmatch 'sensitive=true') {
  throw "a run typed where there is no field was recorded instead of withheld: $($recButton.Typed)"
}
if ($recButton.Typed -notmatch 'because="no-control"') {
  throw "a withheld run does not say it was withheld for want of a control: $($recButton.Typed)"
}
if ($recButton.Typed -notmatch '^type "":') {
  throw "a run typed where there is no field kept its text: $($recButton.Typed)"
}

# The file, not the line: the text of a withheld run must not reach
# events.jsonl, which is the thing that gets copied, sent and archived.
AssertTakeFileKeepsNothing $recSecret.TakeDir "hunter2" "record-secret"
AssertTakeFileKeepsNothing $recButton.TakeDir "hunter2" "record-button"
AssertTakeFileKeepsNothing $recChrome.TakeDir "hunter2" "record-chromium"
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
# first answer can be the generic one. Ask, wait, ask again, and record what
# each one said; the judgement uses the second.
$askChrome1 = Ask $cx $cy "chromium-first"
Start-Sleep -Seconds 2
$askChrome2 = Ask $cx $cy "chromium-second"
$recChrome = Record $cx $cy "hunter2" "record-chromium"

Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue

if (-not (IsProtected $askChrome1) -and -not (IsProtected $askChrome2)) {
  throw "a password field in Chromium was not reported as private by either interface: $($askChrome2.Raw)"
}
$chromeBy = @()
if ($askChrome2.Msaa -match 'protected=true') { $chromeBy += "MSAA" }
if ($askChrome2.Uia -match 'isPassword=true') { $chromeBy += "UI Automation" }
Write-Host "a Chromium password field is seen as private by $($chromeBy -join ' and ')"
if ($recChrome.Typed -notmatch 'sensitive=true') {
  throw "a typing run into a Chromium password field was not marked private: $($recChrome.Typed)"
}
# And for the right reason: the no-control fallback also withholds, so
# sensitive=true alone would pass on a tree that saw nothing at all.
if ($recChrome.Typed -notmatch 'because="password"') {
  throw "a Chromium password run was withheld, but not because a tree called it private: $($recChrome.Typed)"
}

Write-Host "PASS: a password box is private in a Win32 control ($winFormsBy) and in Chromium ($($chromeBy -join ', ')), and neither take keeps the text"
