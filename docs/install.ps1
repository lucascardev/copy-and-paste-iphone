$ErrorActionPreference = "Stop"

$Repo = "lucascardev/copy-and-paste-iphone"
$Port = if ($env:CLIP_PORT) { [int]$env:CLIP_PORT } else { 8787 }
$InstallDir = Join-Path $env:LOCALAPPDATA "clipsync"
$Target = Join-Path $InstallDir "clipsync.exe"

Write-Host "==================================================" -ForegroundColor Cyan
Write-Host "  ClipSync — Universal Installer (Windows)" -ForegroundColor Cyan
Write-Host "==================================================" -ForegroundColor Cyan

$Arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLower()) {
  "arm64" { "arm64" }
  default { "amd64" }
}

$Asset = "clipsync-windows-$Arch.exe"
$Url = "https://github.com/$Repo/releases/latest/download/$Asset"

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

Write-Host "[1/3] Downloading $Asset..."
$Tmp = "$Target.tmp"
Invoke-WebRequest -Uri $Url -OutFile $Tmp -UseBasicParsing
Move-Item -Force $Tmp $Target

Write-Host "[2/3] Adding $InstallDir to user PATH..."
$UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not $UserPath -or ($UserPath.Split(";") -notcontains $InstallDir)) {
  $NewPath = if ($UserPath) { "$UserPath;$InstallDir" } else { $InstallDir }
  [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
  $env:Path = "$env:Path;$InstallDir"
}

Write-Host "[3/3] Installing background service & starting ClipSync..."
& $Target install --port $Port

Write-Host ""
Write-Host "Note: If your iPhone cannot connect, allow port $Port in Windows Defender Firewall (Private/Tailscale network)." -ForegroundColor Yellow
