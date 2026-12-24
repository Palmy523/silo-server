package librarycloud

import (
	"context"
	"os"
	"path/filepath"

	"github.com/Silo-Server/silo-server/internal/models"
	"github.com/Silo-Server/silo-server/internal/playback"
)

// PlaybackOpener resolves local disk or native GCS streaming for a catalog file.
type PlaybackOpener struct {
	cfg  Config
	repo *Repository
}

func NewPlaybackOpener(cfg Config, repo *Repository) *PlaybackOpener {
	return &PlaybackOpener{cfg: cfg, repo: repo}
}

// CanPlay reports whether the file is readable locally or in GCS.
func (o *PlaybackOpener) CanPlay(ctx context.Context, file *models.MediaFile) bool {
	_, err := o.OpenDirectPlay(ctx, file)
	return err == nil
}

// OpenDirectPlay opens a media source for HTTP direct play.
func (o *PlaybackOpener) OpenDirectPlay(ctx context.Context, file *models.MediaFile) (*playback.MediaContent, error) {
	if file == nil {
		return nil, os.ErrNotExist
	}
	catalogPath := filepath.Clean(file.FilePath)
	alias := o.lookupAlias(ctx, catalogPath)

	tryLocal := func(p string) (*playback.MediaContent, bool) {
		p = filepath.Clean(p)
		if p == "" {
			return nil, false
		}
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			return nil, false
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, false
		}
		return &playback.MediaContent{
			Name:        st.Name(),
			Size:        st.Size(),
			ModTime:     st.ModTime(),
			PlayOrigin:  playback.PlayOriginLocal,
			ReadSeeker:  f,
			ReaderAt:    f,
			Closer:      f,
		}, true
	}

	if alias != nil {
		if mc, ok := tryLocal(alias.LocalPath); ok {
			return mc, nil
		}
		if o.cfg.NativeStream && alias.GCSObject != "" {
			return o.openGCS(ctx, alias.GCSObject)
		}
		if mc, ok := tryLocal(alias.CloudPath); ok {
			return mc, nil
		}
	}
	if mc, ok := tryLocal(catalogPath); ok {
		return mc, nil
	}
	if alias != nil && o.cfg.NativeStream && alias.GCSObject != "" {
		return o.openGCS(ctx, alias.GCSObject)
	}
	return nil, os.ErrNotExist
}

func (o *PlaybackOpener) openGCS(ctx context.Context, object string) (*playback.MediaContent, error) {
	gcs, err := openGCSReadSeeker(ctx, o.cfg, object)
	if err != nil {
		return nil, err
	}
	return &playback.MediaContent{
		Name:       gcs.Name(),
		Size:       gcs.Size(),
		ModTime:    gcs.ModTime(),
		ETag:       gcs.EntityTag(),
		PlayOrigin: playback.PlayOriginGCS,
		ReadSeeker: gcs,
		ReaderAt:   gcs,
		Closer:     gcs,
	}, nil
}

func (o *PlaybackOpener) lookupAlias(ctx context.Context, catalogPath string) *AliasRow {
	if o == nil || o.repo == nil {
		return nil
	}
	alias, err := o.repo.LookupByPath(ctx, catalogPath)
	if err == nil && alias != nil {
		return alias
	}
	key := DedupeKeyFromAbsolutePath(catalogPath)
	if key == "" {
		return nil
	}
	alias, err = o.repo.LookupByDedupeKey(ctx, key)
	if err != nil {
		return nil
	}
	return alias
}
