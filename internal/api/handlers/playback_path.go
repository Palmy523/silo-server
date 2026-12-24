package handlers

import (
	"context"

	"github.com/Silo-Server/silo-server/internal/models"
)

// PlaybackPathResolver resolves the filesystem path used for direct play and remux.
// When nil, catalog file_path is used as-is.
type PlaybackPathResolver interface {
	Resolve(ctx context.Context, file *models.MediaFile) (string, error)
}

func resolvePlaybackPath(ctx context.Context, resolver PlaybackPathResolver, file *models.MediaFile) string {
	if file == nil {
		return ""
	}
	if resolver != nil {
		if path, err := resolver.Resolve(ctx, file); err == nil && path != "" {
			return path
		}
	}
	return file.FilePath
}

func (h *PlaybackHandler) playbackPath(ctx context.Context, file *models.MediaFile) string {
	if h == nil {
		return resolvePlaybackPath(ctx, nil, file)
	}
	return resolvePlaybackPath(ctx, h.PathResolver, file)
}

func (h *StreamHandler) playbackPath(ctx context.Context, file *models.MediaFile) string {
	if h == nil {
		return resolvePlaybackPath(ctx, nil, file)
	}
	return resolvePlaybackPath(ctx, h.PathResolver, file)
}
