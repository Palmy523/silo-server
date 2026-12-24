package librarycloud

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/Silo-Server/silo-server/internal/models"
)

func (s *Service) resolveCanonicalContentID(ctx context.Context, folderID int, rel string, mf *models.MediaFile) string {
	if s == nil || s.repo == nil || folderID <= 0 || mf == nil {
		return ""
	}
	if key := DedupeKeyFromRelativePath(rel); key != "" {
		if cid, err := s.repo.MatchedMovieContentIDByDedupeKey(ctx, folderID, key); err == nil && cid != "" {
			return cid
		}
		if cid := matchedContentIDFromDedupeKey(ctx, s.repo, folderID, key); cid != "" {
			return cid
		}
	}
	title := mf.BaseTitle
	if title == "" {
		title = mf.FilePath
	}
	cid, err := s.repo.MatchedMovieContentID(ctx, folderID, title, mf.BaseYear)
	if err != nil {
		slog.WarnContext(ctx, "library cloud: matched title lookup failed",
			"component", "librarycloud", "folder_id", folderID, "title", title, "error", err)
		return ""
	}
	return cid
}

func (s *Service) repairUnlinkedCloudFiles(ctx context.Context, folderID int) int {
	if s == nil || s.repo == nil || s.files == nil || s.folders == nil {
		return 0
	}
	folders, err := s.folders.GetEnabled(ctx)
	if err != nil {
		slog.WarnContext(ctx, "library cloud repair: list folders failed", "component", "librarycloud", "error", err)
		return 0
	}
	repaired := 0
	for _, f := range folders {
		if folderID > 0 && f.ID != folderID {
			continue
		}
		if f.Type != "movies" && f.Type != "mixed" {
			continue
		}
		rows, err := s.repo.ListUnlinkedCloudFiles(ctx, f.ID, 5000)
		if err != nil {
			slog.WarnContext(ctx, "library cloud repair: list unlinked failed", "component", "librarycloud", "folder_id", f.ID, "error", err)
			continue
		}
		for _, row := range rows {
			mf := models.MediaFile{
				BaseTitle: row.BaseTitle,
				BaseYear:  row.BaseYear,
				FilePath:  row.FilePath,
			}
			rel := objectRelFromCatalogPath(s.cfg, row.FilePath)
			cid := s.resolveCanonicalContentID(ctx, f.ID, rel, &mf)
			if cid == "" {
				continue
			}
			if err := s.repo.ReassignFileContentID(ctx, row.ID, cid, true); err != nil {
				continue
			}
			repaired++
		}
	}
	if repaired > 0 {
		slog.InfoContext(ctx, "library cloud repair: linked cloud files to matched catalog rows",
			"component", "librarycloud", "count", repaired, "folder_id", folderID)
	}
	return repaired
}

func matchedContentIDFromDedupeKey(ctx context.Context, repo *Repository, folderID int, dedupeKey string) string {
	parts := strings.Split(dedupeKey, "|")
	if len(parts) < 2 || parts[0] != "movie" {
		return ""
	}
	norm := strings.ToLower(strings.TrimSpace(parts[1]))
	if norm == "" {
		return ""
	}
	year := 0
	if len(parts) >= 3 && parts[2] != "" {
		year, _ = strconv.Atoi(parts[2])
	}
	cid, err := repo.MatchedMovieContentIDByNormalizedTitle(ctx, folderID, norm, year)
	if err != nil {
		return ""
	}
	return cid
}

// repairCloudFileMetadata relinks gcs_index rows stuck on orphan local-* items or re-queues match.
func (s *Service) repairCloudFileMetadata(ctx context.Context, folderID int) int {
	if s == nil || s.repo == nil || folderID <= 0 {
		return 0
	}
	rows, err := s.repo.ListCloudFilesForRepair(ctx, folderID, 10000)
	if err != nil {
		slog.WarnContext(ctx, "library cloud metadata repair: list failed", "component", "librarycloud", "folder_id", folderID, "error", err)
		return 0
	}
	repaired := 0
	for _, row := range rows {
		if row.Status == "matched" && strings.HasPrefix(row.ContentID, "movie-tmdb-") {
			continue
		}
		mf := models.MediaFile{BaseTitle: row.BaseTitle, BaseYear: row.BaseYear, FilePath: row.FilePath}
		rel := objectRelFromCatalogPath(s.cfg, row.FilePath)
		if title, year := movieBasicsFromRelativePath(rel); title != "" {
			mf.BaseTitle = title
			if year > 0 {
				mf.BaseYear = year
			}
			_ = s.repo.UpdateMediaFileBasics(ctx, row.ID, title, year)
		}
		cid := s.resolveCanonicalContentID(ctx, folderID, rel, &mf)
		if cid != "" {
			if err := s.repo.ReassignFileContentID(ctx, row.ID, cid, true); err == nil {
				repaired++
			}
			continue
		}
		if strings.HasPrefix(row.ContentID, "local-") && row.Status != "matched" {
			if err := s.repo.ClearFileContentID(ctx, row.ID); err != nil {
				continue
			}
			if s.matchQueue != nil {
				_ = s.matchQueue.EnqueueMovieFile(ctx, int(row.ID))
			}
			repaired++
		}
	}
	if repaired > 0 {
		slog.InfoContext(ctx, "library cloud metadata repair",
			"component", "librarycloud", "folder_id", folderID, "count", repaired)
	}
	return repaired
}

func objectRelFromCatalogPath(cfg Config, catalogPath string) string {
	root := cfg.CloudMount
	if root == "" {
		root = "/cloud"
	}
	// catalogPath = join(cloudMount, rel) where rel is media/movies/...
	// DedupeKeyFromRelativePath expects movies/... without media/ prefix — check gcs ListMediaObjects rel format
	rel := catalogPath
	if len(root) > 0 {
		rel = trimPrefixPath(catalogPath, root)
	}
	return rel
}

func trimPrefixPath(path, prefix string) string {
	path = normalizeSlash(path)
	prefix = normalizeSlash(prefix)
	if prefix == "" {
		return path
	}
	if path == prefix {
		return ""
	}
	if len(path) > len(prefix) && path[:len(prefix)+1] == prefix+"/" {
		return path[len(prefix)+1:]
	}
	return path
}

func normalizeSlash(p string) string {
	if p == "" {
		return ""
	}
	out := make([]byte, 0, len(p))
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' {
			out = append(out, '/')
		} else {
			out = append(out, p[i])
		}
	}
	return string(out)
}
