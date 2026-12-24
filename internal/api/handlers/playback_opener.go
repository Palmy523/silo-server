package handlers

import (
	"context"
	"net/http"

	"github.com/Silo-Server/silo-server/internal/models"
	"github.com/Silo-Server/silo-server/internal/playback"
)

// DirectPlayOpener opens local or cloud-backed media for direct play.
type DirectPlayOpener interface {
	CanPlay(ctx context.Context, file *models.MediaFile) bool
	OpenDirectPlay(ctx context.Context, file *models.MediaFile) (*playback.MediaContent, error)
}

func serveDirectPlay(w http.ResponseWriter, r *http.Request, opener DirectPlayOpener, ctx context.Context, file *models.MediaFile, localPath string) error {
	if opener != nil {
		if media, err := opener.OpenDirectPlay(ctx, file); err == nil && media != nil {
			defer media.Close()
			return playback.ServeDirectPlayContent(w, r, media)
		}
	}
	return playback.ServeDirectPlay(w, r, localPath)
}
