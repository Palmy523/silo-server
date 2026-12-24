# Point Cloudflare tunnel ingress at silo service names (Docker network).
$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$Borrow = Join-Path $env:USERPROFILE "Projects\silo-borrow-gcp"
if (-not (Test-Path $Borrow)) {
    $Borrow = Join-Path (Split-Path $RepoRoot -Parent) "silo-borrow-gcp"
}
$setup = Join-Path $Borrow "scripts\home\setup-silo-home-tunnel.py"
if (-not (Test-Path $setup)) {
    Write-Warning "bootstrap-public-tunnel: missing $setup"
    return
}

$envFile = Join-Path $RepoRoot ".env"
if (-not (Test-Path $envFile)) { return }

function Get-DotEnvValue([string]$Key) {
    foreach ($line in Get-Content $envFile -Encoding UTF8) {
        if ($line -match "^\s*$([regex]::Escape($Key))=(.*)$") {
            return $Matches[1].Trim().Trim('"').Trim("'")
        }
    }
    return ""
}

function Get-BorrowEnvValue([string]$Key) {
    $borrowEnv = Join-Path $Borrow ".env"
    if (-not (Test-Path $borrowEnv)) { return "" }
    foreach ($line in Get-Content $borrowEnv -Encoding UTF8) {
        if ($line -match "^\s*$([regex]::Escape($Key))=(.*)$") {
            return $Matches[1].Trim().Trim('"').Trim("'")
        }
    }
    return ""
}

foreach ($key in @("CLOUDFLARE_API_TOKEN", "CLOUDFLARE_ACCOUNT_ID", "CLOUDFLARED_TUNNEL_TOKEN")) {
    if (-not (Get-DotEnvValue $key)) {
        $v = Get-BorrowEnvValue $key
        if ($v) { Set-Item -Path "env:$key" -Value $v }
    }
}

$token = $env:CLOUDFLARED_TUNNEL_TOKEN
if (-not $token) { $token = Get-DotEnvValue "CLOUDFLARED_TUNNEL_TOKEN" }
if (-not $token) { $token = Get-BorrowEnvValue "CLOUDFLARED_TUNNEL_TOKEN" }
if (-not $token) {
    Write-Host "bootstrap-public-tunnel: skip (no CLOUDFLARED_TUNNEL_TOKEN)"
    return
}

if (-not $env:CLOUDFLARE_API_TOKEN -or -not $env:CLOUDFLARE_ACCOUNT_ID) {
    Write-Warning "bootstrap-public-tunnel: missing CLOUDFLARE_API_TOKEN / CLOUDFLARE_ACCOUNT_ID"
    return
}

# Same Compose network as cloudflared — avoids 502 on reboot while host ports are still binding.
$env:SILO_ORIGIN = "http://silo:8080"
$env:JELLYFIN_ORIGIN = "http://silo:8096"
Write-Host "bootstrap-public-tunnel: ingress -> $($env:SILO_ORIGIN) / $($env:JELLYFIN_ORIGIN)"
python $setup
if ($LASTEXITCODE -ne 0) { throw "setup-silo-home-tunnel.py failed" }
