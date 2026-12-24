# Print LAN URLs for Silo on Google TV / phones. Optionally open Windows Firewall.
# Usage (repo root):
#   powershell -File scripts/home/lan-access.ps1
#   powershell -File scripts/home/lan-access.ps1 -OpenFirewall
#   powershell -File scripts/home/lan-access.ps1 -EnableLanGate
param(
	[switch]$OpenFirewall,
	[switch]$EnableLanGate,
	[string]$FriendlyName = "silo.lan"
)

$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
Set-Location $RepoRoot

function Get-LanIPv4 {
	$candidates = Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue |
		Where-Object {
			$_.IPAddress -notlike "127.*" -and
			$_.IPAddress -notlike "169.254.*" -and
			$_.PrefixOrigin -ne "WellKnown" -and
			$_.InterfaceAlias -notmatch "WSL|Hyper-V|Default Switch|VPN|Proton|TAP|TUN|Loopback|vEthernet"
		}
	if (-not $candidates) {
		return $null
	}
	$ranked = $candidates | Sort-Object -Property @(
		@{
			Expression = {
				if ($_.InterfaceAlias -match "Wi-Fi|WLAN") { 0 }
				elseif ($_.InterfaceAlias -match "Ethernet") { 1 }
				else { 2 }
			}
		},
		@{
			Expression = {
				if ($_.IPAddress -like "192.168.*") { 0 }
				elseif ($_.IPAddress -like "10.*") { 1 }
				else { 2 }
			}
		},
		"InterfaceAlias"
	)
	return $ranked[0]
}

$addr = Get-LanIPv4
if (-not $addr) {
	throw "No suitable LAN IPv4 found. Connect Wi-Fi or Ethernet and retry."
}

$ip = $addr.IPAddress
$ifAlias = $addr.InterfaceAlias
$siloPort = if ($env:PORT) { $env:PORT } else { "8090" }
if (Test-Path ".env") {
	foreach ($line in Get-Content ".env") {
		if ($line -match '^\s*PORT=(\d+)\s*$') { $siloPort = $Matches[1] }
	}
}

$gatePort = "80"
if (Test-Path ".env") {
	foreach ($line in Get-Content ".env") {
		if ($line -match '^\s*LAN_GATE_PORT=(\d+)\s*$') { $gatePort = $Matches[1] }
	}
}

Write-Host ""
Write-Host "Silo desktop LAN access" -ForegroundColor Cyan
Write-Host "  Interface: $ifAlias"
Write-Host "  IPv4:      $ip"
Write-Host ""
Write-Host "Easy URL (after router step below):" -ForegroundColor Green
Write-Host "  http://${FriendlyName}:${siloPort}"
Write-Host ""
Write-Host "Shorter URL (enable -EnableLanGate, DNS still required):" -ForegroundColor Green
Write-Host "  http://${FriendlyName}"
Write-Host ""
Write-Host "Works everywhere on LAN without DNS (harder to type):" -ForegroundColor Yellow
Write-Host "  http://${ip}:${siloPort}"
Write-Host ""
Write-Host "Router / DNS (one-time, recommended):" -ForegroundColor Cyan
Write-Host "  1. DHCP reservation: $ip -> this PC ($ifAlias)."
Write-Host "  2. Local DNS host:   $FriendlyName -> $ip"
Write-Host "     (Asus: LAN -> DNS Director; UniFi: Local DNS; eero: Local DNS; etc.)"
Write-Host "  3. In the Silo app on Google TV, use http://${FriendlyName}:${siloPort}"
Write-Host ""
Write-Host "Optional mDNS (no router DNS): rename this PC to 'Silo', reboot, then try"
Write-Host "  http://silo.local:${siloPort}  (Private network; Android often resolves .local)"
Write-Host ""

if ($OpenFirewall) {
	$ruleName = "Silo desktop LAN ($siloPort)"
	$existing = Get-NetFirewallRule -DisplayName $ruleName -ErrorAction SilentlyContinue
	if (-not $existing) {
		New-NetFirewallRule -DisplayName $ruleName -Direction Inbound -Action Allow `
			-Protocol TCP -LocalPort $siloPort -Profile Private | Out-Null
		Write-Host "Firewall: allowed TCP $siloPort on Private networks." -ForegroundColor Green
	} else {
		Write-Host "Firewall: rule already exists for TCP $siloPort." -ForegroundColor DarkGray
	}
	if ($EnableLanGate) {
		$gateRule = "Silo desktop LAN gate ($gatePort)"
		$existingGate = Get-NetFirewallRule -DisplayName $gateRule -ErrorAction SilentlyContinue
		if (-not $existingGate) {
			New-NetFirewallRule -DisplayName $gateRule -Direction Inbound -Action Allow `
				-Protocol TCP -LocalPort $gatePort -Profile Private | Out-Null
			Write-Host "Firewall: allowed TCP $gatePort on Private networks." -ForegroundColor Green
		}
	}
}

if ($EnableLanGate) {
	Write-Host "Starting LAN gate (Caddy :$gatePort -> silo)..." -ForegroundColor Cyan
	docker compose -f docker-compose.yml -f docker-compose.home.yml --profile lan-gate up -d lan-gate
	Write-Host "LAN gate running. Use http://${FriendlyName} after DNS is set." -ForegroundColor Green
}

Write-Host ""
