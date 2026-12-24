package librarycloud

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/Silo-Server/silo-server/internal/models"
	"github.com/Silo-Server/silo-server/internal/scanner"
)

// LazyFileWriter upserts catalog rows for cloud-indexed media without a local copy.
type LazyFileWriter interface {
	Upsert(ctx context.Context, mf models.MediaFile) (*models.MediaFile, error)
	GetByPath(ctx context.Context, path string) (*models.MediaFile, error)
}

// MatchQueueEnqueuer schedules metadata matching (movie / mixed libraries).
type MatchQueueEnqueuer interface {
	EnqueueMovieFile(ctx context.Context, fileID int) error
}

// MovieMatchQueueWake retries parked movie match rows for a library.
type MovieMatchQueueWake interface {
	RetryNowByFolder(ctx context.Context, folderID int) (int, error)
}

// CloudMatchDrainer runs scoped movie matching (e.g. /cloud/movies after GCS ingest).
type CloudMatchDrainer interface {
	ProcessAllByFolderAndPathPrefix(ctx context.Context, folderID int, pathPrefix string, attemptBefore time.Time) (int, error)
}

// MatchQueueSync backfills match queue rows for existing catalog files (e.g. after lazy ingest).
type MatchQueueSync interface {
	SyncForFolder(ctx context.Context, folderID int) error
}

func (s *Service) lazyIngestCloudObject(ctx context.Context, folderID int, obj ObjectRef, attrs objectAttrs) error {
	if s == nil || s.files == nil || folderID == 0 {
		return nil
	}
	catalogPath := s.cfg.CatalogPath(obj.Rel)
	if catalogPath == "" {
		return nil
	}
	if existing, err := s.files.GetByPath(ctx, catalogPath); err == nil && existing != nil {
		fillBasicsFromRelativePath(existing, obj.Rel)
		cid := strings.TrimSpace(existing.ContentID)
		if cid != "" && strings.HasPrefix(cid, "movie-tmdb-") {
			return nil
		}
		if canonical := s.resolveCanonicalContentID(ctx, folderID, obj.Rel, existing); canonical != "" {
			existing.ContentID = canonical
			if _, err := s.files.Upsert(ctx, *existing); err != nil {
				return err
			}
			slog.InfoContext(ctx, "library cloud: linked existing cloud file to matched catalog row",
				"component", "librarycloud",
				"path", catalogPath,
				"content_id", canonical,
				"folder_id", folderID,
			)
			return nil
		}
		if cid != "" && strings.HasPrefix(cid, "local-") {
			if s.repo != nil {
				_ = s.repo.ClearFileContentID(ctx, int64(existing.ID))
			}
			existing.ContentID = ""
		}
		if strings.TrimSpace(existing.ContentID) != "" {
			return nil
		}
	} else if err != nil && !errors.Is(err, scanner.ErrFileNotFound) {
		return err
	}
	ext := strings.ToLower(filepath.Ext(catalogPath))
	if ext == "" {
		return nil
	}
	mod := attrs.Updated
	if mod.IsZero() {
		mod = time.Now().UTC()
	}
	mf := models.MediaFile{
		MediaFolderID:     folderID,
		FilePath:          catalogPath,
		FileSize:          attrs.Size,
		FileModifiedAt:    &mod,
		ProbeSource:       "gcs_index",
		Container:         strings.TrimPrefix(ext, "."),
		CanonicalRootPath: filepath.Dir(catalogPath),
		ObservedRootPath:  filepath.Dir(catalogPath),
	}
	fillBasicsFromRelativePath(&mf, obj.Rel)
	if cid := s.resolveCanonicalContentID(ctx, folderID, obj.Rel, &mf); cid != "" {
		mf.ContentID = cid
	}
	saved, err := s.files.Upsert(ctx, mf)
	if err != nil {
		return err
	}
	if s.matchQueue != nil && saved != nil && saved.ID > 0 && strings.TrimSpace(saved.ContentID) == "" {
		if err := s.matchQueue.EnqueueMovieFile(ctx, saved.ID); err != nil {
			return err
		}
	}
	slog.InfoContext(ctx, "library cloud lazy ingest",
		"component", "librarycloud",
		"path", catalogPath,
		"gcs_object", obj.Name,
		"folder_id", folderID,
	)
	return nil
}

type objectAttrs struct {
	Size    int64
	Updated time.Time
}

func fillBasicsFromRelativePath(mf *models.MediaFile, rel string) {
	if mf == nil {
		return
	}
	rel = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(rel), "/"))
	parts := strings.Split(rel, "/")
	if len(parts) < 2 {
		return
	}
	kind := strings.ToLower(parts[0])
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	base = stripVersionSuffix(base)

	switch kind {
	case "movies":
		mf.BaseType = "movie"
		if title, year := movieBasicsFromRelativePath(rel); title != "" {
			mf.BaseTitle = title
			mf.BaseYear = year
		}
	case "tv":
		mf.BaseType = "episode"
		if m := tvSeasonEp.FindStringSubmatch(base); len(m) == 3 {
			if sn, ok := parseSmallInt(m[1]); ok {
				mf.SeasonNumber = sn
			}
			if en, ok := parseSmallInt(m[2]); ok {
				mf.EpisodeNumber = en
			}
		}
		if len(parts) >= 2 {
			show := parts[1]
			if m := movieTitleYear.FindStringSubmatch(show); len(m) == 3 {
				mf.BaseTitle = strings.TrimSpace(m[1])
				if y, ok := parseYear(m[2]); ok {
					mf.BaseYear = y
				}
			} else {
				mf.BaseTitle = show
			}
		}
	}
}

func parseYear(s string) (int, bool) {
	var y int
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		y = y*10 + int(c-'0')
	}
	return y, y > 1900
}

func parseSmallInt(s string) (int, bool) {
	var n int
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, n > 0
}
