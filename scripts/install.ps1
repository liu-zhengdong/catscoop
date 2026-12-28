# CatScoop one-line installer for Windows PowerShell.
# Usage:
#   irm https://raw.githubusercontent.com/liu-zhengdong/catscoop/main/scripts/install.ps1 | iex
$ErrorActionPreference = "Stop"
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

$Repo = if ($env:CATSCOOP_REPO) { $env:CATSCOOP_REPO } else { "liu-zhengdong/catscoop" }
$Version = if ($env:CATSCOOP_VERSION) { $env:CATSCOOP_VERSION } else { "latest" }
$InstallDir = if ($env:INSTALL_DIR) { $env:INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "catscoop" }
$Asset = "catscoop-windows-amd64.exe"

if ($Version -eq "latest") {
  $BaseUrl = "https://github.com/$Repo/releases/latest/download"
} else {
  $BaseUrl = "https://github.com/$Repo/releases/download/$Version"
}

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("catscoop-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

try {
  $BinTmp = Join-Path $TmpDir $Asset
  Write-Host "[catscoop] downloading $BaseUrl/$Asset ..."
  Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Asset" -OutFile $BinTmp

  try {
    $SumTmp = Join-Path $TmpDir "checksums.txt"
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/checksums.txt" -OutFile $SumTmp
    $Line = Get-Content $SumTmp | Where-Object { $_ -match "\s+$Asset$" } | Select-Object -First 1
    if ($Line) {
      $Expected = ($Line -split "\s+")[0].ToLower()
      $Actual = (Get-FileHash -Algorithm SHA256 $BinTmp).Hash.ToLower()
      if ($Actual -ne $Expected) {
        throw "checksum mismatch: expected=$Expected actual=$Actual"
      }
    }
  } catch {
    if ($_.Exception.Message -like "checksum mismatch*") { throw }
  }

  New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
  $Target = Join-Path $InstallDir "catscoop.exe"
  Move-Item -Force $BinTmp $Target
  Write-Host "[catscoop] installed to $Target"
  & $Target --version
} finally {
  Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue
}
