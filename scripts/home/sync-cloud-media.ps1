# Sync gs://MEDIA_BUCKET/media/ to D:/Silo/cloud-media for home Silo playback fallback.
param(
    [string]$Bucket = $env:SILO_LIBRARY_CLOUD_BUCKET,
    [string]$Dest = $env:SILO_CLOUD_MEDIA_ROOT,
    [string]$CredentialsHost = $env:GCP_CREDENTIALS_HOST
)

$ErrorActionPreference = "Stop"
if (-not $Bucket) { $Bucket = "silo-borrow-media-31066af0" }
if (-not $Dest) { $Dest = "D:\Silo\cloud-media" }
if (-not $CredentialsHost) {
    $CredentialsHost = "C:\Users\David Palmiter\Projects\silo-borrow-gcp\config\secrets\gcp-github-deploy-sa.json"
}

function Get-Gcloud {
    if (Get-Command gcloud -ErrorAction SilentlyContinue) { return "gcloud" }
    $candidates = @(
        "$env:ProgramFiles\Google\Cloud SDK\google-cloud-sdk\bin\gcloud.cmd",
        "$env:LOCALAPPDATA\Google\Cloud SDK\google-cloud-sdk\bin\gcloud.cmd"
    )
    foreach ($c in $candidates) {
        if (Test-Path $c) { return $c }
    }
    return $null
}

$gcloud = Get-Gcloud
New-Item -ItemType Directory -Force -Path (Join-Path $Dest "movies") | Out-Null
New-Item -ItemType Directory -Force -Path (Join-Path $Dest "tv") | Out-Null

if ($gcloud) {
    Write-Host "Syncing via local gcloud..."
    & $gcloud storage rsync -r "gs://$Bucket/media/movies" "$(Join-Path $Dest 'movies')"
    & $gcloud storage rsync -r "gs://$Bucket/media/tv" "$(Join-Path $Dest 'tv')"
    Write-Host "Done."
    exit 0
}

if (-not (Test-Path $CredentialsHost)) {
    Write-Error "gcloud not found and credentials missing at $CredentialsHost"
}

Write-Host "Syncing via google/cloud-sdk container..."
$credDir = Split-Path $CredentialsHost -Parent
$credFile = Split-Path $CredentialsHost -Leaf
docker run --rm `
    -e GOOGLE_APPLICATION_CREDENTIALS="/creds/$credFile" `
    -v "${Dest}:/data" `
    -v "${credDir}:/creds:ro" `
    google/cloud-sdk:slim `
    bash -c "gcloud auth activate-service-account --key-file=`$GOOGLE_APPLICATION_CREDENTIALS --quiet && gcloud storage rsync -r gs://$Bucket/media/movies /data/movies && gcloud storage rsync -r gs://$Bucket/media/tv /data/tv"
Write-Host "Done."
