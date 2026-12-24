# Local-only home Silo (+ optional Cloudflare tunnel profile public).
$ErrorActionPreference = "Stop"
Set-Location (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent)
if (-not (Test-Path ".env")) {
    throw "Missing .env - copy env.local.example to .env and set SECRET_KEY"
}

function Get-DotEnvValue([string]$Key) {
    foreach ($line in Get-Content ".env" -Encoding UTF8) {
        if ($line -match "^\s*$([regex]::Escape($Key))=(.*)$") {
            return $Matches[1].Trim().Trim('"').Trim("'")
        }
    }
    return ""
}

function Get-BorrowEnvValue([string]$Key) {
    $borrow = Join-Path $env:USERPROFILE "Projects\silo-borrow-gcp\.env"
    if (-not (Test-Path $borrow)) { return "" }
    foreach ($line in Get-Content $borrow -Encoding UTF8) {
        if ($line -match "^\s*$([regex]::Escape($Key))=(.*)$") {
            return $Matches[1].Trim().Trim('"').Trim("'")
        }
    }
    return ""
}

$tunnelToken = Get-DotEnvValue "CLOUDFLARED_TUNNEL_TOKEN"
if (-not $tunnelToken) { $tunnelToken = Get-BorrowEnvValue "CLOUDFLARED_TUNNEL_TOKEN" }
if ($tunnelToken) { $env:CLOUDFLARED_TUNNEL_TOKEN = $tunnelToken }
$composeFiles = @("docker-compose.yml", "docker-compose.nvidia.yml")
$profiles = @()
if ($tunnelToken) {
    & (Join-Path $PSScriptRoot "bootstrap-public-tunnel.ps1")
    $composeFiles += "docker-compose.tunnel.yml"
    $profiles += "public"
}
$autohealOff = Get-DotEnvValue "SILO_AUTOHEAL"
if ($autohealOff -ne "0" -and $autohealOff -ne "false") {
    $composeFiles += "docker-compose.autoheal.yml"
}
$watchdogOff = Get-DotEnvValue "SILO_HOME_WATCHDOG"
$watchdogDockerfile = Join-Path $env:USERPROFILE "Projects\silo-borrow-gcp\scripts\home\silo-home-watchdog\Dockerfile"
if ($watchdogOff -ne "0" -and $watchdogOff -ne "false" -and (Test-Path $watchdogDockerfile)) {
    $composeFiles += "docker-compose.home-watchdog.yml"
}

$env:COMPOSE_FILE = ($composeFiles -join ";")
$args = @("compose")
if ($profiles.Count -gt 0) { $args += @("--profile", ($profiles -join ",")) }
# Rebuild only. Do not add `down -v`: Postgres keeps logins (auth_sessions, JWT secret).
$args += @("up", "-d", "--build")
docker @args
Write-Host "Silo UI: http://localhost:8090 (local library only)"
if ($composeFiles -contains "docker-compose.home-watchdog.yml") {
    Write-Host "Home watchdog: home-watchdog container (Postgres/Silo recovery)"
}
if ($tunnelToken) {
    Write-Host "Cloudflare tunnel: cloudflared container (profile public) - silo / jellyfin hostnames"
}
