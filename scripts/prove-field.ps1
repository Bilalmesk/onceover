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
  # A rectangle is only in the same space as a captured frame because the
  # process is DPI aware; in any other space this proof validates nothing.
  if ($out -notmatch 'dpi process=system') {
    throw "the probe is not DPI aware, so its rectangles are not the recorder's: $out"
  }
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
  # The rectangle is compared with a few pixels of tolerance: a provider may
  # report the client area inside the border rather than the whole control, and
  # a pixel of disagreement is not the defect this check is for. A rectangle in
  # the wrong place is tens of pixels out, which this still catches.
  $m = [regex]::Match($typeLine, 'field=(-?\d+),(-?\d+),(\d+),(\d+)')
  if (-not $m.Success) { throw "the typed run carries no field rectangle: $typeLine" }
  $got = @([int]$m.Groups[1].Value, [int]$m.Groups[2].Value, [int]$m.Groups[3].Value, [int]$m.Groups[4].Value)
  $want = $rect -split ',' | ForEach-Object { [int]$_ }
  for ($i = 0; $i -lt 4; $i++) {
    if ([math]::Abs($got[$i] - $want[$i]) -gt 4) {
      throw "the typed field's rectangle is $($got -join ',') but the control is at ${rect}: $typeLine"
    }
  }
  Write-Host "the field rectangle $($got -join ',') matches the control at $rect, within 4 px"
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

$button = New-Object System.Windows.Forms.Button
$button.Location = New-Object System.Drawing.Point(28, 104)
$button.Size = New-Object System.Drawing.Size(180, 32)
$button.Text = "Save & export"

$form.Controls.Add($label)
$form.Controls.Add($box)
$form.Controls.Add($button)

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

# 2. The same assertion, against a control that is not the field. The field is
# found by the keyboard focus, not by the pointer, so the negative case has to
# move the focus: this clicks the button and types into it. If the assertion
# passes there, it is not checking anything.
$bOrigin = $button.PointToScreen([System.Drawing.Point]::Empty)
$bx = $bOrigin.X + [int]($button.Width / 2)
$by = $bOrigin.Y + [int]($button.Height / 2)
$bad = ProbeRun $bx $by "button"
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
