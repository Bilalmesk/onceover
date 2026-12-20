# A real field, typed into, and the evidence that the recorder named it.
#
# The window here is a real Windows control in a different process from the
# recorder, which is the case that matters: accessibility answers go through the
# operating system between them. The form has to keep pumping messages while the
# probe runs, or the tree cannot answer at all - a window that is not pumping
# never sees WM_GETOBJECT - so the probe runs as a child process and this loop
# pumps until it exits.
#
# The last part of this script is the negative case. A check that has never
# failed is a check nobody knows the shape of, so the same assertion is run
# against a point that is not the field, and the script fails unless that one
# goes red.

param([string]$Exe = ".\onceover.exe")

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

if (-not (Test-Path $Exe)) { throw "no binary at $Exe" }

# ProbeRun clicks a point, types into it, and returns what the recorder wrote.
# The form stays pumped for the whole child process, which is what lets the
# tree answer at all.
function ProbeRun([int]$x, [int]$y, [string]$tag) {
  $log = Join-Path $PWD "prove-field-$tag.log"
  if (Test-Path $log) { Remove-Item $log -Force }
  $p = Start-Process -FilePath $Exe `
    -ArgumentList @("probe", "--click", "$x,$y", "--type", "acme", "--wait", "1.5") `
    -NoNewWindow -RedirectStandardOutput $log -PassThru
  while (-not $p.HasExited) {
    [System.Windows.Forms.Application]::DoEvents()
    Start-Sleep -Milliseconds 50
  }
  $out = if (Test-Path $log) { Get-Content $log -Raw } else { "" }
  Write-Host "--- probe at $x,$y ($tag) ---"
  Write-Host $out
  if ($p.ExitCode -ne 0) { throw "the probe exited $($p.ExitCode) at $x,$y ($tag): $out" }
  return $out
}

# AssertTypedFieldNamed is the check itself: the typed run has to carry the
# field's own name and the field's rectangle, and a plain box is not private.
function AssertTypedFieldNamed([string]$out, [string]$rect, [string]$name) {
  $typeLine = ($out -split "`n" | Where-Object { $_ -match '^type ' } | Select-Object -First 1)
  if (-not $typeLine) { throw "the probe recorded no typing run: $out" }
  Write-Host "the typing run: $typeLine"
  if ($typeLine -notmatch "name=`"$([regex]::Escape($name))`"") {
    throw "the typed field was not named by the control, wanted '$name': $typeLine"
  }
  if ($typeLine -notmatch "field=$([regex]::Escape($rect))") {
    throw "the typed field's rectangle is not the control's rectangle ($rect): $typeLine"
  }
  if ($typeLine -match 'sensitive=true') {
    throw "a plain text box was recorded as private: $typeLine"
  }
}

$form = New-Object System.Windows.Forms.Form
$form.Text = "Onceover field proof"
$form.StartPosition = 'Manual'
$form.Location = New-Object System.Drawing.Point(140, 140)
$form.Size = New-Object System.Drawing.Size(560, 260)

$label = New-Object System.Windows.Forms.Label
$label.Text = "Customer name"
$label.Location = New-Object System.Drawing.Point(28, 32)
$label.AutoSize = $true

$box = New-Object System.Windows.Forms.TextBox
$box.Location = New-Object System.Drawing.Point(28, 60)
$box.Size = New-Object System.Drawing.Size(340, 26)
# The name the application gives its own control. A real app declares this;
# nothing here is read from pixels.
$box.AccessibleName = "Customer name"

$form.Controls.Add($label)
$form.Controls.Add($box)

$form.Show()
$form.Activate()
[System.Windows.Forms.Application]::DoEvents()
Start-Sleep -Milliseconds 500

$origin = $box.PointToScreen([System.Drawing.Point]::Empty)
$rect = "{0},{1},{2},{3}" -f $origin.X, $origin.Y, $box.Width, $box.Height
$cx = $origin.X + [int]($box.Width / 2)
$cy = $origin.Y + [int]($box.Height / 2)
Write-Host "the field is at $rect, so the probe clicks $cx,$cy"

# 1. The field, named by its own application, with its own rectangle.
$good = ProbeRun $cx $cy "field"
AssertTypedFieldNamed $good $rect "Customer name"

# The click that focused the field carries the same name: the older half of the
# same mechanism, still working.
$clickLine = ($good -split "`n" | Where-Object { $_ -match '^click ' } | Select-Object -First 1)
if (-not $clickLine) { throw "the probe recorded no click: $good" }
if ($clickLine -notmatch 'name="Customer name"') {
  throw "the click on the field was not named by the control: $clickLine"
}

# 2. The same assertion, against a point that is not the field: the window's
# title bar. If this passes, the check above proves nothing.
$formRect = $form.Bounds
$nx = $formRect.X + [int]($formRect.Width / 2)
$ny = $formRect.Y + 10
$bad = ProbeRun $nx $ny "title bar"
$wentRed = $false
try {
  AssertTypedFieldNamed $bad $rect "Customer name"
} catch {
  $wentRed = $true
  Write-Host "the check went red where it should: $($_.Exception.Message)"
}
if (-not $wentRed) {
  throw "the field check passed at a point that is not the field, so it is not checking anything"
}

$form.Close()
[System.Windows.Forms.Application]::DoEvents()

Write-Host "PASS: a typed-into field carries the control's own name and rectangle, and the check fails when it does not"
