<#
.SYNOPSIS
  Installer for the timewalk CLI on Windows.

.EXAMPLE
  iwr https://get.timewalk.gg/install.ps1 -useb | iex

.EXAMPLE
  # dev channel
  $script = iwr https://get.timewalk.gg/install.ps1 -useb
  Invoke-Expression "& { $script } -Channel dev"
#>
[CmdletBinding()]
param(
  [ValidateSet("stable", "dev")]
  [string]$Channel = "stable"
)

$ErrorActionPreference = "Stop"

$Base = if ($env:TIMEWALK_INSTALL_BASE) { $env:TIMEWALK_INSTALL_BASE } else { "https://get.timewalk.gg" }

$ManifestUrl = switch ($Channel) {
  "stable" { "$Base/latest.json" }
  "dev"    { "$Base/dev/latest.json" }
  default  { throw "unknown channel: $Channel (stable|dev)" }
}

# Windows ships amd64 only (arm64 Windows runs it under emulation).
$Key = "windows_amd64"

try {
  $Manifest = Invoke-RestMethod -Uri $ManifestUrl -UseBasicParsing
}
catch {
  Write-Error "error: could not fetch $ManifestUrl — check your network and retry"
  exit 1
}

if (-not $Manifest) {
  Write-Error "error: manifest at $ManifestUrl was empty — check your network and retry"
  exit 1
}

$Entry = $Manifest.binaries.$Key
if (-not $Entry -or -not $Entry.url -or -not $Entry.sha256) {
  Write-Error "no binary for $Key in manifest"
  exit 1
}

$Url = $Entry.url
$Sha = $Entry.sha256

$TmpFile = New-TemporaryFile
try {
  try {
    Invoke-WebRequest -Uri $Url -OutFile $TmpFile.FullName -UseBasicParsing
  }
  catch {
    Write-Error "download failed — retry: iwr $Base/install.ps1 -useb | iex"
    exit 1
  }

  if ((Get-Item $TmpFile.FullName).Length -eq 0) {
    Write-Error "error: downloaded file for $Key is empty — retry: iwr $Base/install.ps1 -useb | iex"
    exit 1
  }

  $Actual = (Get-FileHash -Algorithm SHA256 -Path $TmpFile.FullName).Hash.ToLower()
  $Expected = $Sha.ToLower()
  if ($Actual -ne $Expected) {
    Write-Error "checksum mismatch — aborting"
    exit 1
  }

  $DestDir = Join-Path $env:LOCALAPPDATA "timewalk"
  New-Item -ItemType Directory -Force -Path $DestDir | Out-Null
  $DestPath = Join-Path $DestDir "timewalk.exe"

  Copy-Item -Path $TmpFile.FullName -Destination $DestPath -Force
}
finally {
  Remove-Item -Path $TmpFile.FullName -ErrorAction SilentlyContinue
}

# Remember the dev channel, so `timewalk update` stays on it.
if ($Channel -eq "dev") {
  try {
    & $DestPath update --channel dev --check *> $null
  }
  catch {
    # Best effort: failing to remember the channel shouldn't fail the install.
  }
}

$Version = if ($Manifest.version) { $Manifest.version } else { "unknown" }
Write-Host "installed timewalk $Version to $DestPath"

# Add the install directory to the user's PATH if it isn't there already.
$UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
$PathEntries = @()
if ($UserPath) { $PathEntries = $UserPath -split ";" }
if ($PathEntries -notcontains $DestDir) {
  $NewPath = if ($UserPath) { "$UserPath;$DestDir" } else { $DestDir }
  [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
  Write-Host "added $DestDir to your user PATH"
  Write-Host "restart your shell (or open a new terminal) for the PATH change to take effect"
}
else {
  Write-Host "note: restart your shell if 'timewalk' is not found"
}
Write-Host "next: open a new terminal, then follow https://github.com/schuettc/timewalk-cli/blob/main/docs/testers.md"
