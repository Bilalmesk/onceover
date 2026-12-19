# Fetches Microsoft's WebView2 loader (the DLL that creates the WebView2
# environment) and puts it next to the executable. It is a redistributable
# runtime component, but it is not committed to this repository: the build
# fetches it, so the repository holds source and nothing else.
param(
    [string]$OutDir = ".",
    [string]$Version = "1.0.2903.40"
)

$ErrorActionPreference = "Stop"
$nupkg = Join-Path $env:TEMP "webview2-$Version.nupkg"
if (-not (Test-Path $nupkg)) {
    Write-Host "downloading Microsoft.Web.WebView2 $Version"
    Invoke-WebRequest -Uri "https://www.nuget.org/api/v2/package/Microsoft.Web.WebView2/$Version" -OutFile $nupkg
}
Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip = [System.IO.Compression.ZipFile]::OpenRead($nupkg)
try {
    $entry = $zip.Entries | Where-Object { $_.FullName -eq "build/native/x64/WebView2Loader.dll" }
    if (-not $entry) { throw "WebView2Loader.dll not found in the package" }
    $dest = Join-Path $OutDir "WebView2Loader.dll"
    [System.IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $dest, $true)
    Write-Host "wrote $dest"
} finally {
    $zip.Dispose()
}
