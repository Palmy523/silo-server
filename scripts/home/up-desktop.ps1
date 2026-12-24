# Start home Silo (local archive + GCS split). From repo root:
#   powershell -File scripts/home/up-desktop.ps1
$ErrorActionPreference = "Stop"
Set-Location (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent)
if (-not (Test-Path ".env")) {
    throw "Missing .env - copy env.home.example to .env and set SECRET_KEY"
}
# Rebuild only. Do not add `down -v`: Postgres keeps logins (auth_sessions, JWT secret).
docker compose -f docker-compose.yml -f docker-compose.home.yml -f docker-compose.nvidia.yml up -d --build
Write-Host 'Silo UI: http://localhost:8090'
