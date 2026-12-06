# One-click Windows PowerShell build & launch script for Blaco.
# Usage: .\scripts\start.ps1
$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $PSScriptRoot
Push-Location $Root
try {
    Write-Host "[blaco] Building React frontend..." -ForegroundColor Cyan
    Push-Location web
    if (-not (Test-Path "node_modules")) {
        npm ci
    }
    npm run build
    Pop-Location

    Write-Host "[blaco] Compiling static single binary (bin\blaco.exe)..." -ForegroundColor Cyan
    New-Item -ItemType Directory -Force -Path bin | Out-Null
    $env:CGO_ENABLED = "0"
    go build -trimpath -ldflags="-s -w" -o bin\blaco.exe .\cmd\blaco

    Write-Host "[blaco] Launching Blaco..." -ForegroundColor Green
    .\bin\blaco.exe -open
} finally {
    Pop-Location
}
