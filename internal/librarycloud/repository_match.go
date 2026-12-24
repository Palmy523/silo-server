package librarycloud

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// UnlinkedCloudFile is a gcs_index row waiting for metadata linkage.
type UnlinkedCloudFile struct {
	ID        int64
	FolderID  int
	FilePath  string
	BaseTitle string
	BaseYear  int
}

// MatchedMovieContentID returns a matched movie content_id in the same library when
// title/year uniquely identify one catalog row. Empty when none or ambiguous.
func (r *Repository) MatchedMovieContentID(ctx context.Context, folderID int, baseTitle string, baseYear int) (string, error) {
	if r == nil || r.pool == nil || folderID <= 0 {
		return "", nil
	}
	baseTitle = strings.TrimSpace(baseTitle)
	if baseTitle == "" {
		return "", nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT mi.content_id
		FROM media_items mi
		JOIN media_item_libraries mil ON mil.content_id = mi.content_id AND mil.media_folder_id = $1
		WHERE mi.type = 'movie'
		  AND mi.status = 'matched'
		  AND lower(trim(mi.title)) = lower(trim($2))
		  AND ($3 = 0 OR mi.year = 0 OR mi.year = $3)
	`, folderID, baseTitle, baseYear)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		id = strings.TrimSpace(id)
		if id != "" {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(ids) {
	case 0:
		return "", nil
	case 1:
		return ids[0], nil
	default:
		return "", nil
	}
}

// ListUnlinkedCloudFiles returns gcs_index files in a folder with no content_id.
func (r *Repository) ListUnlinkedCloudFiles(ctx context.Context, folderID int, limit int) ([]UnlinkedCloudFile, error) {
	if r == nil || r.pool == nil || folderID <= 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 5000
	}
	rows, err := r.pool.Query(ctx, `
		SELECT mf.id, mf.media_folder_id, mf.file_path,
		       COALESCE(mf.base_title, ''), COALESCE(mf.base_year, 0)
		FROM media_files mf
		WHERE mf.media_folder_id = $1
		  AND mf.probe_source = 'gcs_index'
		  AND mf.extra_id IS NULL
		  AND (mf.content_id IS NULL OR mf.content_id = '')
		  AND mf.missing_since IS NULL
		ORDER BY mf.id ASC
		LIMIT $2
	`, folderID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UnlinkedCloudFile, 0)
	for rows.Next() {
		var row UnlinkedCloudFile
		if err := rows.Scan(&row.ID, &row.FolderID, &row.FilePath, &row.BaseTitle, &row.BaseYear); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// SetFileContentID attaches a catalog file row to an existing content_id.
func (r *Repository) SetFileContentID(ctx context.Context, fileID int64, contentID string) error {
	return r.ReassignFileContentID(ctx, fileID, contentID, false)
}

// ReassignFileContentID sets content_id, optionally replacing orphan local-* links.
func (r *Repository) ReassignFileContentID(ctx context.Context, fileID int64, contentID string, allowReplaceLocal bool) error {
	if r == nil || r.pool == nil || fileID <= 0 {
		return nil
	}
	contentID = strings.TrimSpace(contentID)
	if contentID == "" {
		return nil
	}
	query := `
		UPDATE media_files
		SET content_id = $2, updated_at = NOW()
		WHERE id = $1
		  AND (content_id IS NULL OR content_id = '' OR content_id <> $2`
	if allowReplaceLocal {
		query += ` OR content_id LIKE 'local-%'`
	}
	query += `)`
	tag, err := r.pool.Exec(ctx, query, fileID, contentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// ClearFileContentID removes a bad linkage so the match queue can re-run.
// UpdateMediaFileBasics refreshes parsed title/year on a catalog file row.
func (r *Repository) UpdateMediaFileBasics(ctx context.Context, fileID int64, baseTitle string, baseYear int) error {
	if r == nil || r.pool == nil || fileID <= 0 {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE media_files
		SET base_title = NULLIF($2, ''), base_year = CASE WHEN $3 > 0 THEN $3 ELSE base_year END, updated_at = NOW()
		WHERE id = $1
	`, fileID, strings.TrimSpace(baseTitle), baseYear)
	return err
}

// ResetGCSIndexMovieMatchQueue clears backoff on movie match rows for cloud-indexed files.
func (r *Repository) ResetGCSIndexMovieMatchQueue(ctx context.Context, folderID int) (int, error) {
	if r == nil || r.pool == nil || folderID <= 0 {
		return 0, nil
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE movie_match_queue q
		SET state = 'pending',
		    attempt_count = 0,
		    deterministic_attempt_count = 0,
		    available_at = NOW(),
		    last_error = '',
		    rerun_requested = true,
		    updated_at = NOW()
		FROM media_files mf
		WHERE q.media_file_id = mf.id
		  AND mf.media_folder_id = $1
		  AND mf.probe_source = 'gcs_index'
		  AND mf.missing_since IS NULL
	`, folderID)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (r *Repository) ClearFileContentID(ctx context.Context, fileID int64) error {
	if r == nil || r.pool == nil || fileID <= 0 {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE media_files SET content_id = NULL, updated_at = NOW()
		WHERE id = $1 AND probe_source = 'gcs_index'
	`, fileID)
	return err
}

// MatchedMovieContentIDByDedupeKey resolves via library_cloud_aliases + any linked file.
func (r *Repository) MatchedMovieContentIDByDedupeKey(ctx context.Context, folderID int, dedupeKey string) (string, error) {
	if r == nil || r.pool == nil || dedupeKey == "" || folderID <= 0 {
		return "", nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT DISTINCT mi.content_id
		FROM library_cloud_aliases a
		JOIN media_files mf ON a.local_path <> '' AND mf.file_path = a.local_path AND mf.media_folder_id = $1
		JOIN media_items mi ON mi.content_id = mf.content_id
		JOIN media_item_libraries mil ON mil.content_id = mi.content_id AND mil.media_folder_id = $1
		WHERE a.dedupe_key = $2
		  AND mi.status = 'matched'
		  AND mi.type = 'movie'
		  AND mf.missing_since IS NULL
	`, folderID, dedupeKey)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		id = strings.TrimSpace(id)
		if id != "" {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	return "", nil
}

// CloudFileRepairRow is a gcs_index catalog row needing metadata linkage.
type CloudFileRepairRow struct {
	ID        int64
	FilePath  string
	ContentID string
	BaseTitle string
	BaseYear  int
	Status    string
}

func (r *Repository) ListCloudFilesForRepair(ctx context.Context, folderID int, limit int) ([]CloudFileRepairRow, error) {
	if r == nil || r.pool == nil || folderID <= 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10000
	}
	rows, err := r.pool.Query(ctx, `
		SELECT mf.id, mf.file_path, COALESCE(mf.content_id, ''), COALESCE(mf.base_title, ''),
		       COALESCE(mf.base_year, 0), COALESCE(mi.status, '')
		FROM media_files mf
		LEFT JOIN media_items mi ON mi.content_id = mf.content_id
		WHERE mf.media_folder_id = $1
		  AND mf.probe_source = 'gcs_index'
		  AND mf.missing_since IS NULL
		  AND mf.extra_id IS NULL
		ORDER BY mf.id ASC
		LIMIT $2
	`, folderID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CloudFileRepairRow, 0)
	for rows.Next() {
		var row CloudFileRepairRow
		if err := rows.Scan(&row.ID, &row.FilePath, &row.ContentID, &row.BaseTitle, &row.BaseYear, &row.Status); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// MatchedMovieContentIDByNormalizedTitle matches dedupe-key title tokens to catalog rows.
func (r *Repository) MatchedMovieContentIDByNormalizedTitle(ctx context.Context, folderID int, normalizedTitle string, year int) (string, error) {
	if r == nil || r.pool == nil || folderID <= 0 {
		return "", nil
	}
	normalizedTitle = strings.TrimSpace(normalizedTitle)
	if normalizedTitle == "" {
		return "", nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT mi.content_id
		FROM media_items mi
		JOIN media_item_libraries mil ON mil.content_id = mi.content_id AND mil.media_folder_id = $1
		WHERE mi.type = 'movie'
		  AND mi.status = 'matched'
		  AND lower(regexp_replace(regexp_replace(trim(mi.title), '[^a-zA-Z0-9\s]', '', 'g'), '\s+', ' ', 'g')) = $2
		  AND ($3 = 0 OR mi.year = 0 OR mi.year = $3)
	`, folderID, normalizedTitle, year)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		id = strings.TrimSpace(id)
		if id != "" {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	return "", nil
}
