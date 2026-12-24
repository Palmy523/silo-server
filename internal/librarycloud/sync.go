package librarycloud

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Silo-Server/silo-server/internal/catalog"
	"github.com/Silo-Server/silo-server/internal/models"
	"github.com/Silo-Server/silo-server/internal/scanqueue"
)

type ScanEnqueuer interface {
	EnqueueScan(ctx context.Context, folderID int, mode, path, trigger string) (bool, error)
}

type PresentLibrarySyncer interface {
	SyncPresentLibraryState(ctx context.Context, folderID int) error
}

type Service struct {
	cfg     Config
	repo    *Repository
	folders *catalog.FolderRepository
	scans   ScanEnqueuer
	files      LazyFileWriter
	matchQueue   MatchQueueEnqueuer
	matchWake    MovieMatchQueueWake
	matchDrainer CloudMatchDrainer
	present      PresentLibrarySyncer

	stop     chan struct{}
	stopOnce sync.Once
}

func NewService(cfg Config, repo *Repository, folders *catalog.FolderRepository, scans ScanEnqueuer) *Service {
	return &Service{cfg: cfg, repo: repo, folders: folders, scans: scans, stop: make(chan struct{})}
}

func (s *Service) SetLazyFileWriter(w LazyFileWriter) {
	if s != nil {
		s.files = w
	}
}

func (s *Service) SetMatchQueueEnqueuer(q MatchQueueEnqueuer) {
	if s != nil {
		s.matchQueue = q
	}
}

func (s *Service) SetMovieMatchQueueWake(q MovieMatchQueueWake) {
	if s != nil {
		s.matchWake = q
	}
}

func (s *Service) SetCloudMatchDrainer(d CloudMatchDrainer) {
	if s != nil {
		s.matchDrainer = d
	}
}

func (s *Service) SetPresentLibrarySyncer(p PresentLibrarySyncer) {
	if s != nil {
		s.present = p
	}
}

// SetMatchQueueSync is deprecated: match queues are synced by the library scanner at scan time.
func (s *Service) SetMatchQueueSync(_ MatchQueueSync) {}

func (s *Service) Resolver() *Resolver {
	if s.repo == nil {
		return nil
	}
	return NewResolver(s.cfg, s.repo)
}

func (s *Service) Opener() *PlaybackOpener {
	if s.repo == nil {
		return nil
	}
	return NewPlaybackOpener(s.cfg, s.repo)
}

func (s *Service) Start(ctx context.Context) {
	if !s.cfg.OK() || s.repo == nil {
		return
	}
	if s.cfg.SyncInterval <= 0 {
		slog.Info("library cloud: scan-triggered mode (periodic GCS sync disabled)",
			"component", "librarycloud",
			"bucket", s.cfg.Bucket,
			"mount", s.cfg.CloudMount,
		)
		return
	}
	go s.loop(ctx)
	slog.Info("library cloud sync started",
		"component", "librarycloud",
		"bucket", s.cfg.Bucket,
		"mount", s.cfg.CloudMount,
		"interval", s.cfg.SyncInterval,
	)
}

func (s *Service) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
}

func (s *Service) loop(ctx context.Context) {
	s.runOnce(ctx)
	ticker := time.NewTicker(s.cfg.SyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runOnce(ctx)
		}
	}
}

func (s *Service) runOnce(ctx context.Context) {
	if err := s.syncAllLibraries(ctx); err != nil {
		slog.WarnContext(ctx, "library cloud sync failed", "component", "librarycloud", "error", err)
	}
}

// AfterLibraryScan runs at the end of a library ingest scan: refresh local aliases,
// ingest only new/unlinked cloud objects for that library, and link cloud files to
// metadata matched during the scan (no periodic cron required).
// MatchPathPrefixes returns catalog path prefixes for cloud-only files that are not
// discovered by the local filesystem scanner (native GCS index).
func (s *Service) MatchPathPrefixes(folder *models.MediaFolder) []string {
	if s == nil || !s.cfg.OK() || folder == nil || !folder.Enabled {
		return nil
	}
	root := strings.TrimSpace(s.cfg.CloudMount)
	if root == "" {
		root = "/cloud"
	}
	switch folder.Type {
	case "movies":
		return []string{filepath.Join(root, "movies")}
	case "series":
		return []string{filepath.Join(root, "tv")}
	case "mixed":
		return []string{filepath.Join(root, "movies"), filepath.Join(root, "tv")}
	default:
		return nil
	}
}

func (s *Service) AfterLibraryScan(ctx context.Context, folder *models.MediaFolder) error {
	if s == nil || !s.cfg.OK() || folder == nil || !folder.Enabled {
		return nil
	}
	switch folder.Type {
	case "movies", "series", "mixed":
	default:
		return nil
	}
	syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Minute)
	defer cancel()
	if err := s.syncLibrary(syncCtx, folder); err != nil {
		return err
	}
	if s.present != nil {
		if err := s.present.SyncPresentLibraryState(syncCtx, folder.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) syncAllLibraries(ctx context.Context) error {
	if s.folders == nil {
		return nil
	}
	folders, err := s.folders.GetEnabled(ctx)
	if err != nil {
		return err
	}
	for _, f := range folders {
		switch f.Type {
		case "movies", "series", "mixed":
			if err := s.syncLibrary(ctx, f); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) syncLibrary(ctx context.Context, folder *models.MediaFolder) error {
	if folder == nil {
		return nil
	}
	local := WalkLocalMedia(s.cfg.LocalRoots)
	localKeys := make(map[string]struct{}, len(local))
	for key, abs := range local {
		localKeys[key] = struct{}{}
		if err := s.repo.Upsert(ctx, AliasRow{DedupeKey: key, LocalPath: abs}); err != nil {
			return err
		}
	}

	// Repair metadata links on existing cloud rows before listing GCS (cheap DB pass).
	linked := s.repairCloudFileMetadata(ctx, folder.ID)
	linked += s.repairUnlinkedCloudFiles(ctx, folder.ID)

	matchedPaths, err := s.repo.MatchedCloudCatalogPaths(ctx, folder.ID)
	if err != nil {
		return err
	}

	prefixes := relPrefixesForFolderType(folder.Type)
	var objects []ObjectRef
	for _, relPrefix := range prefixes {
		part, err := ListMediaObjectsUnder(ctx, s.cfg, relPrefix)
		if err != nil {
			return err
		}
		objects = append(objects, part...)
	}

	skippedIndexed := 0
	ingested := 0
	for _, obj := range objects {
		key := DedupeKeyFromRelativePath(obj.Rel)
		if key == "" {
			continue
		}
		catalogPath := s.cfg.CatalogPath(obj.Rel)
		if catalogPath == "" {
			continue
		}
		if _, ok := matchedPaths[catalogPath]; ok {
			skippedIndexed++
			continue
		}
		cloudAbs := catalogPath
		if err := s.repo.Upsert(ctx, AliasRow{
			DedupeKey: key,
			CloudPath: cloudAbs,
			GCSObject: obj.Name,
		}); err != nil {
			return err
		}
		folderID, ok := s.folderIDForScanFolder(folder, obj.Rel)
		if !ok || folderID != folder.ID {
			continue
		}
		if localPath, hasLocal := local[key]; hasLocal && s.cfg.NativeStream && s.files != nil {
			if err := s.ensureCloudVariant(ctx, folderID, obj, localPath, objectAttrs{Size: obj.Size, Updated: obj.Updated}); err != nil {
				slog.WarnContext(ctx, "library cloud variant ingest failed",
					"component", "librarycloud", "object", obj.Name, "error", err)
			} else {
				ingested++
			}
			continue
		}
		if s.cfg.NativeStream && s.files != nil {
			if err := s.lazyIngestCloudObject(ctx, folderID, obj, objectAttrs{Size: obj.Size, Updated: obj.Updated}); err != nil {
				slog.WarnContext(ctx, "library cloud lazy ingest failed",
					"component", "librarycloud", "object", obj.Name, "error", err)
				continue
			}
			ingested++
			continue
		}
		if _, err := os.Stat(cloudAbs); err != nil {
			continue
		}
		ingested++
		if s.scans != nil {
			if _, err := s.scans.EnqueueScan(ctx, folderID, scanqueue.ModeFile, cloudAbs, "library_cloud"); err != nil {
				slog.WarnContext(ctx, "library cloud scan enqueue failed",
					"component", "librarycloud", "path", cloudAbs, "error", err)
			}
		}
	}

	linked += s.repairUnlinkedCloudFiles(ctx, folder.ID)
	linked += s.repairCloudFileMetadata(ctx, folder.ID)

	matched := s.drainCloudMovieMetadata(ctx, folder)

	slog.InfoContext(ctx, "library cloud scan sync",
		"component", "librarycloud",
		"folder_id", folder.ID,
		"gcs_listed", len(objects),
		"skipped_matched", skippedIndexed,
		"ingested", ingested,
		"linked", linked,
		"metadata_matched", matched,
	)
	return nil
}

func (s *Service) drainCloudMovieMetadata(ctx context.Context, folder *models.MediaFolder) int {
	if s == nil || folder == nil || folder.Type != "movies" && folder.Type != "mixed" {
		return 0
	}
	if s.repo != nil {
		if n, err := s.repo.ResetGCSIndexMovieMatchQueue(ctx, folder.ID); err != nil {
			slog.WarnContext(ctx, "library cloud: reset gcs match queue failed",
				"component", "librarycloud", "folder_id", folder.ID, "error", err)
		} else if n > 0 {
			slog.InfoContext(ctx, "library cloud: reset gcs movie match queue",
				"component", "librarycloud", "folder_id", folder.ID, "count", n)
		}
	}
	if s.matchWake != nil {
		if _, err := s.matchWake.RetryNowByFolder(ctx, folder.ID); err != nil {
			slog.WarnContext(ctx, "library cloud: wake movie match queue failed",
				"component", "librarycloud", "folder_id", folder.ID, "error", err)
		}
	}
	if s.matchDrainer == nil {
		return 0
	}
	total := 0
	for _, prefix := range s.MatchPathPrefixes(folder) {
		n, err := s.matchDrainer.ProcessAllByFolderAndPathPrefix(ctx, folder.ID, prefix, time.Time{})
		if err != nil {
			slog.WarnContext(ctx, "library cloud: drain movie match failed",
				"component", "librarycloud", "folder_id", folder.ID, "prefix", prefix, "error", err)
			continue
		}
		total += n
	}
	if total > 0 {
		slog.InfoContext(ctx, "library cloud: drained movie metadata match",
			"component", "librarycloud", "folder_id", folder.ID, "processed", total)
	}
	return total
}

func (s *Service) ensureCloudVariant(ctx context.Context, folderID int, obj ObjectRef, localPath string, attrs objectAttrs) error {
	if s == nil || s.files == nil || folderID <= 0 {
		return nil
	}
	catalogPath := s.cfg.CatalogPath(obj.Rel)
	if catalogPath == "" {
		return nil
	}
	cid, _ := s.repo.ContentIDForLocalPath(ctx, folderID, localPath)
	if cid == "" {
		return s.lazyIngestCloudObject(ctx, folderID, obj, attrs)
	}
	ext := strings.ToLower(filepath.Ext(catalogPath))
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
		ContentID:         cid,
		CanonicalRootPath: filepath.Dir(catalogPath),
		ObservedRootPath:  filepath.Dir(catalogPath),
	}
	fillBasicsFromRelativePath(&mf, obj.Rel)
	_, err := s.files.Upsert(ctx, mf)
	return err
}

func relPrefixesForFolderType(folderType string) []string {
	switch folderType {
	case "movies":
		return []string{"movies/"}
	case "series":
		return []string{"tv/"}
	case "mixed":
		return []string{"movies/", "tv/"}
	default:
		return nil
	}
}

func (s *Service) folderIDForScanFolder(folder *models.MediaFolder, rel string) (int, bool) {
	if folder == nil || !folder.Enabled {
		return 0, false
	}
	rel = filepath.ToSlash(rel)
	switch folder.Type {
	case "mixed":
		if stringsHasPrefix(rel, "movies/") || stringsHasPrefix(rel, "tv/") {
			return folder.ID, true
		}
	case "movies":
		if stringsHasPrefix(rel, "movies/") {
			return folder.ID, true
		}
	case "series":
		if stringsHasPrefix(rel, "tv/") {
			return folder.ID, true
		}
	}
	return 0, false
}

func stringsHasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
