package librarycloud

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

type AliasRow struct {
	DedupeKey string
	LocalPath string
	CloudPath string
	GCSObject string
}

func (r *Repository) Upsert(ctx context.Context, row AliasRow) error {
	_, err := r.pool.Exec(ctx, `
INSERT INTO library_cloud_aliases (dedupe_key, local_path, cloud_path, gcs_object, updated_at)
VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), NULLIF($4, ''), $5)
ON CONFLICT (dedupe_key) DO UPDATE SET
  local_path = COALESCE(NULLIF(EXCLUDED.local_path, ''), library_cloud_aliases.local_path),
  cloud_path = COALESCE(NULLIF(EXCLUDED.cloud_path, ''), library_cloud_aliases.cloud_path),
  gcs_object = COALESCE(NULLIF(EXCLUDED.gcs_object, ''), library_cloud_aliases.gcs_object),
  updated_at = EXCLUDED.updated_at
`, row.DedupeKey, row.LocalPath, row.CloudPath, row.GCSObject, time.Now().UTC())
	return err
}

func (r *Repository) LookupByPath(ctx context.Context, absPath string) (*AliasRow, error) {
	var row AliasRow
	err := r.pool.QueryRow(ctx, `
SELECT dedupe_key, COALESCE(local_path, ''), COALESCE(cloud_path, ''), COALESCE(gcs_object, '')
FROM library_cloud_aliases
WHERE local_path = $1 OR cloud_path = $1
LIMIT 1
`, absPath).Scan(&row.DedupeKey, &row.LocalPath, &row.CloudPath, &row.GCSObject)
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// MatchedCloudCatalogPaths returns cloud paths already linked to matched movie metadata.
func (r *Repository) MatchedCloudCatalogPaths(ctx context.Context, folderID int) (map[string]struct{}, error) {
	if r == nil || r.pool == nil || folderID <= 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
SELECT mf.file_path
FROM media_files mf
JOIN media_items mi ON mi.content_id = mf.content_id
WHERE mf.media_folder_id = $1
  AND mf.probe_source = 'gcs_index'
  AND mf.missing_since IS NULL
  AND mf.file_path <> ''
  AND mi.type = 'movie'
  AND mi.status = 'matched'
  AND mi.content_id LIKE 'movie-tmdb-%'
`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		path = strings.TrimSpace(path)
		if path != "" {
			out[path] = struct{}{}
		}
	}
	return out, rows.Err()
}

// ContentIDForLocalPath returns a linked content_id for a local file path, if any.
func (r *Repository) ContentIDForLocalPath(ctx context.Context, folderID int, localPath string) (string, error) {
	if r == nil || r.pool == nil || folderID <= 0 || strings.TrimSpace(localPath) == "" {
		return "", nil
	}
	var cid string
	err := r.pool.QueryRow(ctx, `
SELECT COALESCE(mf.content_id, '')
FROM media_files mf
WHERE mf.media_folder_id = $1
  AND mf.file_path = $2
  AND mf.missing_since IS NULL
  AND mf.content_id IS NOT NULL AND mf.content_id <> ''
LIMIT 1
`, folderID, localPath).Scan(&cid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(cid), nil
}

// KnownCompleteGCSObjects returns object names already indexed with matched content_id.
func (r *Repository) KnownCompleteGCSObjects(ctx context.Context) (map[string]struct{}, error) {
	if r == nil || r.pool == nil {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
SELECT DISTINCT a.gcs_object
FROM library_cloud_aliases a
JOIN media_files mf ON mf.file_path = a.cloud_path
WHERE a.gcs_object <> ''
  AND mf.probe_source = 'gcs_index'
  AND mf.content_id IS NOT NULL AND mf.content_id <> ''
  AND mf.missing_since IS NULL
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		name = strings.TrimSpace(name)
		if name != "" {
			out[name] = struct{}{}
		}
	}
	return out, rows.Err()
}

func (r *Repository) LookupByDedupeKey(ctx context.Context, key string) (*AliasRow, error) {
	var row AliasRow
	err := r.pool.QueryRow(ctx, `
SELECT dedupe_key, COALESCE(local_path, ''), COALESCE(cloud_path, ''), COALESCE(gcs_object, '')
FROM library_cloud_aliases
WHERE dedupe_key = $1
`, key).Scan(&row.DedupeKey, &row.LocalPath, &row.CloudPath, &row.GCSObject)
	if err != nil {
		return nil, err
	}
	return &row, nil
}
