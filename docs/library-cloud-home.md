# Home server: local archive + GCS library (Phase 2)

> **Retired (2026-03):** Home Silo is **local disk only**. Use [env.local.example](../env.local.example) and [scripts/home/up-local.ps1](../scripts/home/up-local.ps1). See silo-borrow-gcp [home-silo-local-only.md](https://github.com/Palmy523/silo-borrow-gcp/blob/main/docs/home-silo-local-only.md).

Use one Silo instance on your desktop for native apps (Android TV, etc.). The catalog can include titles that exist only in GCS; playback reads from your **archive** when the file is present, otherwise **streams from GCS** (HTTP Range reads — no full library download).

## Layout

| Tier | Path | Source |
|------|------|--------|
| Local archive | `MEDIA_ROOT` → `/mnt/media/movies`, `/mnt/media/tv` | Pipeline `archive/` |
| Cloud catalog | Virtual paths under `SILO_LIBRARY_CLOUD_MOUNT` (default `/cloud/…`) | `gs://BUCKET/media/` index only |
| Cloud playback | Same row in DB | GCS object bytes on demand |

GCS object paths must match production: `media/movies/…`, `media/tv/…`.

## Deploy on Windows (desktop)

1. Copy `env.home.example` → `.env`; set `SECRET_KEY` (see example file).
2. Set `SILO_LIBRARY_CLOUD_ENABLED=1`, `SILO_LIBRARY_CLOUD_NATIVE=1`, bucket, and `GOOGLE_APPLICATION_CREDENTIALS`.
3. Start stack (ports **8090** / **8096**, Postgres **5433**, Redis **6381**):

   ```powershell
   powershell -File scripts/home/up-desktop.ps1
   ```

4. Open **http://localhost:8090**, finish setup, add libraries:
   - Movies → `/mnt/media/movies`
   - TV → `/mnt/media/tv`
5. Scan local libraries once. Cloud-only titles appear from the **library cloud sync** loop (lazy ingest from GCS list + metadata match queue).

**Do not** rsync the whole bucket to disk unless you intentionally want a mirror (`SILO_LIBRARY_CLOUD_NATIVE=0` legacy path).

Compose files: `docker-compose.yml` + `docker-compose.home.yml` (project name `silo-desktop`).

## Enable (native streaming — recommended)

```dotenv
SILO_LIBRARY_CLOUD_ENABLED=1
SILO_LIBRARY_CLOUD_NATIVE=1
SILO_LIBRARY_CLOUD_BUCKET=silo-borrow-media-31066af0
SILO_LIBRARY_CLOUD_MOUNT=/mnt/cloud-media
SILO_LIBRARY_LOCAL_ROOTS=/mnt/media
SILO_LIBRARY_CLOUD_SYNC_SEC=300
GOOGLE_APPLICATION_CREDENTIALS=/run/gcp/credentials.json
```

## Behavior

1. **Sync loop** (every `SILO_LIBRARY_CLOUD_SYNC_SEC`): lists GCS under `media/`, updates `library_cloud_aliases`, walks local roots, **lazy-ingests** cloud-only objects into `media_files` (no ffprobe; `probe_source=gcs_index`), then metadata matching runs as usual.
2. **Library scan** (local paths only): your archive on disk.
3. **Playback** (native Silo app / v3 stream): **local file first**, else **GCS Range GET** on `gcs_object`. Jellyfin-compat remux paths may still expect a local file until extended.

No second login on the desktop instance—point the Silo app at a **LAN URL** (see [Home LAN access](home-lan-access.md)).

## Duplicate titles

If the same title exists locally and in GCS before aliases converge, you may see duplicate rows until metadata merges. Local wins at play time when both exist.

After you match a title to TMDB (`movie-tmdb-*`), the library-cloud sync loop **re-links** new or rediscovered `/cloud/…` `gcs_index` file rows to that matched row (by dedupe key and title/year) instead of leaving a second `local-*` skeleton in **Unmatched Items**. A full **Movies** scan should not look like metadata was wiped—refresh the admin list after sync if you still see stragglers.

## Local library scan vs cloud catalog rows

Cloud-only titles use virtual `file_path` values under `SILO_LIBRARY_CLOUD_MOUNT` (e.g. `/cloud/movies/…`) with `probe_source=gcs_index`. They are **not** files on disk under `/mnt/media`. A full **Movies** library scan after cold-storage drops must **not** mark those rows missing or delete them. If cloud titles vanish from the UI after a scan, restart Silo (or wait for the next library-cloud sync after upgrading to a build that skips `gcs_index` rows during reconcile).

## Roadmap (follow-up)

Phase 2 is **playback + catalog visibility** on one home Silo. Later work (procurement, NAS master, demand-driven promote, multi-origin) is in **silo-borrow-gcp** [follow-up-demand-procure-multi-origin.md](https://github.com/Palmy523/silo-borrow-gcp/blob/main/docs/follow-up-demand-procure-multi-origin.md).
